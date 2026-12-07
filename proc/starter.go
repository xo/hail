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

// starterArg is the first argument of a copy of hail that is a starter.
const starterArg = "--hail-starter"

// Limit is a limit of a resource for a child, as setrlimit takes it.
type Limit struct {
	// Resource is the number of the resource, such as RLIMIT_NOFILE.
	Resource int
	// Soft and Hard are the limits. RLIM_INFINITY is no limit.
	Soft, Hard uint64
}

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
// The starter gets the files of the child, and one more descriptor, the
// end of a pipe on which it writes the error of a step that failed. The
// pipe closes when execve succeeds, so startStarter keeps the promise of
// [Start].
func startStarter(path string, argv []string, attr *Attr) (*Process, error) {
	if ns := attr.Namespaces; nsStarter(ns) && (attr.Starter == "" || ns.Unshare&cloneNewPID != 0) {
		// After unshare(CLONE_NEWPID), the runtime of Go in the starter
		// cannot start a thread.
		step := NSMount
		if ns.MountProc != "" {
			step = NSProcMount
		}
		return nil, &NSError{Step: step, Err: errors.ErrUnsupported}
	}
	if attr.Starter == "" {
		return nil, errors.New("no copy of hail can set the attributes of the child")
	}
	files := make([]*os.File, max(3, len(attr.Files)))
	copy(files, attr.Files)
	var closed []string
	for i, f := range files {
		if f == nil {
			closed = append(closed, strconv.Itoa(i))
		}
	}
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer func() { _ = r.Close() }()
	args := []string{attr.Starter, starterArg, "fd=" + strconv.Itoa(len(files))}
	if attr.SetUmask {
		args = append(args, "umask="+strconv.FormatUint(uint64(attr.Umask), 8))
	}
	for _, l := range attr.Limits {
		args = append(args, fmt.Sprintf("limit=%d:%d:%d", l.Resource, l.Soft, l.Hard))
	}
	if len(attr.Ignore) > 0 {
		args = append(args, "ignore="+joinSignals(attr.Ignore))
	}
	if len(attr.Default) > 0 {
		args = append(args, "default="+joinSignals(attr.Default))
	}
	if len(closed) > 0 {
		args = append(args, "close="+strings.Join(closed, ","))
	}
	args = append(args, attr.Settings.args()...)
	sa := *attr
	if ns := attr.Namespaces; nsStarter(ns) {
		args = append(args, nsArgs(ns)...)
		sa.Namespaces = starterNamespaces(ns)
	}
	args = append(args, "--", path)
	args = append(args, argv...)
	sa.Files = append(files, w)
	p, err := start(attr.Starter, args, &sa)
	_ = w.Close()
	if err != nil {
		return nil, err
	}
	var msg [starterMsg]byte
	n, _ := readAll(r, msg[:])
	if n == 0 {
		return p, nil
	}
	_, _ = p.Wait()
	if n < starterMsg {
		return nil, errors.New("the copy of hail that starts the child failed")
	}
	errno := syscall.Errno(uint32(msg[1]) | uint32(msg[2])<<8 | uint32(msg[3])<<16 | uint32(msg[4])<<24)
	if s, ok := codeSetting(msg[0]); ok {
		return nil, &AttrError{Setting: s, Pid: p.Pid, Err: errno}
	}
	if s, ok := nsCodes[msg[0]]; ok {
		return nil, &NSError{Step: s, Err: errno}
	}
	switch msg[0] {
	case starterLimit:
		return nil, fmt.Errorf("setting a limit: %w", errno)
	case starterUsage:
		return nil, errors.New("the copy of hail that starts the child got wrong arguments")
	}
	return nil, errno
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
// when they do not. Otherwise it does not return. A starter sets the umask,
// the limits and the ignored signals that args give, and replaces the
// process with the child, or ends the process with status 127 and writes
// the error on its pipe of errors.
//
// The main function of hail calls RunStarter first. A starter changes the
// umask and the limits of its own process before it runs the child, which
// is the start-up of that process, as D7 allows.
func RunStarter(args []string) bool {
	if len(args) < 2 || args[1] != starterArg {
		return false
	}
	if len(args) > 2 && args[2] == keeperArg {
		runKeeper(args[3:])
		return true
	}
	st, err := parseStarter(args[2:])
	if err != nil {
		fmt.Fprintf(os.Stderr, "hail: %v\n", err)
		failStarter(st.fd, starterUsage, syscall.EINVAL)
	}
	runStarter(st)
	return true
}

// starter holds the arguments of a starter.
type starter struct {
	// fd is the pipe of errors, or -1.
	fd       int
	setUmask bool
	umask    int
	limits   []Limit
	closed   []int
	ignore   []syscall.Signal
	dfl      []syscall.Signal
	settings Settings
	path     string
	argv     []string

	// ns holds the steps of the namespaces that the starter takes on, in
	// Propagation, Root, Dir, MountProc, SetGID, GID, SetUID and UID.
	ns Namespaces
}

// parseStarter reads the arguments of a starter after starterArg.
func parseStarter(args []string) (starter, error) {
	st := starter{fd: -1}
	for len(args) > 0 {
		a := args[0]
		args = args[1:]
		if a == "--" {
			break
		}
		key, value, _ := strings.Cut(a, "=")
		switch key {
		case "fd":
			n, err := strconv.Atoi(value)
			if err != nil || n < 3 {
				return st, fmt.Errorf("starter: bad descriptor %q", value)
			}
			st.fd = n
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
				if err != nil {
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
		case "nsprop", "nsroot", "nsdir", "nsproc", "nsgid", "nsuid":
			if err := st.parseNS(key, value); err != nil {
				return st, err
			}
		default:
			ok, err := st.settings.parseSetting(key, value)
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
