// Package unshare is the applet unshare, which follows unshare of
// util-linux (D47, D51). It runs a program in new namespaces: mount, UTS,
// IPC, network, PID, user, cgroup and time, with maps of the IDs of a new
// user namespace, another root directory, another directory, and IDs
// inside the namespaces. Without a program it runs $SHELL, or /bin/sh.
//
// Linux refuses unshare(CLONE_NEWUSER) to a process with more than one
// thread, and a process of Go always has more than one. So the applet does
// not take the namespaces itself, as unshare does. It starts the program
// as a new process that takes them between the fork and execve, waits for
// it, and ends with its status (D57). Without --fork, a new PID namespace
// holds the children of the program, as with unshare. A new time
// namespace holds the program after execve, as with unshare.
//
// A user that is not root cannot write a map of more than one ID. The
// programs newuidmap and newgidmap of the host write the maps of
// --map-auto, --map-subids, --map-users and --map-groups, while the program
// waits in its new user namespace (maps.go). Root writes them itself.
//
// os/exec cannot wait for such a map between the fork and execve, mount
// proc, write the offsets of the clocks, or give the mounts a propagation
// other than private. So a build by Go runs the program for these options
// through the starter, a copy of hail. A standalone binary has no starter,
// so a build by Go refuses these options there. A build by TinyGo takes
// these steps in its own child.
package unshare

import (
	"context"
	"errors"
	"path"
	"strconv"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/oldopt"
	"github.com/xo/hail/applets/internal/wrap"
	"github.com/xo/hail/proc"
	"github.com/xo/ox"
)

// Unshare is the applet unshare.
var Unshare = &applet.Command{Name: "unshare", Run: run}

// argFlags is how unshare walks its arguments, for [oldopt.Alone].
var argFlags = oldopt.Flags{
	Short:    "muinpUCTlRwSGrcfhV",
	ShortArg: "lRwSG",
	LongArg: []string{"load-interp", "propagation", "root", "wd", "setuid", "setgid", "map-user",
		"map-group", "map-users", "map-groups", "owner", "setgroups", "monotonic", "boottime"},
	Posix: true,
}

// statusFail is the status of unshare when it fails itself.
const statusFail = 1

// The flags of clone(2) and unshare(2) for the namespaces.
const (
	cloneNewTime   = 0x00000080
	cloneNewNS     = 0x00020000
	cloneNewCgroup = 0x02000000
	cloneNewUTS    = 0x04000000
	cloneNewIPC    = 0x08000000
	cloneNewUser   = 0x10000000
	cloneNewPID    = 0x20000000
	cloneNewNet    = 0x40000000
)

// sigKill is the default signal of --kill-child.
const sigKill = 9

// options holds what the flags of unshare ask for.
type options struct {
	flags       uintptr
	fork        bool
	killChild   int
	mapUser     int
	mapGroup    int
	setgroups   string
	propagation string
	mountProc   string
	root, wd    string
	hasRoot     bool
	hasWd       bool
	setUID      int
	setGID      int
	keepCaps    bool
	// monotonic and boottime are the offsets of the clocks, or nil.
	monotonic, boottime *int64
	unsupported         string
	// users and groups hold the ranges of the options of maps.go, and
	// forward is --forward-signals.
	users, groups idRanges
	forward       bool
}

// run runs unshare.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := &options{mapUser: -1, mapGroup: -1, setUID: -1, setGID: -1, propagation: "private"}
	// The short form of a namespace takes no file, as in "-m=x".
	sub := *inv
	sub.Args = append(inv.Args[:1:1], oldopt.Alone(inv.Args[1:], argFlags, "muinpUCT")...)
	inv = &sub
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:         "run a program in new namespaces",
		Operands:      "[PROGRAM [ARGUMENT]...]",
		Status:        statusFail,
		StopAtOperand: true,
		HelpShort:     "h",
		VersionShort:  "V",
		LongOptions: []string{"help", "version", "mount", "uts", "ipc", "net", "pid", "user",
			"cgroup", "time", "fork", "forward-signals", "kill-child", "mount-proc",
			"mount-binfmt", "map-user", "map-users", "map-group", "map-groups",
			"map-root-user", "map-current-user", "map-auto", "map-subids", "propagation",
			"setgroups", "keep-caps", "setuid", "setgid", "root", "wd", "monotonic",
			"boottime", "load-interp", "owner"},
		Flags: o.flagSet(inv),
	})
	if !ok {
		return res
	}
	if o.unsupported != "" {
		inv.Errorf("%s is not supported by this unshare", o.unsupported)
		return applet.Exit(statusFail)
	}
	if o.setgroups == "allow" && o.mapGroup != -1 && !o.groups.given {
		inv.Errorf("options --setgroups=allow and --map-group are mutually exclusive")
		return applet.Exit(statusFail)
	}
	if (o.monotonic != nil || o.boottime != nil) && o.flags&cloneNewTime == 0 {
		inv.Errorf("options --monotonic and --boottime require unsharing of a time namespace (-T)")
		return applet.Exit(statusFail)
	}
	if o.setgroups != "" && o.flags&cloneNewUser == 0 {
		// unshare writes the file of its own process, in the first
		// user namespace, which a user that is not root cannot open.
		inv.Errorf("cannot open /proc/self/setgroups: %s", applet.ErrorText(syscall.EACCES))
		return applet.Exit(statusFail)
	}
	if o.setgroups == "deny" && (o.mapGroup != -1 || !o.groups.empty()) {
		// unshare writes deny once for --map-group, or after the map of
		// the ranges, and the kernel refuses the second write.
		inv.Errorf("write failed /proc/self/setgroups: %s", applet.ErrorText(syscall.EPERM))
		return applet.Exit(statusFail)
	}
	argv, name := operands, ""
	if len(argv) == 0 {
		shell, ok := inv.Env.Lookup("SHELL")
		if !ok || shell == "" {
			shell = "/bin/sh"
		}
		// unshare runs the shell by its path, without a search of PATH.
		argv, name = []string{shell}, shell
		if !strings.Contains(shell, "/") {
			argv[0] = "./" + shell
		}
	}
	return o.exec(ctx, inv, argv, name)
}

// flagSet returns the flags of unshare, in the order of its help.
func (o *options) flagSet(inv *applet.Invocation) *ox.FlagSet {
	stop := func(format string, a ...any) error {
		inv.Errorf(format, a...)
		return &applet.Stop{Status: statusFail}
	}
	ns := func(flag uintptr) func(*ox.Context, string) error {
		return func(_ *ox.Context, v string) error {
			o.flags |= flag
			if v != "" && o.unsupported == "" {
				o.unsupported = "a file to keep a namespace"
			}
			return nil
		}
	}
	unsupported := func(name string) func(*ox.Context, string) error {
		return func(*ox.Context, string) error {
			if o.unsupported == "" {
				o.unsupported = "--" + name
			}
			return nil
		}
	}
	mapID := func(isGroup bool) func(*ox.Context, string) error {
		return func(_ *ox.Context, v string) error {
			id, ok := mapID(inv, v, isGroup)
			if !ok {
				what := "uid"
				if isGroup {
					what = "gid"
				}
				return stop("failed to parse %s '%s'", what, v)
			}
			o.flags |= cloneNewUser
			if isGroup {
				o.mapGroup = id
			} else {
				o.mapUser = id
			}
			return nil
		}
	}
	setID := func(what string, to *int) func(*ox.Context, string) error {
		return func(_ *ox.Context, v string) error {
			id, err := parseID(v)
			if err != nil {
				return stop("failed to parse %s: '%s'%s", what, v, err)
			}
			*to = id
			return nil
		}
	}
	mapIDs := func(to *idRanges, isGroup bool) func(*ox.Context, string) error {
		return func(_ *ox.Context, v string) error {
			o.flags |= cloneNewUser
			if err := to.add(inv, v, isGroup); err != nil {
				return stop("%s", err)
			}
			return nil
		}
	}
	both := func(v string) func(*ox.Context, string) error {
		return func(c *ox.Context, _ string) error {
			if err := mapIDs(&o.users, false)(c, v); err != nil {
				return err
			}
			return mapIDs(&o.groups, true)(c, v)
		}
	}
	offset := func(clock string, to **int64) func(*ox.Context, string) error {
		return func(_ *ox.Context, v string) error {
			n, err := parseOffset(v)
			if err != nil {
				return stop("failed to parse %s offset: '%s'%s", clock, v, err)
			}
			*to = &n
			return nil
		}
	}
	hook := func(fn func()) func(*ox.Context) {
		return func(*ox.Context) { fn() }
	}
	optional := func(spec string) ox.Option {
		return ox.OptionalValue(spec)
	}
	return ox.Flags().
		Var("mount", "make a new mount namespace", ox.HookT, ox.Default(ns(cloneNewNS)), ox.Short("m"), optional("FILE")).
		Var("uts", "make a new UTS namespace, for the host name", ox.HookT, ox.Default(ns(cloneNewUTS)), ox.Short("u"), optional("FILE")).
		Var("ipc", "make a new System V IPC namespace", ox.HookT, ox.Default(ns(cloneNewIPC)), ox.Short("i"), optional("FILE")).
		Var("net", "make a new network namespace", ox.HookT, ox.Default(ns(cloneNewNet)), ox.Short("n"), optional("FILE")).
		Var("pid", "make a new PID namespace", ox.HookT, ox.Default(ns(cloneNewPID)), ox.Short("p"), optional("FILE")).
		Var("user", "make a new user namespace", ox.HookT, ox.Default(ns(cloneNewUser)), ox.Short("U"), optional("FILE")).
		Var("cgroup", "make a new cgroup namespace", ox.HookT, ox.Default(ns(cloneNewCgroup)), ox.Short("C"), optional("FILE")).
		Var("time", "make a new time namespace", ox.HookT, ox.Default(ns(cloneNewTime)), ox.Short("T"), optional("FILE")).
		Var("mount-proc", "mount proc at DIR, /proc by default, in a new mount namespace", ox.HookT, ox.Default(func(_ *ox.Context, v string) error {
			if v == "" {
				v = "/proc"
			}
			o.mountProc = v
			o.flags |= cloneNewNS
			return nil
		}), optional("DIR")).
		Var("mount-binfmt", "mount binfmt_misc first", ox.HookT, ox.Default(unsupported("mount-binfmt")), optional("DIR")).
		Var("load-interp", "load a binfmt rule in the namespace", ox.HookT, ox.Default(unsupported("load-interp")), ox.Short("l"), ox.Spec("FILE")).
		Var("propagation", "set the propagation of the mounts: slave, shared, private or unchanged", ox.HookT,
			ox.Default(func(_ *ox.Context, v string) error {
				switch v {
				case "slave", "shared", "private", "unchanged":
					o.propagation = v
					return nil
				}
				return stop("unsupported propagation mode: %s", v)
			}), ox.Spec("MODE")).
		Var("root", "run the program with the root directory DIR", ox.HookT, ox.Default(func(_ *ox.Context, v string) error {
			o.root, o.hasRoot = v, true
			return nil
		}), ox.Short("R"), ox.Spec("DIR")).
		Var("wd", "run the program in the directory DIR", ox.HookT, ox.Default(func(_ *ox.Context, v string) error {
			o.wd, o.hasWd = v, true
			return nil
		}), ox.Short("w"), ox.Spec("DIR")).
		Var("setuid", "set the user ID in the namespaces", ox.HookT, ox.Default(setID("uid", &o.setUID)), ox.Short("S"), ox.Spec("UID")).
		Var("setgid", "set the group ID in the namespaces", ox.HookT, ox.Default(setID("gid", &o.setGID)), ox.Short("G"), ox.Spec("GID")).
		Var("map-user", "map the user to UID in a new user namespace", ox.HookT, ox.Default(mapID(false)), ox.Spec("UID|NAME")).
		Var("map-group", "map the group to GID in a new user namespace", ox.HookT, ox.Default(mapID(true)), ox.Spec("GID|NAME")).
		Hook("map-root-user", "map the user and the group to root in a new user namespace", hook(func() {
			o.flags |= cloneNewUser
			o.mapUser, o.mapGroup = 0, 0
		}), ox.Short("r")).
		Hook("map-current-user", "map the user and the group to themselves in a new user namespace", hook(func() {
			o.flags |= cloneNewUser
			o.mapUser, o.mapGroup = -2, -2
		}), ox.Short("c")).
		Var("map-auto", "map the ranges of the user in /etc/subuid and /etc/subgid to the IDs from 0", ox.HookT, ox.Default(both("auto")), ox.NoArg(true, "")).
		Var("map-subids", "map the ranges of the user in /etc/subuid and /etc/subgid to themselves", ox.HookT, ox.Default(both("subids")), ox.NoArg(true, "")).
		Var("map-users", "map COUNT users from OUTER to INNER, or take auto, subids or all", ox.HookT, ox.Default(mapIDs(&o.users, false)), ox.Spec("INNER:OUTER:COUNT")).
		Var("map-groups", "map COUNT groups from OUTER to INNER, or take auto, subids or all", ox.HookT, ox.Default(mapIDs(&o.groups, true)), ox.Spec("INNER:OUTER:COUNT")).
		Var("owner", "set the owner of the user namespace", ox.HookT, ox.Default(unsupported("owner")), ox.Spec("UID:GID")).
		Hook("fork", "run the program as a child of unshare", hook(func() { o.fork = true }), ox.Short("f")).
		Var("kill-child", "send SIGNAL, SIGKILL by default, to the program when unshare ends", ox.HookT,
			ox.Default(func(_ *ox.Context, v string) error {
				o.fork, o.killChild = true, sigKill
				if v != "" {
					sig, ok := wrap.ParseSignal(v)
					if !ok {
						return stop("unknown signal: %s", v)
					}
					o.killChild = sig
				}
				return nil
			}), optional("SIGNAL")).
		Hook("forward-signals", "send SIGTERM and SIGINT on to the program", hook(func() { o.fork, o.forward = true, true })).
		Var("setgroups", "allow or deny setgroups in a new user namespace", ox.HookT, ox.Default(func(_ *ox.Context, v string) error {
			if v != "allow" && v != "deny" {
				return stop("unsupported --setgroups argument '%s'", v)
			}
			o.setgroups = v
			return nil
		}), ox.Spec("allow|deny")).
		Hook("keep-caps", "keep the capabilities of the new user namespace", hook(func() { o.keepCaps = true })).
		Var("monotonic", "add SECONDS to the monotonic clock in a new time namespace", ox.HookT,
			ox.Default(offset("monotonic", &o.monotonic)), ox.Spec("SECONDS")).
		Var("boottime", "add SECONDS to the boot time clock in a new time namespace", ox.HookT,
			ox.Default(offset("boottime", &o.boottime)), ox.Spec("SECONDS"))
}

// mapID reads the user, or the group when isGroup is true, of --map-user
// or --map-group: a name of the database, or a number below 2^32-1.
func mapID(inv *applet.Invocation, s string, isGroup bool) (int, bool) {
	if users := inv.Host.Users; users != nil && s != "" {
		if isGroup {
			if g, err := users.LookupGroup(s, 0, false); err == nil {
				return g.GID, true
			}
		} else if u, err := users.LookupUser(s, 0, false); err == nil {
			return u.UID, true
		}
	}
	n, err := strconv.ParseUint(s, 10, 32)
	if err != nil || n == 1<<32-1 {
		return 0, false
	}
	return int(n), true
}

// numError is the error of a number: its text follows the quoted number
// in the message of unshare.
type numError string

func (e numError) Error() string {
	return string(e)
}

// parseID reads the number of --setuid or --setgid as strtoul of C reads
// it, without a minus sign. The kernel takes the low 32 bits.
func parseID(s string) (int, error) {
	t := strings.TrimLeft(s, " \t\n\v\f\r")
	if strings.HasPrefix(t, "-") {
		return 0, numError(": Numerical result out of range")
	}
	t = strings.TrimPrefix(t, "+")
	if t == "" || strings.Trim(t, "0123456789") != "" {
		return 0, numError("")
	}
	n, err := strconv.ParseUint(t, 10, 64)
	if err != nil {
		return 0, numError(": Numerical result out of range")
	}
	return int(uint32(n)), nil
}

// exec runs the program argv in the namespaces of o, and gives its status.
// The name of the program in a message is name, or argv[0] when name is
// empty.
func (o *options) exec(ctx context.Context, inv *applet.Invocation, argv []string, name string) applet.Result {
	ns := &proc.Namespaces{
		KeepCaps:  o.keepCaps,
		Setgroups: o.setgroups == "allow",
	}
	if o.fork {
		ns.Pdeathsig = o.killChild
	}
	for _, f := range []uintptr{cloneNewUTS, cloneNewIPC, cloneNewNet, cloneNewCgroup, cloneNewTime} {
		ns.Unshare |= o.flags & f
	}
	ns.Clone |= o.flags & cloneNewUser
	if o.flags&cloneNewPID != 0 {
		if o.fork {
			ns.Clone |= cloneNewPID
		} else {
			ns.Unshare |= cloneNewPID
		}
	}
	if o.flags&cloneNewNS != 0 {
		if o.propagation == "unchanged" {
			ns.Clone |= cloneNewNS
		} else {
			ns.Unshare |= cloneNewNS
			ns.Propagation = propagations[o.propagation]
		}
	}
	if o.flags&cloneNewUser != 0 {
		var ids applet.IDs
		if inv.Host.Users != nil {
			ids, _ = inv.Host.Users.IDs()
		}
		switch {
		case o.mapUser == -2:
			ns.UIDMap = []proc.IDMap{{Inner: ids.EUID, Outer: ids.EUID, Count: 1}}
		case o.mapUser >= 0:
			ns.UIDMap = []proc.IDMap{{Inner: o.mapUser, Outer: ids.EUID, Count: 1}}
		}
		switch {
		case o.mapGroup == -2:
			ns.GIDMap = []proc.IDMap{{Inner: ids.EGID, Outer: ids.EGID, Count: 1}}
		case o.mapGroup >= 0:
			ns.GIDMap = []proc.IDMap{{Inner: o.mapGroup, Outer: ids.EGID, Count: 1}}
		}
		if r := o.outerMaps(inv, ns, ids); r != nil {
			return *r
		}
	}
	if o.monotonic != nil {
		ns.TimeOffsets = append(ns.TimeOffsets, proc.TimeOffset{Clock: "monotonic", Seconds: *o.monotonic})
	}
	if o.boottime != nil {
		ns.TimeOffsets = append(ns.TimeOffsets, proc.TimeOffset{Clock: "boottime", Seconds: *o.boottime})
	}
	if o.setUID >= 0 {
		ns.SetUID, ns.UID = true, o.setUID
	}
	if o.setGID >= 0 {
		ns.SetGID, ns.GID = true, o.setGID
	}
	sub := *inv
	if o.hasRoot {
		if r := o.checkRoot(inv); r != nil {
			return *r
		}
		ns.Root = inv.Abs(o.root)
		ns.Dir = o.wd
	}
	if o.mountProc != "" {
		ns.MountProc = o.procDir(inv)
	}
	if o.hasWd {
		if r := o.checkWd(inv); r != nil {
			return *r
		}
		if !o.hasRoot {
			sub.Dir = inv.Abs(o.wd)
		}
	}
	ctx, signals, stop := o.signals(ctx, inv, ns)
	defer stop()
	res, err := wrap.Run(ctx, &sub, argv, applet.ProcAttr{Namespaces: ns, Signals: signals})
	if err == nil {
		return res
	}
	if errors.Is(err, proc.ErrMapsCanceled) {
		return applet.Canceled(ctx)
	}
	var ne *proc.NSError
	if errors.As(err, &ne) {
		if ne.Step == proc.NSMaps {
			return o.mapsError(inv, ne.Err)
		}
		o.nsError(inv, ns, ne)
		return applet.Exit(statusFail)
	}
	if name == "" {
		name = argv[0]
	}
	inv.Errorf("failed to execute %s: %s", name, applet.ErrorText(err))
	if errors.Is(err, wrap.ErrNoRunner) {
		return applet.Exit(wrap.StatusCannot)
	}
	return applet.Exit(wrap.Status(err))
}

// checkRoot fails as chroot(2) fails for a root directory that is missing
// or is not a directory.
func (o *options) checkRoot(inv *applet.Invocation) *applet.Result {
	var err error
	if o.root == "" {
		err = syscall.ENOENT
	} else if fi, serr := inv.Stat(o.root); serr != nil {
		err = serr
	} else if !fi.IsDir() {
		err = syscall.ENOTDIR
	}
	if err == nil {
		return nil
	}
	inv.Errorf("cannot change root directory to '%s': %s", o.root, applet.ErrorText(err))
	r := applet.Exit(statusFail)
	return &r
}

// checkWd fails as chdir(2) fails for a directory that is missing or is
// not a directory, inside the new root when there is one.
func (o *options) checkWd(inv *applet.Invocation) *applet.Result {
	dir := o.wd
	if o.hasRoot && strings.HasPrefix(dir, "/") {
		dir = strings.TrimSuffix(inv.Abs(o.root), "/") + dir
	}
	var err error
	if o.wd == "" {
		err = syscall.ENOENT
	} else if fi, serr := inv.Stat(dir); serr != nil {
		err = serr
	} else if !fi.IsDir() {
		err = syscall.ENOTDIR
	}
	if err == nil {
		return nil
	}
	inv.Errorf("cannot change directory to %s: %s", o.wd, applet.ErrorText(err))
	r := applet.Exit(statusFail)
	return &r
}

// nsError writes the message of the step of the namespaces that failed.
// Under Go, the step is not known, and the applet takes the step that the
// errno and the options make likely.
func (o *options) nsError(inv *applet.Invocation, ns *proc.Namespaces, ne *proc.NSError) {
	step := ne.Step
	if step == proc.NSUnknown {
		step = likelyStep(ns, ne.Err)
	}
	text := applet.ErrorText(ne.Err)
	if step == proc.NSMount && errors.Is(ne.Err, errors.ErrUnsupported) {
		inv.Errorf("--propagation %s is not supported by this build of unshare", o.propagation)
		return
	}
	switch step {
	case proc.NSTime:
		if errors.Is(ne.Err, errors.ErrUnsupported) {
			inv.Errorf("--monotonic and --boottime are not supported by this build of unshare")
			return
		}
		inv.Errorf("failed to write to /proc/self/timens_offsets: %s", text)
	case proc.NSMount:
		inv.Errorf("cannot change root filesystem propagation: %s", text)
	case proc.NSRoot:
		inv.Errorf("cannot change root directory to '%s': %s", o.root, text)
	case proc.NSDir:
		inv.Errorf("cannot change directory to %s: %s", o.wd, text)
	case proc.NSGroups:
		inv.Errorf("setgroups failed: %s", text)
	case proc.NSGID:
		inv.Errorf("setgid() failed: %s", text)
	case proc.NSUID:
		inv.Errorf("setuid() failed: %s", text)
	case proc.NSCaps:
		inv.Errorf("cannot keep the capabilities: %s", text)
	case proc.NSPdeathsig:
		inv.Errorf("prctl failed: %s", text)
	case proc.NSProcPropagation:
		inv.Errorf("cannot change %s filesystem propagation: %s", o.mountProc, text)
	case proc.NSProcMount:
		if errors.Is(ne.Err, errors.ErrUnsupported) {
			inv.Errorf("--mount-proc is not supported by this build of unshare")
			return
		}
		inv.Errorf("mount %s failed: %s", o.mountProc, text)
	default:
		inv.Errorf("unshare failed: %s", text)
	}
}

// likelyStep returns the step of the namespaces ns that most likely failed
// with err, for a build that does not tell the step.
func likelyStep(ns *proc.Namespaces, err error) proc.NSStep {
	user := ns.Clone&cloneNewUser != 0
	switch {
	case ns.Clone|ns.Unshare == 0 && ns.Root != "":
		return proc.NSRoot
	case !user && ns.Clone|ns.Unshare != 0:
		return proc.NSUnshare
	case ns.SetGID && !ns.Setgroups && errors.Is(err, syscall.EPERM):
		return proc.NSGroups
	case ns.SetUID && errors.Is(err, syscall.EINVAL) && mapped(ns.UIDMap, ns.UID):
		// The user ID is mapped, so setgid failed before setuid.
		return proc.NSGID
	case ns.SetUID && errors.Is(err, syscall.EINVAL):
		return proc.NSUID
	case ns.SetGID && errors.Is(err, syscall.EINVAL):
		return proc.NSGID
	}
	return proc.NSUnshare
}

// The flags of mount(2) for each propagation of --propagation. unchanged
// changes nothing.
var propagations = map[string]uintptr{
	"private": msRec | msPrivate,
	"slave":   msRec | msSlave,
	"shared":  msRec | msShared,
}

// The flags of mount(2) for a propagation.
const (
	msRec     = 0x4000
	msPrivate = 0x40000
	msSlave   = 0x80000
	msShared  = 0x100000
)

// procDir returns the path of --mount-proc for proc: an absolute path,
// inside the new root when there is one. unshare mounts proc after it
// changes the root and the directory, so a relative path starts at the
// directory of --wd.
func (o *options) procDir(inv *applet.Invocation) string {
	dir := o.mountProc
	if strings.HasPrefix(dir, "/") {
		return dir
	}
	switch {
	case o.hasRoot && strings.HasPrefix(o.wd, "/"):
		return path.Join(o.wd, dir)
	case o.hasRoot:
		return path.Join("/", o.wd, dir)
	case o.hasWd:
		return path.Join(inv.Abs(o.wd), dir)
	}
	return inv.Abs(dir)
}

// mapped reports whether the map m holds the ID inner.
func mapped(m []proc.IDMap, inner int) bool {
	for _, r := range m {
		if inner >= r.Inner && inner < r.Inner+r.Count {
			return true
		}
	}
	return false
}
