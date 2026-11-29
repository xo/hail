//go:build unix && !aix && !wasip2

package vfs

import (
	"io/fs"

	"golang.org/x/sys/unix"
)

// This file holds Access of the os backend on Unix, where the kernel checks
// the permission. It is part of the os backend. See os.go.

// Access checks that the user of hail has each permission in mode on the
// named file. The kernel checks it with the effective user and groups, as the
// test builtin of bash does, so that the rules of the superuser and of access
// control lists apply.
func (f *osFS) Access(name string, mode AccessMode) error {
	p, err := f.path("access", name)
	if err != nil {
		return err
	}
	if err := unix.Faccessat(unix.AT_FDCWD, p, uint32(mode), unix.AT_EACCESS); err != nil {
		return &fs.PathError{Op: "access", Path: name, Err: err}
	}
	return nil
}
