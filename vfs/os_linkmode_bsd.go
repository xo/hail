//go:build darwin || dragonfly || freebsd || netbsd || openbsd

package vfs

import (
	"io/fs"

	"golang.org/x/sys/unix"
)

// LinkModes is true on a system where a symbolic link has a mode of its own.
const LinkModes = true

// ChmodLink sets the mode of the symbolic link name in d, and leaves the file
// that it leads to as it is.
func ChmodLink(d Dir, name string, mode fs.FileMode) error {
	od, ok := d.(*osDir)
	if !ok {
		return &fs.PathError{Op: "chmod", Path: name, Err: unix.ENOTSUP}
	}
	if err := element("chmod", name); err != nil {
		return err
	}
	if err := unix.Fchmodat(od.fd, name, unixMode(mode), unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return &fs.PathError{Op: "chmod", Path: name, Err: err}
	}
	return nil
}
