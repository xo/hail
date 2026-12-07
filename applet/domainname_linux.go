//go:build linux && !wasip2

package applet

import "golang.org/x/sys/unix"

// domainname returns the NIS domain name of the field of uname(2) that
// Linux gives.
func domainname(u *unix.Utsname) string {
	return unix.ByteSliceToString(u.Domainname[:])
}
