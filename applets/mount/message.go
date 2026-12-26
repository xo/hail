package mount

import (
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
)

// kernelLogHint is the second line of the message of a failed call.
const kernelLogHint = "       dmesg(1) may have more information after failed mount system call.\n"

// statusSignal is the status of a mount that a signal stopped.
const statusSignal = 8

// explain writes why the mount t failed with err, and returns the status.
func (c *caller) explain(t *task, err error) int {
	r := &t.plan.request
	say := func(format string, args ...any) {
		c.inv.Errorf("%s: %s", c.show(t.path), fmt.Sprintf(format, args...))
	}
	source := c.show(t.device)
	if source == "" {
		source = "none"
	}
	switch {
	case c.ctx.Err() != nil:
		return statusSignal
	case errors.Is(err, errManyTypes):
		say("more filesystems detected on %s; use -t <type> or wipefs(8).", source)
		return statusFail
	case errors.Is(err, errNoType):
		say("cannot find the filesystem type of %s; use -t <type>.", source)
		return statusFail
	}
	var me *applet.MountError
	if !errors.As(err, &me) {
		if errors.Is(err, errors.ErrUnsupported) {
			say("this system cannot do this kind of mount.")
			return statusUsage
		}
		say("mount failed: %s.", applet.ErrorText(applet.Unwrap(err)))
		return statusFail
	}
	if errors.Is(err, fs.ErrNotExist) && me.Step != applet.StepTarget && hasOption(t.list, "nofail") {
		if _, err := c.inv.Stat(t.device); err != nil {
			c.skipped = true
			return 0
		}
	}
	status := statusFail
	defer func() {
		if c.linux() {
			_, _ = c.inv.Stderr.Write([]byte(kernelLogHint))
		}
	}()
	switch {
	case me.Step == applet.StepPropagation && r.Op != applet.MountNone:
		// The mount is there.
		say("WARNING: failed to apply propagation flags.")
		return 0
	case len(me.Messages) > 0:
		text := c.show(strings.Join(me.Messages, ", "))
		if me.Step == applet.StepConfig {
			say("fsconfig() failed: %s.", strings.TrimSuffix(text, "."))
		} else {
			say("%s.", strings.TrimSuffix(text, "."))
		}
		return status
	}
	kind := r.Type
	if kind == "" {
		kind = t.fstype
	}
	switch {
	case errors.Is(err, syscall.EPERM), errors.Is(err, syscall.EACCES):
		if c.root() {
			say("permission denied.")
		} else {
			say("must be superuser to use mount.")
		}
	case errors.Is(err, fs.ErrNotExist):
		info, statErr := c.inv.Stat(t.target)
		_, linkErr := c.inv.Lstat(t.target)
		switch {
		case linkErr != nil:
			say("mount point does not exist.")
		case statErr != nil && info == nil:
			say("mount point is a symbolic link to nowhere.")
		default:
			say("special device %s does not exist.", source)
		}
	case errors.Is(err, syscall.ENOTDIR):
		if !c.isDir(t.target) && me.Step != applet.StepSource {
			say("mount point is not a directory.")
		} else {
			say("special device %s does not exist (a path prefix is not a directory).", source)
		}
	case errors.Is(err, syscall.EBUSY):
		switch r.Op {
		case applet.MountRemount, applet.MountAttrs:
			say("mount point is busy.")
		default:
			say("%s already mounted or mount point busy.", source)
		}
	case errors.Is(err, syscall.ENODEV):
		if t.guessed && kind == "" {
			say("the kernel has no filesystem type for %s.", source)
		} else {
			say("unknown filesystem type '%s'.", c.show(kind))
		}
	case errors.Is(err, syscall.EINVAL), errors.Is(err, syscall.ELOOP):
		c.explainInvalid(t, say, source, kind)
	case errors.Is(err, syscall.EROFS):
		switch {
		case r.Op == applet.MountRemount:
			say("cannot remount %s read-write, is write-protected.", source)
		case t.plan.readWrite:
			say("%s is write-protected but explicit read-write mode requested.", source)
		default:
			say("cannot mount %s read-only.", source)
		}
	case errors.Is(err, syscall.EIO):
		say("can't read superblock on %s.", source)
	case errors.Is(err, syscall.EMFILE), errors.Is(err, syscall.ENOSPC):
		say("mount table full.")
	case errors.Is(err, errNotBlock):
		if info, err := c.inv.Stat(t.device); err == nil && info.Mode().IsRegular() {
			say(`%s is not a block device; try "-o loop".`, source)
		} else {
			say("%s is not a block device.", source)
		}
	case errors.Is(err, syscall.ENXIO):
		say("%s is not a valid block device.", source)
	case errors.Is(err, errNoMedium):
		say("no medium found on %s.", source)
	default:
		say("%s(2) system call failed: %s.", me.Step, applet.ErrorText(applet.Unwrap(me.Err)))
	}
	return status
}

// explainInvalid writes the message of EINVAL, which has many reasons.
func (c *caller) explainInvalid(t *task, say func(string, ...any), source, kind string) {
	r := &t.plan.request
	switch {
	case r.Op == applet.MountRemount, r.Op == applet.MountAttrs:
		say("mount point not mounted or bad option.")
	case r.Op == applet.MountNone:
		say("not mount point or bad option.")
	case r.Op == applet.MountMove && c.parentShared(t.device):
		say("bad option; moving a mount residing under a shared mount is unsupported.")
	case r.Op == applet.MountNew && needsHelper(kind):
		say("bad option; for several filesystems (e.g. nfs, cifs) you might need a /sbin/mount.<type> helper program.")
	default:
		say("wrong fs type, bad option, bad superblock on %s, missing codepage or helper program, or other error.", source)
	}
}

// needsHelper reports whether a program usually mounts the type.
func needsHelper(fstype string) bool {
	for _, p := range [...]string{"nfs", "cifs", "smb3", "fuse", "ceph", "9p"} {
		if fstype == p || strings.HasPrefix(fstype, p+".") || p == "nfs" && fstype == "nfs4" {
			return true
		}
	}
	return false
}

// parentShared reports whether the mount at p is on a shared mount.
func (c *caller) parentShared(p string) bool {
	table, err := c.mounts()
	if err != nil {
		return false
	}
	for i := range table {
		if table[i].Target != p {
			continue
		}
		for j := range table {
			if table[j].ID == table[i].Parent && table[j].Shared {
				return true
			}
		}
	}
	return false
}

// root reports whether the process is root in its user namespace.
func (c *caller) root() bool {
	if u := c.inv.Host.Users; u != nil {
		if ids, err := u.IDs(); err == nil {
			return ids.EUID == 0
		}
	}
	return false
}
