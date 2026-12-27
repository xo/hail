package mount

import (
	"context"
	"errors"
	"io/fs"
	"path"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/loops"
	"github.com/xo/hail/applets/internal/mounts"
	"github.com/xo/ox"
)

// Umount is the applet umount.
var Umount = &applet.Command{Name: "umount", Run: runUmount}

// maxStatus is the greatest status of a program. umount adds the statuses of
// its operands.
const maxStatus = 255

// defaultUmountTypes holds the types that umount -a leaves alone without -t.
const defaultUmountTypes = "noproc,devfs,devpts,sysfs,rpc_pipefs,nfsd,selinuxfs"

// exclusiveUmount holds the pairs of flags that umount does not take
// together.
var exclusiveUmount = [][]string{
	{"recursive", "read-only"}, {"recursive", "types"}, {"recursive", "all"}, {"all-targets", "all"},
}

// umounter holds the flags of umount.
type umounter struct {
	*caller
	all, allTargets, detach, force, lazy, recursive, readOnly, quiet bool
	types, testOpts                                                  string
	unsupported                                                      string
}

func (u *umounter) flagSet() *ox.FlagSet {
	mark := marker(u.inv, exclusiveUmount)
	set := func(long string, to *bool) func(*ox.Context) error {
		return func(*ox.Context) error {
			*to = true
			return mark(long)
		}
	}
	types := func(_ *ox.Context, v string) error {
		u.types = v
		return mark("types")
	}
	namespace := func(*ox.Context, string) error {
		u.unsupported = "namespace"
		return nil
	}
	return ox.Flags().
		Hook("all", "unmount all the file systems", set("all", &u.all), ox.Short("a")).
		Hook("all-targets", "unmount all the places of the file system", set("all-targets", &u.allTargets), ox.Short("A")).
		Bool("no-canonicalize", "use the paths as they are", ox.Short("c"), ox.Bind(&u.asGiven)).
		Bool("detach-loop", "free the loop device too", ox.Short("d"), ox.Bind(&u.detach)).
		Bool("fake", "do everything but the call of the system", ox.Bind(&u.fake)).
		Bool("force", "unmount a file system whose server does not answer", ox.Short("f"), ox.Bind(&u.force)).
		Bool("internal-only", "do not run a program for the type", ox.Short("i"), ox.Bind(&u.internal)).
		Bool("no-mtab", "accepted, and given to the program for the type", ox.Short("n"), ox.Bind(&u.noMtab)).
		Bool("lazy", "take the mount away now, and finish when nothing uses it", ox.Short("l"), ox.Bind(&u.lazy)).
		String("test-opts", "with -a, take only the file systems with the options LIST", ox.Short("O"), ox.Spec("LIST"), ox.Bind(&u.testOpts)).
		Hook("recursive", "unmount the mounts below first", set("recursive", &u.recursive), ox.Short("R")).
		Hook("read-only", "make a busy file system read-only instead", set("read-only", &u.readOnly), ox.Short("r")).
		Var("types", "take only the types LIST of file systems", ox.HookT, ox.Default(types), ox.Short("t"), ox.Spec("LIST")).
		Bool("verbose", "say what umount does", ox.Short("v"), ox.Bind(&u.verbose)).
		Bool("quiet", "do not say that a file system is not mounted", ox.Short("q"), ox.Bind(&u.quiet)).
		Var("namespace", "not supported", ox.HookT, ox.Default(namespace), ox.Short("N"), ox.Spec("NAMESPACE"))
}

// runUmount runs umount.
func runUmount(ctx context.Context, inv *applet.Invocation) applet.Result {
	u := &umounter{caller: newCaller(ctx, inv)}
	ops, res, ok := inv.Parse(applet.Spec{
		Usage:        "take mounts away",
		Operands:     "TARGET|SOURCE...",
		Status:       statusUsage,
		HelpShort:    "h",
		VersionShort: "V",
		LongOptions:  longUmount,
		Flags:        u.flagSet(),
	})
	switch {
	case !ok:
		return res
	case u.unsupported != "":
		inv.Errorf("--%s is not supported by this umount", u.unsupported)
		return applet.Exit(statusUsage)
	case u.all && len(ops) > 0:
		inv.Errorf("unexpected number of arguments")
		return inv.Usage(statusUsage, "")
	case !u.all && len(ops) == 0:
		return badUsage(inv)
	case !u.linux() && !u.bsd():
		inv.Errorf("hail cannot change the mounts of this system")
		return applet.Exit(statusUsage)
	case u.all:
		return u.umountAll()
	}
	status := 0
	for _, op := range ops {
		if ctx.Err() != nil {
			return applet.Canceled(ctx)
		}
		switch {
		case u.allTargets:
			status += u.umountTargets(op)
		case u.recursive:
			status += u.umountTree(op)
		default:
			status += u.umountOne(op)
		}
		u.forget()
	}
	return applet.Exit(min(status, maxStatus))
}

// place is where to unmount.
type place struct {
	// target is the path for the kernel, and name the one for a message.
	target, name string
	// mount is the mount there, or nil when the table does not have it.
	mount *mounts.Entry
	// plain is true when the line of -v has no source: for -R and -A, and
	// for an absolute path without an option that needs the table.
	plain bool
}

// shown returns the path of p for a message.
func (p *place) shown() string {
	if p.plain {
		return p.name
	}
	return p.target
}

// umountOne unmounts one operand.
func (u *umounter) umountOne(name string) int {
	table, _ := u.mounts()
	plain := strings.HasPrefix(name, "/") && !u.force && !u.lazy && !u.readOnly && !u.detach && !u.asGiven
	if u.asGiven {
		p := u.inv.Abs(name)
		return u.umount(place{target: p, name: name, mount: mounts.At(table, p)})
	}
	// The table knows a target without a look at the file system, whose
	// server can be gone.
	if p := u.inv.Abs(name); mounts.At(table, trimSlash(p)) != nil {
		p = trimSlash(p)
		return u.umount(place{target: p, name: name, mount: mounts.At(table, p), plain: plain})
	}
	p, ok := u.canonical(name)
	if ok {
		if e := mounts.At(table, p); e != nil {
			return u.umount(place{target: p, name: name, mount: e, plain: plain})
		}
	}
	if e := u.findSource(table, name); e != nil {
		if top := mounts.At(table, e.Target); top != e {
			// Another mount covers this one. The kernel unmounts by path, so
			// it would take the other away.
			u.inv.Errorf("%s: umount failed: %s.", u.show(name), applet.ErrorText(errInvalid))
			return statusUsage
		}
		return u.umount(place{target: e.Target, name: name, mount: e})
	}
	if !ok {
		p = u.inv.Abs(name)
	}
	if ok && !u.fake && !u.root() && len(table) > 0 {
		if !u.quiet {
			u.inv.Errorf("%s: not mounted.", u.show(p))
		}
		return statusUsage
	}
	return u.umount(place{target: p, name: name})
}

// umountTargets unmounts each target of the source that name names, for -A.
func (u *umounter) umountTargets(name string) int {
	e := u.need(name)
	if e == nil {
		return statusUsage
	}
	table, _ := u.mounts()
	status := 0
	for i := len(table) - 1; i >= 0; i-- {
		m := &table[i]
		if m.Source != e.Source || m.HasDev && e.HasDev && (m.Major != e.Major || m.Minor != e.Minor) {
			continue
		}
		if u.recursive {
			status += u.umountBelow(table, m)
		} else {
			status += u.umount(place{target: m.Target, name: m.Target, mount: m, plain: true})
		}
	}
	return status
}

// umountTree unmounts what name names and the mounts below, for -R.
func (u *umounter) umountTree(name string) int {
	e := u.need(name)
	if e == nil {
		return statusUsage
	}
	table, _ := u.mounts()
	return u.umountBelow(table, e)
}

// need returns the mount that name names, or writes a message.
func (u *umounter) need(name string) *mounts.Entry {
	table, _ := u.mounts()
	if e := u.findMount(table, name); e != nil {
		return e
	}
	if _, err := u.inv.Stat(name); err != nil {
		u.inv.Errorf("%s: not found", u.show(name))
	} else {
		u.inv.Errorf("%s: not mounted", u.show(name))
	}
	return nil
}

// umountBelow unmounts the mounts on e, the newest first, and then e and what
// is under e at the same path.
func (u *umounter) umountBelow(table []mounts.Entry, e *mounts.Entry) int {
	status := 0
	for i := len(table) - 1; i >= 0; i-- {
		m := &table[i]
		if m.Target != e.Target && !strings.HasPrefix(m.Target, strings.TrimSuffix(e.Target, "/")+"/") {
			continue
		}
		if st := u.umount(place{target: m.Target, name: m.Target, mount: m, plain: true}); st != 0 {
			// A mount below that stays keeps the ones above.
			return status + st
		}
	}
	return status
}

// umountAll unmounts each mount that -t and -O take, the newest first.
func (u *umounter) umountAll() applet.Result {
	table, err := u.mounts()
	if err != nil {
		u.inv.Errorf("cannot read the table of mounts: %s", applet.ErrorText(applet.Unwrap(err)))
		return applet.Exit(statusUsage)
	}
	types := u.types
	if types == "" {
		types = defaultUmountTypes
	}
	quiet := *u
	caller := *u.caller
	caller.verbose = false
	quiet.caller = &caller
	bad := 0
	for i := len(table) - 1; i >= 0; i-- {
		if u.ctx.Err() != nil {
			return applet.Canceled(u.ctx)
		}
		m := &table[i]
		have, _ := splitOptions(joinOptions(m.Options(), u.userOptions(m)))
		if !matchType(m.Type, types) || !matchOptions(have, u.testOpts) || u.bsd() && m.Target == "/" {
			u.result(m.Target, "ignored")
			continue
		}
		if quiet.umount(place{target: m.Target, name: m.Target, mount: m, plain: true}) != 0 {
			bad++
			continue
		}
		u.result(m.Target, "successfully unmounted")
	}
	if bad > 0 {
		return applet.Exit(statusFail)
	}
	return applet.Exit(0)
}

// umount unmounts the place p and returns the status.
func (u *umounter) umount(p place) int {
	var source, options string
	if p.mount != nil {
		source, options = p.mount.Source, u.userOptions(p.mount)
		if st, ran := u.runHelper(p, options); ran {
			return st
		}
	}
	err := u.call(p)
	if errors.Is(err, syscall.EBUSY) && u.readOnly && u.makeReadOnly(p) == nil {
		if u.verbose {
			u.say("%s: %s remounted read-only", u.inv.Name(), u.showOut(p.shown()))
		}
		return 0
	}
	if err != nil {
		return u.explain(p, err)
	}
	if u.detach && !u.fake && strings.HasPrefix(source, "/dev/loop") {
		if err := loops.Detach(u.inv, source); err != nil {
			u.inv.Errorf("%s: failed to free the loop device: %s.", u.show(source), applet.ErrorText(applet.Unwrap(err)))
			return statusUsage
		}
	}
	if u.verbose {
		if source != "" && !p.plain {
			u.say("%s: %s (%s) unmounted", u.inv.Name(), u.showOut(p.shown()), u.showOut(source))
		} else {
			u.say("%s: %s unmounted", u.inv.Name(), u.showOut(p.shown()))
		}
	}
	return 0
}

func (u *umounter) call(p place) error {
	if u.fake {
		return nil
	}
	m := u.inv.Host.Mounter
	if m == nil {
		return errors.ErrUnsupported
	}
	var how applet.UnmountFlags
	if u.force {
		how |= applet.UnmountForce
	}
	if u.lazy {
		how |= applet.UnmountLazy
	}
	return m.Unmount(p.target, how)
}

// makeReadOnly makes the file system at p read-only, for -r.
func (u *umounter) makeReadOnly(p place) error {
	r := applet.MountRequest{Op: applet.MountRemount, Target: p.target, Options: []string{"ro"}, Set: applet.AttrReadOnly}
	if p.mount != nil {
		r.Type, r.Source = p.mount.Type, p.mount.Source
	}
	return u.inv.Host.Mounter.Mount(r)
}

// runHelper runs the program that unmounts the type of p, or the one that the
// options name with uhelper= or helper=.
func (u *umounter) runHelper(p place, options string) (status int, ran bool) {
	list, _ := splitOptions(options)
	fstype := p.mount.Type
	name := ""
	for _, o := range [...]string{"uhelper", "helper"} {
		if v, ok := optionValue(list, o); ok && name == "" {
			name = u.helper("umount", v)
		}
	}
	if name == "" {
		if name = u.helper("umount", fstype); name == "" {
			return 0, false
		}
	}
	argv := []string{name, p.target}
	for _, f := range [...]struct {
		on   bool
		name string
	}{{u.noMtab, "-n"}, {u.lazy, "-l"}, {u.force, "-f"}, {u.verbose, "-v"}, {u.readOnly, "-r"}} {
		if f.on {
			argv = append(argv, f.name)
		}
	}
	if strings.Contains(fstype, ".") && path.Base(name) != "umount."+fstype {
		argv = append(argv, "-t", fstype)
	}
	return u.runProgram(argv), true
}

// explain writes why p is still mounted, and returns the status.
func (u *umounter) explain(p place, err error) int {
	name := p.shown()
	if errors.Is(err, syscall.EINVAL) || errors.Is(err, fs.ErrNotExist) {
		// Nothing is mounted there, so the path is not what the user meant.
		name = p.name
	}
	say := func(text string) { u.inv.Errorf("%s: %s", u.show(name), text) }
	switch {
	case errors.Is(err, syscall.EINVAL):
		if !u.quiet {
			say("not mounted.")
		}
	case errors.Is(err, fs.ErrNotExist):
		say("no mount point specified.")
	case errors.Is(err, syscall.EPERM), errors.Is(err, syscall.EACCES):
		if u.root() {
			say("permission denied.")
		} else {
			say("must be superuser to unmount.")
		}
	case errors.Is(err, syscall.EBUSY):
		say("target is busy.")
	case errors.Is(err, syscall.EIO):
		say("can't write superblock.")
	case errors.Is(err, syscall.ENXIO):
		say("invalid block device.")
	case errors.Is(err, errNotBlock):
		say("block devices are not permitted on filesystem.")
	case errors.Is(err, errors.ErrUnsupported):
		if u.lazy && u.bsd() {
			say(u.system + " cannot unmount later, so -l does not work.")
		} else {
			say("this system cannot do this.")
		}
		return statusUsage
	default:
		say("umount(2) system call failed: " + applet.ErrorText(applet.Unwrap(err)) + ".")
	}
	return statusFail
}
