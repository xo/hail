//go:build !unix || aix || wasip2

package vfs

import (
	"os"
)

// This file holds Access of the os backend on platforms other than Unix, and
// on AIX, where golang.org/x/sys/unix has no AT_EACCESS. It is part of the os
// backend. See os.go.

// Access checks that the user of hail has each permission in mode on the
// named file. The platform has no system call for it, so Access checks the
// permission bits of the owner in the mode of the file.
func (f *osFS) Access(name string, mode AccessMode) error {
	p, err := f.path("access", name)
	if err != nil {
		return err
	}
	info, err := os.Stat(p)
	if err != nil {
		return fixErr(err, name)
	}
	return checkMode(info.Mode(), name, mode)
}
