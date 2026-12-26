package mount

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/mounts"
	"github.com/xo/hail/vfs"
)

// errInvalid is the error of a request that the kernel would refuse.
const errInvalid = syscall.EINVAL

// task is one mount on its way.
type task struct {
	o *options
	spec
	// list holds the options, and plan what they ask for.
	list []option
	plan *plan
	// path is the target without symbolic links, or the target as given
	// when it has a link or does not exist.
	path string
	// device is the source for the kernel: a device, a path or a name.
	device string
	// types holds the types to try, in order. guessed is true when the
	// user named none.
	types   []string
	guessed bool
	// helped is true when a program made the mount.
	helped bool
}

// fail writes the message of a mount that failed before any call.
func (c *caller) fail(name, format string, args ...any) int {
	c.inv.Errorf("%s: %s", c.show(name), fmt.Sprintf(format, args...))
	return statusUsage
}

// mount does what s asks. It returns the status, and the text of a line for
// -v when the mount succeeded.
func (c *caller) mount(o *options, s spec) (status int, line string) {
	if !c.linux() && !c.bsd() {
		c.inv.Errorf("hail cannot change the mounts of this system")
		return statusUsage, ""
	}
	t := &task{o: o, spec: s, path: s.target}
	list, err := splitOptions(s.options)
	if err == nil {
		t.list = normalizeOptions(list)
		t.plan, err = makePlan(t.list)
	}
	if err != nil {
		return c.fail(s.target, "%s", optionText(err)), ""
	}
	r := &t.plan.request
	if r.Op == applet.MountNone && !(isNone(s.source) && isNone(s.fstype)) {
		r.Op = applet.MountNew
	}
	r.Beneath, r.Exclusive = o.beneath, o.exclusive
	if t.device, err = c.resolveTag(s.source); err != nil {
		if hasOption(t.list, "nofail") {
			c.skipped = true
			return 0, ""
		}
		return c.fail(s.target, "can't find %s.", c.show(s.source)), ""
	}
	if st := c.placeTarget(t); st != 0 {
		return st, ""
	}
	if o.onlyOnce && r.Op == applet.MountNew && c.isMounted(fstabEntry{source: s.source, target: t.path, fstype: s.fstype, options: s.options}) {
		c.fail(t.path, "filesystem already mounted.")
		return statusFail, ""
	}
	c.placeSource(t)
	if c.bsd() {
		status = c.mountBSD(t)
	} else {
		status = c.mountLinux(t)
	}
	c.forget()
	if status != 0 || c.skipped {
		return status, ""
	}
	if st := c.finishTarget(t); st != 0 {
		return st, ""
	}
	name, source := c.showOut(t.path), c.showOut(t.device)
	if source == "" {
		source = "none"
	}
	switch r.Op {
	case applet.MountBind:
		line = source + " bound on " + name + "."
	case applet.MountMove:
		line = source + " moved to " + name + "."
	case applet.MountNone:
		line = name + " propagation flags changed."
	default:
		line = source + " mounted on " + name + "."
	}
	if t.helped {
		// The program has its own -v.
		line = ""
	}
	return 0, line
}

func isNone(s string) bool {
	return s == "" || s == "none"
}

// placeTarget finds the target of t, and makes it when the options ask.
func (c *caller) placeTarget(t *task) int {
	r := &t.plan.request
	if t.target == "" {
		return 0
	}
	if t.plan.mkdir && (r.Op == applet.MountNew || r.Op == applet.MountBind || r.Op == applet.MountMove) && !c.fake {
		if _, err := c.inv.Lstat(t.target); errors.Is(err, fs.ErrNotExist) {
			if err := c.makeFolders(t.target, t.plan.mkdirMode); err != nil {
				return c.fail(t.target, "cannot make the mount point: %s", applet.ErrorText(applet.Unwrap(err)))
			}
		}
	}
	if t.plan.targetAsGiven || c.asGiven {
		r.Target, r.TargetLinks = c.inv.Abs(t.target), applet.LinksFollowed
		if !c.asGiven {
			// This is how a mount can cover a link.
			r.TargetLinks = applet.LinksAbove
		}
		return 0
	}
	if p, ok := c.canonical(t.target); ok {
		t.path, r.Target, r.TargetLinks = p, p, applet.LinksRefused
		return 0
	}
	r.Target, r.TargetLinks = c.inv.Abs(t.target), applet.LinksAbove
	return 0
}

// maxDepth bounds the folders that makeFolders makes.
const maxDepth = 256

// makeFolders makes the folder p and those above it that are missing.
func (c *caller) makeFolders(p string, mode fs.FileMode) error {
	var missing []string
	for p = c.inv.Abs(p); len(missing) < maxDepth; p = path.Dir(p) {
		if _, err := c.inv.Stat(p); !errors.Is(err, fs.ErrNotExist) {
			break
		}
		missing = append(missing, p)
	}
	for _, p := range slices.Backward(missing) {
		fsys, name, err := c.inv.Resolve(p)
		if err == nil {
			err = vfs.Mkdir(fsys, name, mode&^c.inv.Umask)
		}
		if err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
	}
	return nil
}

// finishTarget gives the target its owner and its mode.
func (c *caller) finishTarget(t *task) int {
	p := t.plan
	if p.owner == "" && p.group == "" && p.mode == "" || c.fake {
		return 0
	}
	fsys, name, err := c.inv.Resolve(t.path)
	if err == nil && (p.owner != "" || p.group != "") {
		var uid, gid int
		if uid, err = c.lookupID(p.owner, false); err == nil {
			if gid, err = c.lookupID(p.group, true); err == nil {
				err = vfs.Chown(fsys, name, uid, gid)
			}
		}
	}
	if err == nil && p.mode != "" {
		m, _ := strconv.ParseUint(p.mode, 8, 12)
		mode := fs.FileMode(m & 0o777)
		for bit, f := range map[uint64]fs.FileMode{0o4000: fs.ModeSetuid, 0o2000: fs.ModeSetgid, 0o1000: fs.ModeSticky} {
			if m&bit != 0 {
				mode |= f
			}
		}
		err = vfs.Chmod(fsys, name, mode)
	}
	if err != nil {
		c.fail(t.path, "the file system is mounted, but its owner or mode did not change: %s", applet.ErrorText(applet.Unwrap(err)))
		return statusFail
	}
	return 0
}

// lookupID returns the ID of the user or the group name, and -1 for "".
func (c *caller) lookupID(name string, group bool) (int, error) {
	if name == "" {
		return -1, nil
	}
	if u := c.inv.Host.Users; u != nil {
		if group {
			if g, err := u.LookupGroup(name, 0, false); err == nil {
				return g.GID, nil
			}
		} else if e, err := u.LookupUser(name, 0, false); err == nil {
			return e.UID, nil
		}
	}
	n, err := strconv.ParseUint(name, 10, 31)
	if err != nil {
		return 0, applet.ErrNotFound
	}
	return int(n), nil
}

// placeSource finds the source of t.
func (c *caller) placeSource(t *task) {
	r := &t.plan.request
	bound := r.Op == applet.MountBind || r.Op == applet.MountMove
	switch {
	case r.Op == applet.MountRemount, r.Op == applet.MountAttrs, r.Op == applet.MountNone, t.device == "":
	case bound && (t.plan.sourceAsGiven || c.asGiven):
		t.device, r.SourceLinks = c.inv.Abs(t.device), applet.LinksAbove
		if c.asGiven {
			r.SourceLinks = applet.LinksFollowed
		}
	case bound:
		p, ok := c.canonical(t.device)
		if !ok {
			// A file such as /proc/self/ns/net is a link that only the
			// kernel can follow.
			p, r.SourceLinks = c.inv.Abs(t.device), applet.LinksFollowed
			if _, err := c.inv.Stat(p); err != nil {
				p = t.device
			}
		}
		t.device = p
	case c.asGiven, t.plan.sourceAsGiven, remoteType(t.device) != "", c.linux() && c.needsNoDevice(t.fstype):
	default:
		t.device = c.devicePath(t.device)
	}
	r.Source = t.device
	if bound && !strings.HasPrefix(r.Source, "/") {
		r.Source = c.inv.Abs(r.Source)
	}
}

// mountLinux makes the calls of Linux for t, or runs the helper of its type.
func (c *caller) mountLinux(t *task) int {
	r := &t.plan.request
	if r.Op == applet.MountNew {
		if done, st := c.loopFor(t); done {
			return st
		}
	}
	if r.Op == applet.MountRemount && c.helper("mount", t.fstype) != "" {
		st, _ := c.runHelper(t, t.fstype)
		return c.propagateAfter(t, st)
	}
	if r.Op != applet.MountNew {
		return c.call(t)
	}
	if err := c.findTypes(t); err != nil {
		return c.explain(t, err)
	}
	var first error
	for _, fstype := range t.types {
		if err := c.ctx.Err(); err != nil {
			return c.explain(t, err)
		}
		if st, ran := c.runHelper(t, fstype); ran {
			return c.propagateAfter(t, st)
		}
		r.Type = fstype
		err := c.try(t)
		if err == nil {
			return 0
		}
		var me *applet.MountError
		if errors.As(err, &me) && me.Step == applet.StepPropagation {
			return c.explain(t, err)
		}
		if first == nil || errors.Is(first, syscall.ENODEV) && t.guessed {
			first = err
		}
		if !t.guessed && len(t.types) == 1 || errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EBUSY) || errors.Is(err, fs.ErrNotExist) {
			break
		}
	}
	if first == nil {
		first = errNoType
	}
	if len(t.types) > 1 {
		if t.guessed {
			r.Type = ""
		} else {
			r.Type = t.types[0]
		}
	}
	return c.explain(t, first)
}

// propagateAfter changes the propagation of a mount that a helper made with
// the status st.
func (c *caller) propagateAfter(t *task, st int) int {
	r := &t.plan.request
	if st != 0 || len(r.Propagation) == 0 || c.fake || c.inv.Host.Mounter == nil {
		return st
	}
	after := applet.MountRequest{Op: applet.MountNone, Target: r.Target, TargetLinks: r.TargetLinks, Propagation: r.Propagation}
	if err := c.inv.Host.Mounter.Mount(after); err != nil {
		return c.explain(t, err)
	}
	return 0
}

// call sends the request of t.
func (c *caller) call(t *task) int {
	if err := c.try(t); err != nil {
		return c.explain(t, err)
	}
	return 0
}

func (c *caller) try(t *task) error {
	if c.fake {
		return nil
	}
	m := c.inv.Host.Mounter
	if m == nil {
		return errors.ErrUnsupported
	}
	r := &t.plan.request
	err := m.Mount(*r)
	if err == nil || r.Op != applet.MountNew || t.plan.readOnly || t.plan.readWrite || !c.isBlock(t.device) {
		return err
	}
	if !errors.Is(err, syscall.EROFS) && !errors.Is(err, syscall.EACCES) {
		return err
	}
	// The device cannot be written, and no option says how to mount it.
	again := *r
	again.Options = append([]string{"ro"}, r.Options...)
	again.Set |= applet.AttrReadOnly
	if m.Mount(again) != nil {
		return err
	}
	c.inv.Errorf("%s: WARNING: source write-protected, mounted read-only.", c.show(t.path))
	return nil
}

func (c *caller) isBlock(p string) bool {
	info, err := c.inv.Stat(p)
	if err != nil {
		return false
	}
	_, ok := statRdev(info)
	return ok
}

var (
	errNoType    = errors.New("no type of file system fits")
	errManyTypes = errors.New("more than one file system")
)

// findTypes finds the types to try for t.
func (c *caller) findTypes(t *task) error {
	pattern := t.fstype
	if pattern == "none" {
		pattern = ""
	}
	if pattern != "" && pattern != "auto" && !strings.HasPrefix(pattern, "no") {
		t.types = strings.Split(pattern, ",")
		if !slices.Contains(t.types, "auto") {
			return nil
		}
		pattern = "auto"
	}
	if pattern == "auto" {
		pattern = ""
	}
	t.guessed = true
	allowed := func(name string) bool {
		return matchType(name, pattern) && matchType(name, t.plan.autoTypes)
	}
	if name := remoteType(t.device); name != "" {
		t.types = []string{name}
		return nil
	}
	if t.device != "" {
		info, err := c.inv.Stat(t.device)
		if err != nil {
			return &applet.MountError{Step: applet.StepSource, Err: err}
		}
		if !info.IsDir() {
			found, err := probeFile(c.inv, t.device, 0)
			found = slices.DeleteFunc(found, func(name string) bool { return !allowed(name) })
			switch {
			case len(found) > 1:
				return errManyTypes
			case len(found) == 1 && found[0] == "ntfs":
				t.types = []string{"ntfs", "ntfs3"}
				return nil
			case len(found) == 1:
				t.types, t.guessed = found, false
				return nil
			case errors.Is(err, errNoMedium):
				return err
			}
		}
	}
	t.types = slices.DeleteFunc(c.kernelTypes(), func(name string) bool { return !allowed(name) })
	return nil
}

// loopFor connects the source of t to a loop device when it is a file. It
// returns true and the status when it failed.
func (c *caller) loopFor(t *task) (failed bool, status int) {
	p := t.plan
	if p.noLoop || c.fake {
		return false, 0
	}
	info, err := c.inv.Stat(t.device)
	regular := err == nil && info.Mode().IsRegular()
	if !p.loop && !p.hasRange {
		if !regular || t.fstype == "none" || strings.HasPrefix(t.fstype, "fuse") || remoteType(t.device) != "" || c.needsNoDevice(t.fstype) || c.helper("mount", t.fstype) != "" {
			return false, 0
		}
		// A file that holds no known file system is not one to mount.
		if found, err := probeFile(c.inv, t.device, p.offset); err != nil || len(found) == 0 {
			return false, 0
		}
	}
	if !p.loop && !regular || c.needsNoDevice(t.fstype) {
		return false, 0
	}
	file := t.device
	loop, err := c.attachLoop(file, p)
	if errors.Is(err, errOverlap) {
		c.fail(t.path, "overlapping loop device exists for %s", c.show(file))
		return true, statusFail
	}
	if err != nil {
		c.fail(t.path, "failed to set up loop device for %s: %s", c.show(file), applet.ErrorText(applet.Unwrap(err)))
		return true, statusFail
	}
	// The mount holds the device from here on.
	st := func() int {
		defer loop.Close()
		if loop.ReadOnly && !p.readOnly {
			if p.readWrite {
				c.fail(t.path, "%s is write-protected but explicit read-write mode requested.", c.show(file))
				return statusFail
			}
			p.readOnly = true
			p.request.Set |= applet.AttrReadOnly
			p.request.Options = append([]string{"ro"}, p.request.Options...)
			c.inv.Errorf("%s: WARNING: source write-protected, mounted read-only.", c.show(t.path))
		}
		sub := *t
		sub.device = loop.Path
		plan := *p
		plan.noLoop, plan.request.Source = true, loop.Path
		sub.plan = &plan
		sub.list = slices.DeleteFunc(slices.Clone(t.list), func(o option) bool {
			return o.name == "loop" || o.name == "offset" || o.name == "sizelimit"
		})
		status := c.mountLinux(&sub)
		t.helped = sub.helped
		return status
	}()
	return true, st
}

// helperFolders holds the folders of the helpers. A folder that users can
// write must never be here (D56).
var helperFolders = []string{"/sbin", "/usr/sbin", "/sbin/fs.d", "/sbin/fs"}

// helper returns the path of the program verb.TYPE, or "" when the system has
// none, or when -i asks for none.
func (c *caller) helper(verb, fstype string) string {
	if c.internal || isNone(fstype) || strings.ContainsAny(fstype, "/,\x00") {
		return ""
	}
	names := []string{verb + "." + fstype}
	if base, _, ok := strings.Cut(fstype, "."); ok {
		names = append(names, verb+"."+base)
	}
	for _, name := range names {
		for _, dir := range helperFolders {
			p := path.Join(dir, name)
			if info, err := c.inv.Stat(p); err == nil && info.Mode().IsRegular() && c.inv.Runnable(p) {
				return p
			}
		}
	}
	return ""
}

// runHelper runs the helper of the type. ran is false when it has none.
func (c *caller) runHelper(t *task, fstype string) (status int, ran bool) {
	p := c.helper("mount", fstype)
	if p == "" {
		return 0, false
	}
	t.helped = true
	argv := []string{p, t.device, t.path}
	if t.device == "" {
		argv[1] = "none"
	}
	for _, f := range [...]struct {
		on   bool
		name string
	}{{t.o.sloppy, "-s"}, {c.fake, "-f"}, {c.noMtab, "-n"}, {c.verbose, "-v"}} {
		if f.on {
			argv = append(argv, f.name)
		}
	}
	argv = append(argv, "-o", helperOptions(t.list))
	if base := path.Base(p); strings.Contains(fstype, ".") && base != "mount."+fstype {
		argv = append(argv, "-t", fstype)
	}
	return c.runProgram(argv), true
}

// statusExec is the status of a helper that did not start.
const statusExec = 126

// runProgram runs argv and returns its status.
func (c *caller) runProgram(argv []string) int {
	if c.inv.Runner == nil {
		c.inv.Errorf("%s: this build cannot run a program", c.show(argv[0]))
		return statusExec
	}
	res, err := c.inv.Runner.Run(c.ctx, c.inv, argv)
	if err != nil {
		c.inv.Errorf("failed to execute %s: %s", c.show(argv[0]), applet.ErrorText(applet.Unwrap(err)))
		return statusExec
	}
	if res.Signal != 0 {
		return statusFail
	}
	return res.Status
}

// mountAll mounts the file systems of the fstab.
func (c *caller) mountAll(o *options) applet.Result {
	list, err := splitOptions(joinOptions(o.list...))
	if err != nil {
		c.inv.Errorf("%s", optionText(err))
		return applet.Exit(statusUsage)
	}
	if hasOption(list, "remount") {
		return c.remountAll(o)
	}
	entries, err := c.readFstab(o.fstab)
	if err != nil {
		c.inv.Errorf("%s: %s", c.show(c.fstab), err)
		return applet.Exit(statusUsage)
	}
	good, bad := 0, 0
	for _, e := range entries {
		if c.ctx.Err() != nil {
			return applet.Canceled(c.ctx)
		}
		target := e.target
		if o.targetPrefix != "" {
			e.target = path.Join(o.targetPrefix, e.target)
		}
		have, _ := splitOptions(e.options)
		switch {
		case e.swap(), target == "/", hasOption(have, "noauto"), !matchType(e.fstype, o.types), !matchOptions(have, o.testOpts):
			c.result(target, "ignored")
			continue
		case c.isMounted(e):
			c.result(target, "already mounted")
			continue
		}
		c.skipped = false
		st, _ := c.mount(o, spec{source: e.source, target: e.target, fstype: e.fstype, options: joinOptions(e.options, joinOptions(o.list...))})
		if st != 0 {
			bad++
			continue
		}
		if c.skipped {
			continue
		}
		good++
		c.result(target, "successfully mounted")
	}
	return applet.Exit(allStatus(good, bad))
}

// allStatus returns the status of -a.
func allStatus(good, bad int) int {
	switch {
	case bad == 0:
		return 0
	case good == 0:
		return statusFail
	}
	return statusSome
}

// result writes the line of -v for one file system of -a.
func (c *caller) result(target, text string) {
	if c.verbose {
		c.say("%-25s: %s", c.showOut(target), text)
	}
}

// remountAll changes the options of each mount that -t and -O take.
func (c *caller) remountAll(o *options) applet.Result {
	table, err := c.mounts()
	if err != nil {
		c.inv.Errorf("cannot read the table of mounts: %s", applet.ErrorText(applet.Unwrap(err)))
		return applet.Exit(statusUsage)
	}
	good, bad := 0, 0
	for _, e := range table {
		if c.ctx.Err() != nil {
			return applet.Canceled(c.ctx)
		}
		have, _ := splitOptions(joinOptions(e.Options(), c.userOptions(&e)))
		if !matchType(e.Type, o.types) || !matchOptions(have, o.testOpts) {
			c.result(e.Target, "ignored")
			continue
		}
		st, _ := c.mount(o, spec{source: e.Source, target: e.Target, fstype: e.Type, options: joinOptions(e.Options(), joinOptions(o.list...))})
		if st != 0 {
			bad++
			continue
		}
		good++
		c.result(e.Target, "successfully remounted")
	}
	return applet.Exit(allStatus(good, bad))
}

// isMounted reports whether the file system of the fstab entry e is on its
// target already.
func (c *caller) isMounted(e fstabEntry) bool {
	table, err := c.mounts()
	if err != nil {
		return false
	}
	target, ok := c.canonical(e.target)
	if !ok {
		return false
	}
	list, _ := splitOptions(e.options)
	source, err := c.resolveTag(e.source)
	if err != nil {
		return false
	}
	path := c.devicePath(source)
	subvol, hasSubvol := optionValue(list, "subvol")
	bind := hasOption(list, "bind") || hasOption(list, "rbind")
	for i := range table {
		m := &table[i]
		if m.Target != target {
			continue
		}
		if bind {
			if of := mounts.Of(table, path); of != nil && m.Major == of.Major && m.Minor == of.Minor && m.Root == rootIn(of, path) {
				return true
			}
			continue
		}
		if m.Source != source && m.Source != path && c.devicePath(m.Source) != path && c.backingFile(m.Source) != path {
			continue
		}
		if hasSubvol && strings.Trim(m.Root, "/") != strings.Trim(subvol, "/") {
			continue
		}
		return true
	}
	return false
}

// rootIn returns the name that the path p, which is on the mount m, has in the
// file system of m.
func rootIn(m *mounts.Entry, p string) string {
	return path.Join(m.Root, strings.TrimPrefix(p, m.Target))
}

// backingFile returns the file of the loop device at path, or "".
func (c *caller) backingFile(device string) string {
	name, ok := strings.CutPrefix(device, "/dev/loop")
	if !ok || strings.Contains(name, "/") {
		return ""
	}
	file, _ := c.loopAttr("loop"+name, "loop/backing_file")
	return file
}

// findFstab returns the first entry of the fstab for an operand, which can be
// a target or a source, or for the source and the target that flags name.
func (c *caller) findFstab(list []fstabEntry, either, source, target string) *fstabEntry {
	byTarget := func(want string) *fstabEntry {
		for i := range list {
			if e := &list[i]; e.target == trimSlash(want) {
				return e
			}
		}
		full, ok := c.canonical(want)
		if !ok {
			return nil
		}
		for i := range list {
			e := &list[i]
			if !strings.HasPrefix(e.target, "/") {
				continue
			}
			if p, ok := c.canonical(e.target); ok && p == full {
				return e
			}
		}
		return nil
	}
	bySource := func(want string) *fstabEntry {
		for i := range list {
			if e := &list[i]; sameSource(e.source, want) {
				return e
			}
		}
		device, err := c.resolveTag(want)
		if err != nil || !strings.HasPrefix(device, "/") && device == want && strings.Contains(want, ":") {
			return nil
		}
		if device = c.devicePath(device); !strings.HasPrefix(device, "/") {
			return nil
		}
		for i := range list {
			e := &list[i]
			if p, err := c.resolveTag(e.source); err == nil && strings.HasPrefix(p, "/") && c.devicePath(p) == device {
				return e
			}
		}
		return nil
	}
	switch {
	case either != "":
		if e := byTarget(either); e != nil {
			return e
		}
		return bySource(either)
	case source != "" && target != "":
		for i := range list {
			if e := &list[i]; e.target == trimSlash(target) && sameSource(e.source, source) {
				return e
			}
		}
		return nil
	case source != "":
		return bySource(source)
	case target != "":
		return byTarget(target)
	}
	return nil
}

func trimSlash(p string) string {
	if t := strings.TrimRight(p, "/"); t != "" {
		return t
	}
	return p
}

// sameSource reports whether two sources are the same text, without the
// quotes of a tag.
func sameSource(a, b string) bool {
	if a == b {
		return true
	}
	at, av, ok := splitTag(a)
	if !ok {
		return false
	}
	bt, bv, ok := splitTag(b)
	return ok && at == bt && av == bv
}

// findMount returns the mount that the name names: its target, or its source.
func (c *caller) findMount(table []mounts.Entry, name string) *mounts.Entry {
	if e := mounts.At(table, trimSlash(name)); e != nil {
		return e
	}
	if p, ok := c.canonical(name); ok {
		if e := mounts.At(table, p); e != nil {
			return e
		}
	}
	return c.findSource(table, name)
}

// findSource returns the newest mount of the source name.
func (c *caller) findSource(table []mounts.Entry, name string) *mounts.Entry {
	device, err := c.resolveTag(name)
	if err != nil {
		return nil
	}
	p := c.devicePath(device)
	for i := len(table) - 1; i >= 0; i-- {
		if s := table[i].Source; s != "" && (s == name || s == p || strings.HasPrefix(p, "/") && c.backingFile(s) == p) {
			return &table[i]
		}
	}
	return nil
}

// labelOf returns the label of the file system of e, from the links of udev.
func (c *caller) labelOf(e *mounts.Entry) string {
	if !strings.HasPrefix(e.Source, "/dev/") {
		return ""
	}
	if c.labels == nil {
		c.labels = make(map[string]string)
		if fsys, name, err := c.inv.Resolve("/dev/disk/by-label"); err == nil {
			// A system without the folder has no labels to show.
			entries, _ := fs.ReadDir(fsys, name)
			for _, l := range entries {
				if p, ok := c.canonical("/dev/disk/by-label/" + l.Name()); ok {
					c.labels[p] = fromUdev(l.Name())
				}
			}
		}
	}
	if p, ok := c.canonical(e.Source); ok {
		return c.labels[p]
	}
	return ""
}

// fromUdev undoes udevName.
func fromUdev(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if strings.HasPrefix(s[i:], `\x`) && i+4 <= len(s) {
			if v, err := strconv.ParseUint(s[i+2:i+4], 16, 8); err == nil {
				b.WriteByte(byte(v))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
