//go:build unix && !linux && !wasip2

package applet

import "golang.org/x/sys/unix"

// domainname returns "", because uname(2) of this system has no NIS domain
// name.
func domainname(*unix.Utsname) string {
	return ""
}
