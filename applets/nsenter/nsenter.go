// Package nsenter is the applet nsenter, which follows nsenter of util-linux
// (D47, D51). It runs a program in the namespaces of another process, or in
// those that a file names.
//
// Linux refuses setns(2) for a user or a time namespace to a process with more
// than one thread, and a process of Go always has more than one. So the applet
// enters no namespace itself. It opens the files, and the runner starts the
// program as a new process that enters the namespaces between the fork and
// execve (D127). The applet waits for the program and ends with its status.
package nsenter

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/wrap"
	"github.com/xo/hail/proc"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Nsenter is the applet nsenter.
var Nsenter = &applet.Command{Name: "nsenter", Run: run}

// statusFail is the status of nsenter when it fails itself.
const statusFail = 1

// The namespaces, in the order in which nsenter enters them.
const (
	user = iota
	cgroup
	ipc
	uts
	net
	pid
	mount
	clock
	numKinds
)

// cloneNewUser is the flag of clone(2) for a user namespace.
const cloneNewUser = 0x10000000

// kinds holds the name of each namespace in /proc/PID/ns, and its flag of
// clone(2).
var kinds = [numKinds]struct {
	file string
	flag uintptr
}{
	user:   {"user", cloneNewUser},
	cgroup: {"cgroup", 0x02000000},
	ipc:    {"ipc", 0x08000000},
	uts:    {"uts", 0x04000000},
	net:    {"net", 0x40000000},
	pid:    {"pid", 0x20000000},
	mount:  {"mnt", 0x00020000},
	clock:  {"time", 0x00000080},
}

// id is the value of --setuid or --setgid.
type id struct {
	given, follow bool
	n             int
}

// options holds what the flags of nsenter ask for, and the files that they
// open.
type options struct {
	inv    *applet.Invocation
	target int
	inode  uint64
	// files holds the namespaces that a flag names, and wanted those of the
	// target.
	files  [numKinds]*os.File
	wanted [numKinds]bool
	// process is the descriptor of the target, for the namespaces of
	// processFlags.
	process      *os.File
	processFlags uintptr
	all          bool
	parent       bool
	socket       int

	uid, gid   id
	preserve   bool
	keepCaps   bool
	root, wd   place
	wdns       string
	hasWdns    bool
	env        bool
	noFork     bool
	joinCgroup bool
	environ    applet.Environ
	enter      proc.Enter
	// names holds the name of each namespace of enter in a message.
	names  []string
	opened []io.Closer
}

// place is the value of --root or --wd.
type place struct {
	given bool
	file  *os.File
}

// failure is a message of nsenter, which ends it with the status 1.
type failure string

func (f failure) Error() string {
	return string(f)
}

// failf returns a failure.
func failf(format string, a ...any) error {
	return failure(fmt.Sprintf(format, a...))
}

// run runs nsenter.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := &options{inv: inv, socket: -1}
	defer o.close()
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:         "run a program in the namespaces of another process",
		Operands:      "[PROGRAM [ARGUMENT]...]",
		Status:        statusFail,
		StopAtOperand: true,
		HelpShort:     "h",
		VersionShort:  "V",
		LongOptions: []string{"all", "help", "version", "target", "mount", "uts", "ipc", "net",
			"net-socket", "pid", "user", "cgroup", "time", "setuid", "setgid", "root", "wd", "wdns",
			"env", "no-fork", "join-cgroup", "preserve-credentials", "keep-caps", "user-parent",
			"follow-context"},
		Flags: o.flagSet(),
	})
	if !ok {
		return res
	}
	if err := o.open(); err != nil {
		inv.Errorf("%s", err)
		return applet.Exit(statusFail)
	}
	return o.exec(ctx, operands)
}

// absent is the value of a flag whose optional value is not there. No argument
// can hold it.
const absent = "\x00"

// flagSet returns the flags of nsenter, in the order of its help. A flag that
// names a file opens it at once, as nsenter does.
func (o *options) flagSet() *ox.FlagSet {
	hook := func(fn func(v string) error) ox.Option {
		return ox.Default(func(_ *ox.Context, v string) error {
			err := fn(v)
			if err == nil {
				return nil
			}
			o.inv.Errorf("%s", err)
			return &applet.Stop{Status: statusFail}
		})
	}
	optional := func(fn func(v string, given bool) error) ox.Option {
		return hook(func(v string) error {
			if v == absent {
				return fn("", false)
			}
			// "-n=FILE" gives the value "=FILE".
			return fn(strings.TrimPrefix(v, "="), true)
		})
	}
	space := func(kind int) ox.Option {
		return optional(func(v string, given bool) error {
			if !given {
				o.wanted[kind] = true
				return nil
			}
			return o.openSpace(kind, v)
		})
	}
	set := func(to *bool) func(*ox.Context) {
		return func(*ox.Context) { *to = true }
	}
	none := ox.NoArg(true, absent)
	file, dir := ox.OptionalValue("FILE|:NSID"), ox.OptionalValue("DIR")
	return ox.Flags().
		Hook("all", "enter all namespaces of the target", set(&o.all), ox.Short("a")).
		Var("target", "take the namespaces of the process PID", ox.HookT, hook(o.setTarget), ox.Short("t"), ox.Spec("PID[:INODE]")).
		Var("mount", "enter the mount namespace", ox.HookT, space(mount), ox.Short("m"), none, file).
		Var("uts", "enter the UTS namespace, for the host name", ox.HookT, space(uts), ox.Short("u"), none, file).
		Var("ipc", "enter the System V IPC namespace", ox.HookT, space(ipc), ox.Short("i"), none, file).
		Var("net", "enter the network namespace", ox.HookT, space(net), ox.Short("n"), none, file).
		Var("net-socket", "enter the network namespace of the socket FD of the target", ox.HookT, hook(func(v string) error {
			n, err := parseInt(v)
			if err != nil {
				return failf("failed to parse file descriptor: '%s'%s", v, err)
			}
			o.socket = n
			return nil
		}), ox.Short("N"), ox.Spec("FD")).
		Var("pid", "enter the PID namespace", ox.HookT, space(pid), ox.Short("p"), none, file).
		Var("cgroup", "enter the cgroup namespace", ox.HookT, space(cgroup), ox.Short("C"), none, file).
		Var("user", "enter the user namespace", ox.HookT, space(user), ox.Short("U"), none, file).
		Hook("user-parent", "enter the user namespace above that of the target", set(&o.parent)).
		Var("time", "enter the time namespace", ox.HookT, space(clock), ox.Short("T"), none, file).
		Var("setuid", "set the user ID in the namespaces, or take that of the target", ox.HookT, hook(func(v string) error {
			return o.uid.parse("uid", v)
		}), ox.Short("S"), ox.Spec("UID|follow")).
		Var("setgid", "set the group ID in the namespaces, or take that of the target", ox.HookT, hook(func(v string) error {
			return o.gid.parse("gid", v)
		}), ox.Short("G"), ox.Spec("GID|follow")).
		Hook("preserve-credentials", "keep the user and the group in a user namespace", set(&o.preserve)).
		Hook("keep-caps", "keep the capabilities of the user namespace", set(&o.keepCaps)).
		Var("root", "take DIR, or the root of the target, as the root directory", ox.HookT, optional(func(v string, given bool) error {
			return o.openPlace(&o.root, v, given)
		}), ox.Short("r"), none, dir).
		Var("wd", "run the program in DIR, or in the directory of the target", ox.HookT, optional(func(v string, given bool) error {
			if o.hasWdns {
				return failf("options --wdns and --wd cannot be combined")
			}
			return o.openPlace(&o.wd, v, given)
		}), ox.Short("w"), none, dir).
		Var("wdns", "run the program in DIR of the namespaces", ox.HookT, optional(func(v string, given bool) error {
			if o.wd.given {
				return failf("options --wd and --wdns cannot be combined")
			}
			if !given {
				v = "."
			}
			o.wdns, o.hasWdns = v, true
			return nil
		}), ox.Short("W"), none, dir).
		Hook("env", "take the environment of the target", set(&o.env), ox.Short("e")).
		Hook("no-fork", "run the program outside the PID namespace, with its children inside", set(&o.noFork), ox.Short("F")).
		Hook("join-cgroup", "join the cgroup of the target", set(&o.joinCgroup), ox.Short("c")).
		Var("follow-context", "take the SELinux context of the target", ox.HookT, ox.Default(func(*ox.Context) error {
			o.inv.Errorf("--follow-context is not supported by this nsenter")
			return &applet.Stop{Status: statusFail}
		}), ox.Short("Z"), ox.NoArg(true, ""))
}

// numError is the error of a number: its text follows the quoted number in the
// message of nsenter.
type numError string

func (e numError) Error() string {
	return string(e)
}

// The errors of a number that is not one, and of one that is too large.
const (
	errSyntax = numError("")
	errRange  = numError(": Numerical result out of range")
)

// parseUint reads a number as strtoul of C reads it, with spaces and a plus sign
// before it. A negative number is out of range.
func parseUint(s string) (uint64, error) {
	t := strings.TrimLeft(s, " \t\n\v\f\r")
	if strings.HasPrefix(t, "-") {
		return 0, errRange
	}
	t = strings.TrimPrefix(t, "+")
	if t == "" || strings.Trim(t, "0123456789") != "" {
		return 0, errSyntax
	}
	n, err := strconv.ParseUint(t, 10, 64)
	if err != nil {
		return 0, errRange
	}
	return n, nil
}

// parseInt reads a number of 32 bits, which can be negative.
func parseInt(s string) (int, error) {
	t := strings.TrimLeft(s, " \t\n\v\f\r")
	neg := strings.HasPrefix(t, "-")
	if neg {
		t = t[1:]
		if strings.HasPrefix(t, "+") {
			return 0, errSyntax
		}
	}
	n, err := parseUint(t)
	switch {
	case err != nil:
		return 0, err
	case n > 1<<31-1:
		return 0, errRange
	case neg:
		return -int(n), nil
	}
	return int(n), nil
}

// parse reads the value v of the flag for what, "uid" or "gid". The kernel takes
// the low 32 bits of a number.
func (i *id) parse(what, v string) error {
	if v == "follow" {
		*i = id{given: true, follow: true}
		return nil
	}
	n, err := parseUint(v)
	if err != nil {
		return failf("failed to parse %s: '%s'%s", what, v, err)
	}
	*i = id{given: true, n: int(uint32(n))}
	return nil
}

// setTarget reads the value of --target: PID, or PID:INODE. With an inode, it
// makes sure that the process is still the one that the user means.
func (o *options) setTarget(v string) error {
	num, ino, hasInode := strings.Cut(v, ":")
	n, err := parseUint(num)
	if err != nil || n == 0 || n > 1<<31-1 {
		return failf("invalid PID argument")
	}
	o.target, o.inode = int(n), 0
	if !hasInode {
		return nil
	}
	if o.inode, err = parseUint(ino); err != nil || o.inode == 0 {
		return failf("invalid PID argument")
	}
	if o.inv.Host.NamespaceFiles == nil {
		return errNoNamespaces()
	}
	f, err := o.inv.Host.NamespaceFiles.Process(o.target, o.inode)
	if err != nil {
		return failf("failed to obtain a valid file descriptor for PID %d: %s", o.target, applet.ErrorText(err))
	}
	return f.Close()
}

// errNoNamespaces is the error on a system without namespaces.
func errNoNamespaces() error {
	return failf("cannot enter namespaces: not supported on %s", runtime.GOOS)
}

// openPath opens the file name to read.
func (o *options) openPath(name string) (*os.File, error) {
	f, err := o.openFile(name, vfs.O_RDONLY)
	if err != nil {
		return nil, failf("cannot open %s: %s", name, applet.ErrorText(err))
	}
	return f, nil
}

// openFile opens the file name, and keeps it until nsenter ends.
func (o *options) openFile(name string, flag int) (*os.File, error) {
	if name == "" {
		return nil, syscall.ENOENT
	}
	f, err := o.inv.OpenFile(name, flag, 0)
	if err != nil {
		return nil, err
	}
	o.opened = append(o.opened, f)
	osf, ok := f.(*os.File)
	if !ok {
		// A file in memory has no descriptor to give the program.
		return nil, syscall.EINVAL
	}
	return osf, nil
}

// close closes the files that nsenter opened.
func (o *options) close() {
	for _, f := range o.opened {
		_ = f.Close()
	}
}

// procPath returns the path of the file name of the target in /proc.
func (o *options) procPath(name string) string {
	return "/proc/" + strconv.Itoa(o.target) + "/" + name
}

// openSpace opens the namespace that v names, which is a file or ":ID".
func (o *options) openSpace(kind int, v string) error {
	num, byID := strings.CutPrefix(v, ":")
	if !byID {
		f, err := o.openPath(v)
		o.files[kind] = f
		return err
	}
	n, err := parseUint(num)
	if err != nil {
		return failf("failed to parse nsid: %s", num)
	}
	if o.inv.Host.NamespaceFiles == nil {
		return errNoNamespaces()
	}
	f, err := o.inv.Host.NamespaceFiles.ByID(n)
	if err != nil {
		return failf("cannot open namespace of id %d: %s", n, applet.ErrorText(err))
	}
	o.opened = append(o.opened, f)
	o.files[kind] = f
	return nil
}

// openPlace opens the directory v of --root or --wd. Without a value, open opens
// the one of the target later.
func (o *options) openPlace(p *place, v string, given bool) error {
	*p = place{given: true}
	if !given {
		return nil
	}
	f, err := o.openPath(v)
	p.file = f
	return err
}

// open opens what the flags ask for of the target, in the order of nsenter, and
// fills o.enter.
func (o *options) open() error {
	if o.all {
		if err := o.wantAll(); err != nil {
			return err
		}
	}
	if err := o.openTarget(); err != nil {
		return err
	}
	var err error
	if o.root.given && o.root.file == nil {
		if o.root.file, err = o.openOfTarget("root", "root"); err != nil {
			return err
		}
	}
	if o.wd.given && o.wd.file == nil {
		if o.wd.file, err = o.openOfTarget("cwd", "cwd"); err != nil {
			return err
		}
	}
	o.enter.Root, o.enter.Dir = o.root.file, o.wd.file
	o.enter.OpenDir, o.enter.DirPath = o.hasWdns, o.wdns
	if o.env {
		if err := o.readEnv(); err != nil {
			return err
		}
	}
	if o.uid.follow || o.gid.follow {
		f, err := o.openOfTarget("", "")
		if err != nil {
			return err
		}
		o.enter.Owner, o.enter.OwnerUID, o.enter.OwnerGID = f, o.uid.follow, o.gid.follow
	}
	if o.joinCgroup {
		if err := o.openCgroup(); err != nil {
			return err
		}
	}
	if o.socket != -1 {
		if err := o.openSocket(); err != nil {
			return err
		}
	}
	o.spaces()
	if len(o.enter.Spaces) == 0 {
		return failf("no namespace specified")
	}
	if o.inv.Host.NamespaceFiles == nil {
		return errNoNamespaces()
	}
	return nil
}

// userEntered reports whether the program enters a user namespace.
func (o *options) userEntered() bool {
	return o.files[user] != nil || o.processFlags&cloneNewUser != 0
}

// namespaces returns what the runner gives the program.
func (o *options) namespaces() *proc.Namespaces {
	ns := &proc.Namespaces{UID: o.uid.n, GID: o.gid.n, SetUID: o.uid.given, SetGID: o.gid.given, Enter: &o.enter}
	o.enter.LooseGroups = o.preserve
	if o.userEntered() && !o.preserve {
		ns.SetUID, ns.SetGID = true, true
		// The IDs are 0 unless a flag gives them.
		// The rights of nsenter to drop its groups can end with its own user
		// namespace.
		o.enter.EarlyGroups = true
		ns.KeepCaps = o.keepCaps
	}
	o.enter.Fork = !o.noFork && (o.files[pid] != nil || o.processFlags&kinds[pid].flag != 0)
	return ns
}

// exec runs the program argv in the namespaces, or a login shell, and gives its
// status.
func (o *options) exec(ctx context.Context, argv []string) applet.Result {
	sub := *o.inv
	if o.env {
		sub.Env = o.environ
	}
	attr := applet.ProcAttr{Namespaces: o.namespaces()}
	name := ""
	if len(argv) == 0 {
		name = o.shell(&sub)
		argv, attr.Arg0 = []string{name}, "-"+path.Base(name)
		if !strings.Contains(name, "/") {
			// nsenter runs the shell by its path, without a search of PATH.
			argv[0] = "./" + name
		}
	} else {
		name = argv[0]
	}
	signals, stop := o.signals()
	defer stop()
	attr.Signals = signals
	res, err := wrap.Run(ctx, &sub, argv, attr)
	if err == nil {
		return res
	}
	var ne *proc.NSError
	if errors.As(err, &ne) {
		o.inv.Errorf("%s", o.stepText(ne))
		return applet.Exit(statusFail)
	}
	o.inv.Errorf("failed to execute %s: %s", name, applet.ErrorText(err))
	if errors.Is(err, wrap.ErrNoRunner) {
		return applet.Exit(wrap.StatusCannot)
	}
	return applet.Exit(wrap.Status(err))
}

// shell returns the shell that runs without a program: $SHELL, or the shell of
// the user of the program in the database of users, or /bin/sh. nsenter reads the
// database inside the namespaces, and the applet the one outside.
func (o *options) shell(inv *applet.Invocation) string {
	if s, ok := inv.Env.Lookup("SHELL"); ok && s != "" {
		return s
	}
	if users := inv.Host.Users; users != nil {
		uid := o.uid.n
		if !o.uid.given && (o.preserve || !o.userEntered()) || o.uid.follow {
			ids, err := users.IDs()
			if err != nil {
				return "/bin/sh"
			}
			uid = ids.UID
		}
		if u, err := users.LookupUser("", uid, true); err == nil && u.Shell != "" {
			return u.Shell
		}
	}
	return "/bin/sh"
}

// signals passes signals on to the program of a whole process. nsenter becomes
// its program, so a signal for its process ID reaches the program. The applet
// waits for the program instead, and sends on what another process sends to it.
// SIGINT and SIGQUIT come from the terminal, which sends them to the program too,
// so the applet drops them and waits for the end of the program. With a PID
// namespace, nsenter waits too, and passes no signal on.
func (o *options) signals() (<-chan syscall.Signal, func()) {
	if !o.inv.Whole || o.enter.Fork {
		return nil, func() {}
	}
	const sigQuit, sigUsr1, sigUsr2 = syscall.Signal(3), syscall.Signal(10), syscall.Signal(12)
	got, stop := o.inv.WatchSignals(o.inv.Unignored(syscall.SIGINT, sigQuit, wrap.SIGHUP, syscall.SIGTERM, sigUsr1, sigUsr2)...)
	send, done := make(chan syscall.Signal), make(chan struct{})
	task := applet.Go(func() {
		for {
			var sig os.Signal
			select {
			case <-done:
				return
			case sig = <-got:
			}
			s, ok := sig.(syscall.Signal)
			if !ok || s == syscall.SIGINT || s == sigQuit {
				continue
			}
			select {
			case <-done:
				return
			case send <- s:
			}
		}
	})
	return send, func() {
		close(done)
		_ = task.Wait()
		stop()
	}
}

// stepText returns the message for the step of the namespaces that failed.
func (o *options) stepText(ne *proc.NSError) string {
	if errors.Is(ne.Err, errors.ErrUnsupported) && ne.Step == proc.NSFork {
		return "cannot enter namespaces: not supported on this processor"
	}
	text := applet.ErrorText(ne.Err)
	switch ne.Step {
	case proc.NSEnter:
		name := "namespaces"
		if ne.Space < len(o.names) {
			name = o.names[ne.Space]
		}
		return fmt.Sprintf("reassociate to %s failed: %s", name, text)
	case proc.NSCgroup:
		return "write cgroup.procs failed: " + text
	case proc.NSDirPath:
		return "cannot open current working directory: " + text
	case proc.NSRootDir:
		return "change directory by root file descriptor failed: " + text
	case proc.NSRoot:
		return "chroot failed: " + text
	case proc.NSWorkDir:
		return "change directory by working directory file descriptor failed: " + text
	case proc.NSDir:
		return "cannot change the directory: " + text
	case proc.NSOwner:
		return "cannot read the user of the target: " + text
	case proc.NSFork:
		return "fork failed: " + text
	case proc.NSGroups:
		return "setgroups failed: " + text
	case proc.NSGID:
		return "setgid() failed: " + text
	case proc.NSUID:
		return "setuid() failed: " + text
	case proc.NSCaps:
		return "cannot keep the capabilities: " + text
	}
	return "cannot enter the namespaces: " + text
}
