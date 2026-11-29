//go:build unix && !wasip2

package vfs

import (
	"io/fs"

	"golang.org/x/sys/unix"
)

// This file holds Mkfifo of the os backend on Unix. It is part of the os
// backend. See os.go.

// Mkfifo creates the named pipe name with the mode perm, before the umask
// of the process.
func (f *osFS) Mkfifo(name string, perm fs.FileMode) error {
	p, err := f.path("mkfifo", name)
	if err != nil {
		return err
	}
	if err := unix.Mkfifo(p, uint32(perm.Perm())); err != nil {
		return &fs.PathError{Op: "mkfifo", Path: name, Err: err}
	}
	return nil
}
