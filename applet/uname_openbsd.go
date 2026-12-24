package applet

import "golang.org/x/sys/unix"

// unameVersion returns the version of the kernel, such as GENERIC.MP#27.
// unix.Uname fills in the text of kern.version, and uname(3) of OpenBSD gives
// kern.osversion.
func unameVersion(u *unix.Utsname) string {
	if v, err := unix.Sysctl("kern.osversion"); err == nil {
		return v
	}
	return unix.ByteSliceToString(u.Version[:])
}
