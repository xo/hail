//go:build darwin

package vfs

import "golang.org/x/sys/unix"

// errNoXattr is the error of the kernel for an attribute that is not there.
const errNoXattr = unix.ENOATTR

// openLink is the flag of open(2) that opens a link itself.
const openLink = unix.O_SYMLINK

// withXattrFile calls do on the entry name of d.
func (d *osDir) withXattrFile(name string, follow bool, do func(xattrFile) error) error {
	return d.openXattrFile(name, follow, do)
}
