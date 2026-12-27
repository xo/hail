package mount

import (
	"errors"
	"math"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/loops"
	"github.com/xo/hail/applets/internal/mounts"
	"github.com/xo/hail/applets/internal/superblock"
	"github.com/xo/hail/applets/realpath"
)

// canonicalize returns the path p without a symbolic link.
func canonicalize(inv *applet.Invocation, p string) (string, error) {
	return realpath.Canonicalize(inv, p, realpath.Options{Missing: realpath.Existing})
}

// resolveTag returns the device of the source s when s is a tag, and s
// itself otherwise.
func (c *caller) resolveTag(s string) (string, error) {
	tag, value, ok := mounts.SplitTag(s)
	if !ok {
		return s, nil
	}
	return mounts.FindTag(c.ctx, c.inv, c.disks, tag, value)
}

// devicePath returns the path of the device or of the file s without a
// symbolic link, and s itself when it names no file.
func (c *caller) devicePath(s string) string {
	if p, err := mounts.Canonical(c.inv, s); err == nil {
		return p
	}
	return s
}

// remoteType returns the type of the file system of a server that the
// source names, or "".
func remoteType(source string) string {
	switch {
	case strings.HasPrefix(source, "//"):
		return "cifs"
	case strings.Contains(source, ":/") && !strings.HasPrefix(source, "/"):
		return "nfs"
	}
	return ""
}

// probeFile returns the types of what the file or the device p holds, from
// offset. A device with the rest of an old file system can have two. skip
// reports whether a type does not count.
func (c *caller) probeFile(p string, offset uint64, skip func(fstype string) bool) ([]string, error) {
	if offset > math.MaxInt64 {
		return nil, syscall.EINVAL
	}
	d, err := c.disks.Open(p)
	if err != nil {
		return nil, err
	}
	defer d.Close()
	o := superblock.Options{Offset: int64(offset)}
	if skip != nil {
		o.Skip = func(fstype, _ string) bool { return skip(fstype) }
	}
	res, err := d.Probe(o)
	many, isMany := errors.AsType[*superblock.AmbiguousError](err)
	switch {
	case isMany:
		var list []string
		for _, content := range many.Contents {
			list = append(list, content.Type)
		}
		return list, nil
	case errors.Is(err, superblock.ErrNone):
		return nil, nil
	case err != nil:
		return nil, err
	case res.Content == nil:
		return nil, nil
	}
	return []string{res.Content.Type}, nil
}

// kernelTypes returns the types that mount tries when the device does not
// tell its own: those of /etc/filesystems, and those that the kernel has now.
// A line "*" at the end of the first file asks for the second.
func (c *caller) kernelTypes() []string {
	var list []string
	if s, err := readFile(c.inv, "/etc/filesystems", maxFstab); err == nil {
		more := false
		for line := range strings.SplitSeq(s, "\n") {
			f := strings.Fields(line)
			if len(f) == 0 || strings.HasPrefix(f[0], "#") {
				continue
			}
			if more = f[0] == "*"; !more && f[0] != "nodev" {
				list = append(list, f[0])
			}
		}
		if !more {
			return list
		}
	}
	return append(list, c.diskTypes()...)
}

// diskTypes returns the types of the kernel that need a device.
func (c *caller) diskTypes() []string {
	s, err := readFile(c.inv, "/proc/filesystems", maxFstab)
	if err != nil {
		return nil
	}
	var list []string
	for line := range strings.SplitSeq(s, "\n") {
		if name, ok := strings.CutPrefix(line, "\t"); ok && name != "" {
			list = append(list, name)
		}
	}
	return list
}

// needsNoDevice reports whether the type is a file system of the kernel
// whose source is only a name, such as tmpfs.
func (c *caller) needsNoDevice(fstype string) bool {
	s, err := readFile(c.inv, "/proc/filesystems", maxFstab)
	if err != nil {
		return false
	}
	for line := range strings.SplitSeq(s, "\n") {
		if name, ok := strings.CutPrefix(line, "nodev\t"); ok && name == fstype {
			return true
		}
	}
	return false
}

// attachLoop connects the file p to a loop device for the plan, or finds the
// device that shows the same part of the file already.
func (c *caller) attachLoop(p string, pl *plan) (applet.Loop, error) {
	used, err := loops.Find(c.inv, p, pl.offset, pl.sizeLimit)
	if err != nil || used.Path != "" {
		return used, err
	}
	if c.inv.Host.Loops == nil {
		return applet.Loop{}, errors.ErrUnsupported
	}
	return c.inv.Host.Loops.Attach(applet.LoopRequest{File: p, Device: pl.loopDevice, Offset: pl.offset, SizeLimit: pl.sizeLimit, ReadOnly: pl.readOnly})
}
