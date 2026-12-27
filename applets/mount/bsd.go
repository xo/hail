package mount

import (
	"errors"
	"slices"
	"strings"

	"github.com/xo/hail/applet"
)

// This file mounts on macOS and on the BSD systems. Their programs
// /sbin/mount_TYPE hold what mount(2) needs for each type, and mount(8) of
// the systems runs them too. The kernel of FreeBSD takes the options of most
// types by their names, so hail mounts these itself.

// bsd reports whether the system is macOS or a BSD system.
func (c *caller) bsd() bool {
	switch c.system {
	case "Darwin", "DragonFly", "FreeBSD", "NetBSD", "OpenBSD":
		return true
	}
	return false
}

// bsdNames holds the names that the systems have for the types of probeFile.
var bsdNames = map[string]string{
	"ext2": "ext2fs", "ext3": "ext2fs", "ext4": "ext2fs",
	"iso9660": "cd9660", "vfat": "msdos", "hfsplus": "hfs",
}

// nullNames holds the type that shows a folder at a second place. macOS and
// OpenBSD have none.
var nullNames = map[string]string{"DragonFly": "null", "FreeBSD": "nullfs", "NetBSD": "null"}

// bsdType returns the type of the file system on the device of t, or "".
func (c *caller) bsdType(t *task) string {
	if t.fstype != "" && t.fstype != "auto" {
		return t.fstype
	}
	found, err := c.probeFile(t.device, 0, nil)
	if err != nil || len(found) != 1 {
		return ""
	}
	name := found[0]
	if n := bsdNames[name]; n != "" {
		name = n
	}
	if name == "msdos" && (c.system == "FreeBSD" || c.system == "DragonFly") {
		name = "msdosfs"
	}
	return name
}

// mountBSD does t.
func (c *caller) mountBSD(t *task) int {
	r := &t.plan.request
	if len(r.Propagation) > 0 || r.SetAll|r.ClearAll != 0 || r.Beneath || r.Exclusive || t.plan.loop || t.plan.hasRange {
		return c.fail(t.path, "%s has no shared mounts, no loop devices and no mounts below another.", c.system)
	}
	fstype, update := t.fstype, false
	switch r.Op {
	case applet.MountBind:
		if fstype = nullNames[c.system]; fstype == "" || r.Recursive {
			return c.fail(t.path, "%s cannot show a folder at a second place in this way.", c.system)
		}
	case applet.MountMove:
		return c.fail(t.path, "%s cannot move a mount.", c.system)
	case applet.MountAttrs, applet.MountRemount:
		update = true
		if table, err := c.mounts(); err == nil {
			if e := c.findMount(table, t.path); e != nil {
				fstype = e.Type
				if isNone(t.device) {
					t.device = e.Source
				}
			}
		}
	default:
		fstype = c.bsdType(t)
	}
	if fstype == "" {
		return c.fail(t.path, "cannot find the filesystem type of %s; use -t <type>.", c.show(t.device))
	}
	if c.fake {
		return 0
	}
	var options []string
	for _, o := range t.list {
		k := knownOptions[o.name]
		if k.kind == kindAttr || k.kind == kindMode || k.kind == kindSuper || k.kind == 0 && !strings.HasPrefix(o.name, "x-") && !strings.HasPrefix(o.name, "X-") {
			options = append(options, o.String())
		}
	}
	if p := c.helperBSD(fstype); p != "" {
		t.helped = true
		if update {
			options = append(options, "update")
		}
		argv := append([]string{p}, helperArgs(options)...)
		source := t.device
		if source == "" {
			source = fstype
		}
		if c.system != "Darwin" || fstype != "tmpfs" {
			// mount_tmpfs of macOS takes no source.
			argv = append(argv, source)
		}
		if st := c.runProgram(append(argv, t.path)); st != 0 {
			return st
		}
		// mount(8) of the systems runs the programs without -v, so the line
		// of -v is that of this applet.
		t.helped = false
		return 0
	}
	if c.inv.Host.Mounter == nil {
		return c.explain(t, errors.ErrUnsupported)
	}
	r.Type, r.Source = fstype, t.device
	r.Op = applet.MountNew
	if update {
		r.Op, r.Clear = applet.MountRemount, 0
	}
	r.Options = slices.DeleteFunc(options, func(o string) bool {
		k := knownOptions[o]
		return k.kind == kindAttr || k.kind == kindMode
	})
	err := c.inv.Host.Mounter.Mount(*r)
	if err == nil {
		return 0
	}
	var me *applet.MountError
	if !errors.As(err, &me) {
		return c.fail(t.path, "%s has no program for the filesystem type '%s'.", c.system, c.show(fstype))
	}
	return c.explain(t, err)
}

// helperArgs returns the arguments for the options of a program mount_TYPE. An
// option such as -s=32m is the flag -s of the program with the value 32m, as
// mount(8) of these systems has it.
func helperArgs(options []string) []string {
	var list, flags []string
	for _, o := range options {
		if !strings.HasPrefix(o, "-") {
			list = append(list, o)
			continue
		}
		name, value, ok := strings.Cut(o, "=")
		if flags = append(flags, name); ok {
			flags = append(flags, value)
		}
	}
	if len(list) == 0 {
		return flags
	}
	return append([]string{"-o", strings.Join(list, ",")}, flags...)
}

// helperBSD returns the path of the program of the system for the type, or "".
func (c *caller) helperBSD(fstype string) string {
	if strings.ContainsAny(fstype, "/\x00") {
		return ""
	}
	for _, dir := range [...]string{"/sbin", "/usr/sbin"} {
		if p := dir + "/mount_" + fstype; c.inv.Runnable(p) {
			return p
		}
	}
	return ""
}
