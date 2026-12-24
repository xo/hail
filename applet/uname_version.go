//go:build unix && !openbsd && !wasip2

package applet

import "golang.org/x/sys/unix"

// unameVersion returns the version of the kernel.
func unameVersion(u *unix.Utsname) string {
	return unix.ByteSliceToString(u.Version[:])
}
