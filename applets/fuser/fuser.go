// Package fuser is the applet fuser, which follows fuser of psmisc (D47,
// D51). It finds the processes that use a file, a file system or a port,
// from the part Procs of the host, and can send them a signal through the
// part Signals. It reads its arguments by hand, as psmisc does, so that a
// signal can be given as -NAME.
package fuser

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/openfiles"
	"github.com/xo/hail/applets/internal/proc"
	"github.com/xo/hail/applets/internal/sigtab"
)

// Fuser is the applet fuser.
var Fuser = &applet.Command{Name: "fuser", Run: run}

// options holds what the flags of fuser ask for.
type options struct {
	all, interactive, kill, mount, isMount, silent, user, verbose, write bool
	space                                                                string
	sig                                                                  int
	ipv4, ipv6                                                           bool
}

// The kinds of use of a file, in the order of the column ACCESS.
const (
	useFile = 1 << iota
	useWrite
	useRoot
	useCwd
	useExe
	useMap
)

// usageText is the usage of fuser, in the words of hail.
const usageText = `Usage: fuser [-fIMuvw] [-a|-s] [-4|-6] [-c|-m|-n SPACE] [-k [-i] [-SIGNAL]] NAME...
       fuser -l
       fuser -V
List the processes that use each file, file system or port NAME.
`

// run runs fuser.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := options{sig: int(syscall.SIGKILL), space: "file"}
	var names []string
	args := inv.Args[1:]
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			names = append(names, args[i+1:]...)
			break
		}
		if len(a) < 2 || a[0] != '-' {
			names = append(names, a)
			continue
		}
		if strings.HasPrefix(a, "--") {
			long := map[string]byte{"all": 'a', "interactive": 'i', "inode": 'I', "kill": 'k', "list-signals": 'l',
				"mount": 'm', "ismountpoint": 'M', "namespace": 'n', "silent": 's', "user": 'u', "verbose": 'v',
				"writeonly": 'w', "version": 'V', "ipv4": '4', "ipv6": '6', "help": 'h'}
			c, ok := long[a[2:]]
			if !ok {
				return usage(inv)
			}
			a = "-" + string(c)
		}
		if n, ok := sigtab.Parse(a[1:]); ok && (a[1] < 'a' || a[1] > 'z') {
			o.sig = n
			continue
		}
		for j := 1; j < len(a); j++ {
			switch a[j] {
			case 'a':
				o.all = true
			case 'c', 'm':
				o.mount = true
			case 'f', 'I':
			case 'i':
				o.interactive = true
			case 'k':
				o.kill = true
			case 'l':
				return listSignals(inv)
			case 'M':
				o.isMount = true
			case 'n':
				if j+1 < len(a) {
					o.space = a[j+1:]
				} else if i+1 < len(args) {
					i++
					o.space = args[i]
				} else {
					return usage(inv)
				}
				j = len(a)
				if o.space != "file" && o.space != "tcp" && o.space != "udp" {
					fmt.Fprintf(inv.Stderr, "Invalid namespace name\n")
					return usage(inv)
				}
			case 's':
				o.silent = true
			case 'u':
				o.user = true
			case 'v':
				o.verbose = true
			case 'w':
				o.write = true
			case 'V':
				inv.WriteVersion()
				return applet.Exit(0)
			case '4':
				o.ipv4 = true
			case '6':
				o.ipv6 = true
			default:
				return usage(inv)
			}
		}
	}
	if len(names) == 0 {
		io.WriteString(inv.Stderr, "No process specification given\n")
		return usage(inv)
	}
	if o.all && o.silent {
		io.WriteString(inv.Stderr, "all option cannot be used with silent option.\n")
		return usage(inv)
	}
	f := &finder{inv: inv, o: o, out: bufio.NewWriter(inv.Stdout), in: bufio.NewReader(inv.Stdin)}
	status := 1
	for _, name := range names {
		if ctx.Err() != nil {
			return applet.Canceled(ctx)
		}
		if f.name(name) {
			status = 0
		}
	}
	if err := f.out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(status)
}

// usage writes the line of usage, and returns the status 1.
func usage(inv *applet.Invocation) applet.Result {
	io.WriteString(inv.Stderr, usageText)
	return applet.Exit(1)
}

// listSignals writes the names of the signals, as fuser -l does.
func listSignals(inv *applet.Invocation) applet.Result {
	out := bufio.NewWriter(inv.Stdout)
	col := 0
	for _, e := range sigtab.Entries(false) {
		if e.Name == "IOT" || e.Name == "CLD" || e.Name == "IO" {
			continue
		}
		if col > 0 && col+1+len(e.Name) > 79 {
			out.WriteString("\n")
			col = 0
		}
		if col > 0 {
			out.WriteString(" ")
			col++
		}
		out.WriteString(e.Name)
		col += len(e.Name)
	}
	out.WriteString("\n")
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(0)
}

// finder finds the users of each name.
type finder struct {
	inv *applet.Invocation
	o   options
	out *bufio.Writer
	in  *bufio.Reader
}

// use is the use of a name by one process.
type use struct {
	p    *proc.Proc
	uses int
}

// target is what a name names: a path, a mount point, or a set of sockets.
type target struct {
	label   string
	path    string
	mount   string
	sockets []string
}

// name finds and reports the users of the name name. It reports whether
// any process uses it.
func (f *finder) name(name string) bool {
	inv := f.inv
	t, ok := f.resolve(name)
	if !ok {
		return false
	}
	procs, err := proc.Procs(inv)
	if err != nil {
		return false
	}
	all, err := proc.All(procs)
	if err != nil {
		return false
	}
	self, whole := proc.Self(inv)
	users := f.openers(procs, self, t)
	var found []use
	for _, p := range all {
		u := f.uses(procs, p, t)
		if slices.Contains(users, p.PID) {
			u |= useFile
		}
		if u != 0 {
			found = append(found, use{p, u})
		}
	}
	if len(found) == 0 && !f.o.all {
		return false
	}
	if !f.o.silent {
		f.report(t, found)
	}
	if f.o.kill {
		for _, u := range found {
			if whole && u.p.PID == self || f.o.write && u.uses&useWrite == 0 {
				continue
			}
			if f.o.interactive {
				fmt.Fprintf(inv.Stderr, "Kill process %d ? (y/N) ", u.p.PID)
				line, _ := f.in.ReadString('\n')
				if !strings.HasPrefix(line, "y") && !strings.HasPrefix(line, "Y") {
					continue
				}
			}
			if inv.Host.Signals != nil {
				inv.Host.Signals.Kill(u.p.PID, syscall.Signal(f.o.sig))
			}
		}
	}
	return len(found) > 0
}

// fileUsers is a part Procs that finds the processes that have a file open,
// as the part of Windows does, which cannot list the files of a process.
type fileUsers interface {
	FileUsers(name string) ([]int, error)
}

// openers returns the processes that have the file of t open, when procs
// finds them itself. When the system gives no way to see the open files,
// it writes that, because an answer without them is not whole.
func (f *finder) openers(procs applet.Procs, self int, t target) []int {
	if t.sockets != nil {
		return nil
	}
	if fu, ok := procs.(fileUsers); ok && t.mount == "" {
		pids, err := fu.FileUsers(t.path)
		// A file that the system does not hold, such as one in memory, has
		// no user.
		if err != nil && !errors.Is(err, fs.ErrNotExist) && !f.o.silent {
			fmt.Fprintf(f.inv.Stderr, "Cannot read the users of %s: %s\n", t.path, applet.ErrorText(err))
		}
		return pids
	}
	if _, err := openfiles.New(procs).Descriptors(self, 0); errors.Is(err, errors.ErrUnsupported) && !f.o.silent {
		io.WriteString(f.inv.Stderr, "Cannot read the open files of the processes on this system.\n")
	}
	return nil
}

// resolve reads the name name as a path or a port.
func (f *finder) resolve(name string) (target, bool) {
	inv := f.inv
	space := f.o.space
	port := name
	if i := strings.LastIndexByte(name, '/'); i >= 0 && (name[i+1:] == "tcp" || name[i+1:] == "udp") {
		port, space = name[:i], name[i+1:]
	}
	if space != "file" {
		port, _, _ = strings.Cut(port, ",")
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil {
			fmt.Fprintf(inv.Stderr, "Cannot resolve local port %s: Servname not supported for ai_socktype\n", port)
			return target{}, false
		}
		sockets, err := f.sockets(space, int(n))
		if err != nil {
			fmt.Fprintf(inv.Stderr, "Cannot read the sockets of the system: %s\n", applet.ErrorText(err))
			return target{}, false
		}
		return target{label: port + "/" + space, sockets: sockets}, true
	}
	real, err := inv.PhysicalPath(name, true)
	if err != nil {
		fmt.Fprintf(inv.Stderr, "Specified filename %s does not exist.\n", name)
		return target{}, false
	}
	t := target{label: real, path: real}
	mount := f.mountOf(real)
	if f.o.isMount && mount != real {
		fmt.Fprintf(inv.Stderr, "Specified filename %s is not a mountpoint.\n", real)
		return target{}, false
	}
	if f.o.mount {
		t.mount = mount
	}
	return t, true
}

// mounts returns the mounted file systems.
func (f *finder) mounts() []openfiles.Mount {
	procs := f.inv.Host.Procs
	if procs == nil {
		return nil
	}
	self, _ := proc.Self(f.inv)
	ms, _ := openfiles.New(procs).Mounts(self)
	return ms
}

// mountOf returns the mount point that holds the path p.
func (f *finder) mountOf(p string) string {
	best := "/"
	for _, m := range f.mounts() {
		if within(p, m.Point) && len(m.Point) > len(best) {
			best = m.Point
		}
	}
	return best
}

// within reports whether the path p is dir or under it.
func within(p, dir string) bool {
	return p == dir || dir == "/" || strings.HasPrefix(p, dir+"/")
}

// sockets returns the inodes of the sockets of the protocol space bound to
// the local port port, from /proc/net. It fails when the system does not
// give the sockets.
func (f *finder) sockets(space string, port int) ([]string, error) {
	procs := f.inv.Host.Procs
	if procs == nil {
		return nil, nil
	}
	var inodes []string
	files := []string{space, space + "6"}
	if f.o.ipv4 && !f.o.ipv6 {
		files = files[:1]
	} else if f.o.ipv6 && !f.o.ipv4 {
		files = files[1:]
	}
	for _, file := range files {
		buf, err := procs.ReadFile(0, "net/"+file)
		if errors.Is(err, errors.ErrUnsupported) {
			return nil, err
		}
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(buf), "\n")[1:] {
			fields := strings.Fields(line)
			if len(fields) < 10 {
				continue
			}
			_, hex, _ := strings.Cut(fields[1], ":")
			if p, err := strconv.ParseUint(hex, 16, 16); err == nil && int(p) == port {
				inodes = append(inodes, "socket:["+fields[9]+"]")
			}
		}
	}
	return inodes, nil
}

// uses returns the uses of the target t by the process p.
func (f *finder) uses(procs applet.Procs, p *proc.Proc, t target) int {
	match := func(link string) bool {
		link = strings.TrimSuffix(link, " (deleted)")
		switch {
		case t.sockets != nil:
			return slices.Contains(t.sockets, link)
		case t.mount != "":
			return strings.HasPrefix(link, "/") && within(link, t.mount) && f.mountOf(link) == t.mount
		}
		return proc.SameName(link, t.path)
	}
	files := openfiles.New(procs)
	u := 0
	for _, l := range []struct {
		name string
		use  int
	}{{"cwd", useCwd}, {"root", useRoot}, {"exe", useExe}} {
		if link, err := files.Link(p.PID, 0, l.name); err == nil && match(link) {
			u |= l.use
		}
	}
	fds, _ := files.Descriptors(p.PID, 0)
	for _, d := range fds {
		if d.Err != nil || !match(d.Target) {
			continue
		}
		u |= useFile
		if in, err := files.Info(p.PID, 0, d.FD); err == nil && in.Flags&(openfiles.WriteOnly|openfiles.ReadWrite) != 0 {
			u |= useWrite
		}
	}
	if t.sockets == nil && slices.ContainsFunc(files.MappedFiles(p.PID), match) {
		u |= useMap
	}
	return u
}

// userName returns the name of the real user of p, or its number.
func (f *finder) userName(p *proc.Proc) string {
	uid := p.IDs("Uid")[0]
	if uid < 0 {
		// Not every user of Windows has a number.
		return proc.Account(f.inv.Host.Procs, p.PID)
	}
	if users := f.inv.Host.Users; users != nil {
		if u, err := users.LookupUser("", uid, true); err == nil {
			return u.Name
		}
	}
	return strconv.Itoa(uid)
}

// report writes the users found of the target t: the IDs to the standard
// output, and the rest to the standard error.
func (f *finder) report(t target, found []use) {
	inv := f.inv
	errOut := bufio.NewWriter(inv.Stderr)
	defer errOut.Flush()
	if f.o.verbose {
		fmt.Fprintf(errOut, "%21sUSER        PID ACCESS COMMAND\n", "")
		label := t.label + ":"
		if len(label) > 20 {
			fmt.Fprintf(errOut, "%s\n", label)
			label = ""
		}
		if t.mount != "" && t.mount == t.path || t.path != "" && f.mountOf(t.path) == t.path {
			fmt.Fprintf(errOut, "%-21sroot     kernel mount %s\n", label, t.path)
			label = ""
		}
		for _, u := range found {
			fmt.Fprintf(errOut, "%-21s%-10s%5d %s %s\n", label, f.userName(u.p), u.p.PID, access(u.uses), u.p.Comm)
			label = ""
		}
		return
	}
	if len(found) == 0 {
		fmt.Fprintf(errOut, "%s:\n", t.label)
		return
	}
	fmt.Fprintf(errOut, "%-20s", t.label+":")
	for _, u := range found {
		errOut.Flush()
		fmt.Fprintf(f.out, " %5d", u.p.PID)
		f.out.Flush()
		for _, c := range []struct {
			use    int
			letter byte
		}{{useCwd, 'c'}, {useExe, 'e'}, {useRoot, 'r'}, {useMap, 'm'}} {
			if u.uses&c.use != 0 {
				errOut.WriteByte(c.letter)
			}
		}
		if f.o.user {
			fmt.Fprintf(errOut, "(%s)", f.userName(u.p))
		}
	}
	errOut.WriteString("\n")
}

// access returns the column ACCESS of the uses u.
func access(u int) string {
	b := []byte(".....")
	if u&useWrite != 0 {
		b[0] = 'F'
	} else if u&useFile != 0 {
		b[0] = 'f'
	}
	if u&useRoot != 0 {
		b[1] = 'r'
	}
	if u&useCwd != 0 {
		b[2] = 'c'
	}
	if u&useExe != 0 {
		b[3] = 'e'
	}
	if u&useMap != 0 {
		b[4] = 'm'
	}
	return string(b)
}
