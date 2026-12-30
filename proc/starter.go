package proc

// The starter is a copy of hail that sets the umask and the limits of a
// child, and then runs the child in its own process with execve (D6). A
// child gets a umask and limits only from the process that starts it, and
// hail does not change its own (D7).

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// starterArg is the first argument of a copy of hail that is a starter or
// a keeper. A starter has no other argument. It reads its request from a
// pipe, so that a user who can give a copy of hail any argument, as through
// sudo, cannot make it a starter that does what the user asks (D56).
const starterArg = "--hail-starter"

// starterName is argv[0] of a starter and of a keeper, whatever the name of
// the file of hail is, so that the starter never runs as an applet (D48).
const starterName = "hail"

// The descriptors of a starter. The request is on starterReqFd and the pipe
// of errors on starterErrFd. The files of the child follow from descriptor
// 5, each starterShift above its place. The starter moves them down before
// it runs the child.
const (
	starterReqFd = 3
	starterErrFd = 4
	starterShift = 2
)

// maxRequest is the largest request that a starter reads. execve takes no
// more than this in its arguments and its environment together.
const maxRequest = 16 << 20

// maxFiles is the most descriptors that a starter gives its child.
const maxFiles = 1 << 20

// Limit is a limit of a resource for a child, as setrlimit takes it.
type Limit struct {
	// Resource is the number of the resource, such as RLIMIT_NOFILE.
	Resource int
	// Soft and Hard are the limits. RLIM_INFINITY is no limit.
	Soft, Hard uint64
}

// LimitError is the error of a limit that the system did not set.
type LimitError struct {
	Err error
}

// Error returns the message of the error.
func (e *LimitError) Error() string { return "setting a limit: " + e.Err.Error() }

// Unwrap returns the error of the system.
func (e *LimitError) Unwrap() error { return e.Err }

// The steps of a starter that can fail. The starter writes the step and
// the errno to its pipe of errors.
const (
	starterLimit = 'l'
	starterExec  = 'e'
	starterUsage = 'u'
)

// starterMsg is the size of a message on the pipe of errors: the step, and
// the errno in four bytes, the lowest first.
const starterMsg = 5

// startStarter starts the child at path through a starter at attr.Starter.
// The starter gets the request on a pipe, the files of the child, and the
// end of a pipe on which it writes the error of a step that failed. The
// pipe of errors closes when execve succeeds, so startStarter keeps the
// promise of [Start].
func startStarter(path string, argv []string, attr *Attr) (*Process, error) {
	if ns := attr.Namespaces; nsStarter(attr) && attr.Starter == "" {
		step := NSMount
		switch {
		case ns.Outer != nil && ns.Outer.needsWait(ns):
			step = NSMaps
		case len(ns.TimeOffsets) > 0:
			step = NSTime
		case ns.MountProc != "":
			step = NSProcMount
		}
		return nil, &NSError{Step: step, Err: errors.ErrUnsupported}
	}
	if attr.Starter == "" {
		return nil, errors.New("no copy of hail can set the attributes of the child")
	}
	files := make([]*os.File, max(3, len(attr.Files)))
	copy(files, attr.Files)
	req := []string{"files=" + strconv.Itoa(len(files))}
	var closed []string
	for i, f := range files[:3] {
		if f == nil {
			// os/exec opens the null device on a standard descriptor that
			// it does not get. The starter closes it.
			closed = append(closed, strconv.Itoa(i))
		}
	}
	if len(closed) > 0 {
		req = append(req, "close="+strings.Join(closed, ","))
	}
	if attr.SetUmask {
		req = append(req, "umask="+strconv.FormatUint(uint64(attr.Umask), 8))
	}
	for _, l := range attr.Limits {
		req = append(req, fmt.Sprintf("limit=%d:%d:%d", l.Resource, l.Soft, l.Hard))
	}
	if len(attr.Ignore) > 0 {
		req = append(req, "ignore="+joinSignals(attr.Ignore))
	}
	if len(attr.Default) > 0 {
		req = append(req, "default="+joinSignals(attr.Default))
	}
	req = append(req, attr.Settings.args()...)
	sa := *attr
	var enterFiles []*os.File
	if ns := attr.Namespaces; ns != nil && ns.Enter != nil {
		// The starter itself starts in the namespaces of hail, where its
		// file is.
		var args []string
		args, enterFiles = enterArgs(ns)
		req = append(req, args...)
		sa.Namespaces = nil
	} else if nsStarter(attr) {
		req = append(req, nsArgs(ns)...)
		sa.Namespaces = starterNamespaces(ns)
	}
	req = append(req, "--", path)
	req = append(req, argv...)
	errR, errW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer func() { _ = errR.Close() }()
	reqR, reqW, err := os.Pipe()
	if err != nil {
		_ = errW.Close()
		return nil, err
	}
	sa.Files = append(append(append(files[:3:3], reqR, errW), files[3:]...), enterFiles...)
	p, err := start(starterPath(attr.Starter), []string{starterName, starterArg}, &sa)
	_ = reqR.Close()
	_ = errW.Close()
	if err != nil {
		_ = reqW.Close()
		return nil, err
	}
	if ns := attr.Namespaces; ns != nil && ns.Outer != nil {
		if err := outerMaps(p.Pid, attr, reqW, errR); err != nil {
			// The starter ends when the request ends early.
			_ = reqW.Close()
			_, _ = p.Wait()
			return nil, err
		}
	}
	// The starter reads the request after it checks its parent. A write
	// fails when the starter ended before, and the pipe of errors then
	// tells why.
	_, _ = reqW.Write(encodeRequest(req))
	_ = reqW.Close()
	p, step, value, err := readStarted(p, errR)
	if err != nil || step == 0 {
		return p, err
	}
	errno := syscall.Errno(value)
	if s, ok := codeSetting(step); ok {
		return nil, &AttrError{Setting: s, Pid: p.Pid, Err: errno}
	}
	if s, ok := nsCodes[step]; ok {
		return nil, &NSError{Step: s, Err: errno & (1<<spaceShift - 1), Space: int(value >> spaceShift)}
	}
	switch step {
	case starterLimit:
		return nil, &LimitError{Err: errno}
	case starterUsage:
		return nil, errors.New("the copy of hail that starts the child got a wrong request")
	}
	return nil, errno
}

// readStarted reads the pipe of errors errR of the starter p until it closes. It
// returns the process of the program, which is p, or the last process whose ID
// came on the pipe (ns_enter.go). It waits for every other process, and for all
// of them when a step failed. It then returns the code of the step and the number
// that came with it.
func readStarted(p *Process, errR *os.File) (*Process, byte, uint32, error) {
	var msg [starterMsg]byte
	var step byte
	var value uint32
	list := []*Process{p, nil, nil}
	short := false
	// The starter, its child and the fork of the child write one message each,
	// and one of them writes the step that failed.
	for range 4 {
		n, _ := readAll(errR, msg[:])
		if n == 0 {
			break
		}
		if n < starterMsg {
			short = true
			break
		}
		v := uint32(msg[1]) | uint32(msg[2])<<8 | uint32(msg[3])<<16 | uint32(msg[4])<<24
		switch msg[0] {
		case starterChild, starterFork:
			list[msg[0]-starterChild+1] = &Process{Pid: int(v)}
		default:
			step, value = msg[0], v
		}
	}
	last := p
	for _, q := range list {
		if q != nil {
			last = q
		}
	}
	for _, q := range list {
		if q != nil && (q != last || step != 0 || short) {
			_, _ = q.Wait()
		}
	}
	if short {
		return nil, 0, 0, errors.New("the copy of hail that starts the child failed")
	}
	return last, step, value, nil
}

// encodeRequest returns the request req of a starter as the starter reads
// it: each element ends with a NUL byte, which no argument of a program
// holds.
func encodeRequest(req []string) []byte {
	var b []byte
	for _, s := range req {
		b = append(append(b, s...), 0)
	}
	return b
}

// decodeRequest splits the request b of a starter into its elements.
func decodeRequest(b []byte) ([]string, error) {
	if len(b) == 0 || b[len(b)-1] != 0 {
		return nil, errors.New("starter: the request ends early")
	}
	return strings.Split(string(b[:len(b)-1]), "\x00"), nil
}

// joinSignals writes the numbers of sigs with commas between them.
func joinSignals(sigs []syscall.Signal) string {
	s := make([]string, len(sigs))
	for i, sig := range sigs {
		s[i] = strconv.Itoa(int(sig))
	}
	return strings.Join(s, ",")
}

// readAll reads from r until b is full or the data ends.
func readAll(r *os.File, b []byte) (int, error) {
	n := 0
	for n < len(b) {
		m, err := r.Read(b[n:])
		n += m
		if err != nil {
			return n, err
		}
	}
	return n, nil
}

// RunStarter runs a copy of hail as a starter or as a keeper (keeper.go),
// when args, the arguments of the process, ask for one. It returns false
// when they do not. Otherwise it does not return. A starter or a keeper
// first checks that its parent is the same binary, with the same user and
// group IDs (D48). A starter then reads its request from its pipe, sets
// the umask, the limits and the ignored signals that the request gives, and
// replaces the process with the child, or ends the process with status 127
// and writes the error on its pipe of errors.
//
// The main function of hail calls RunStarter after it runs an applet by
// the name of the binary, so that a link named after an applet never reads
// starterArg. A starter changes the umask and the limits of its own process
// before it runs the child, which is the start-up of that process, as D7
// allows.
func RunStarter(args []string) bool {
	if !IsStarter(args) {
		return false
	}
	if err := checkParent(); err != nil {
		fmt.Fprintf(os.Stderr, "hail: %s: %v\n", starterArg, err)
		os.Exit(127)
	}
	switch {
	case len(args) == 3 && args[2] == keeperArg:
		runKeeper()
		return true
	case len(args) != 2:
		fmt.Fprintf(os.Stderr, "hail: %s: the request comes on a pipe, not in the arguments\n", starterArg)
		os.Exit(127)
	}
	st, err := readStarter()
	if errors.Is(err, errNoMaps) {
		// hail reports the map that failed.
		os.Exit(127)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "hail: %v\n", err)
		failStarter(st.fd, starterUsage, syscall.EINVAL)
	}
	runStarter(st)
	return true
}

// IsStarter reports whether args are those of a starter or a keeper, for
// which [RunStarter] does not return false.
func IsStarter(args []string) bool {
	return len(args) > 1 && args[1] == starterArg
}

// starter holds the arguments of a starter.
type starter struct {
	// fd is the pipe of errors, or -1.
	fd int
	// files is the number of descriptors of the child, and closed the
	// standard descriptors that the child does not get.
	files    int
	closed   []int
	setUmask bool
	umask    int
	limits   []Limit
	ignore   []syscall.Signal
	dfl      []syscall.Signal
	settings Settings
	path     string
	argv     []string

	// ns holds the steps of the namespaces that the starter takes on.
	// nsDrop takes back the ambient capabilities that the starter got for
	// these steps.
	ns     Namespaces
	nsDrop bool
	// enterFiles names the files of ns.Enter that follow its Spaces.
	enterFiles []string
}

// parseStarter reads the elements of the request of a starter.
func parseStarter(args []string) (starter, error) {
	st := starter{fd: -1, files: 3}
	for len(args) > 0 {
		a := args[0]
		args = args[1:]
		if a == "--" {
			break
		}
		key, value, _ := strings.Cut(a, "=")
		switch key {
		case "files":
			n, err := strconv.Atoi(value)
			if err != nil || n < 3 || n > maxFiles {
				return st, fmt.Errorf("starter: bad count of descriptors %q", value)
			}
			st.files = n
		case "umask":
			n, err := strconv.ParseUint(value, 8, 32)
			if err != nil {
				return st, fmt.Errorf("starter: bad umask %q", value)
			}
			st.setUmask, st.umask = true, int(n)
		case "limit":
			parts := strings.Split(value, ":")
			if len(parts) != 3 {
				return st, fmt.Errorf("starter: bad limit %q", value)
			}
			res, err1 := strconv.Atoi(parts[0])
			soft, err2 := strconv.ParseUint(parts[1], 10, 64)
			hard, err3 := strconv.ParseUint(parts[2], 10, 64)
			if err1 != nil || err2 != nil || err3 != nil {
				return st, fmt.Errorf("starter: bad limit %q", value)
			}
			st.limits = append(st.limits, Limit{Resource: res, Soft: soft, Hard: hard})
		case "close":
			for _, f := range strings.Split(value, ",") {
				n, err := strconv.Atoi(f)
				if err != nil || n < 0 || n > 2 {
					return st, fmt.Errorf("starter: bad descriptor %q", f)
				}
				st.closed = append(st.closed, n)
			}
		case "ignore", "default":
			for _, f := range strings.Split(value, ",") {
				n, err := strconv.Atoi(f)
				if err != nil || n <= 0 {
					return st, fmt.Errorf("starter: bad signal %q", f)
				}
				if key == "ignore" {
					st.ignore = append(st.ignore, syscall.Signal(n))
				} else {
					st.dfl = append(st.dfl, syscall.Signal(n))
				}
			}
		case "nswait":
			// The starter saw it before the request ended (ns_maps.go).
		case "nsprop", "nsroot", "nsdir", "nsproc", "nsgid", "nsuid", "nsunshare", "nstime", "nsdrop", "nscaps", "nsdeath":
			if err := st.parseNS(key, value); err != nil {
				return st, err
			}
		default:
			ok, err := st.parseEnter(key, value)
			if !ok && err == nil {
				ok, err = st.settings.parseSetting(key, value)
			}
			if err != nil {
				return st, err
			}
			if !ok {
				return st, fmt.Errorf("starter: unknown argument %q", a)
			}
		}
	}
	if len(args) < 2 {
		return st, errors.New("starter: no command")
	}
	st.path, st.argv = args[0], args[1:]
	return st, nil
}
