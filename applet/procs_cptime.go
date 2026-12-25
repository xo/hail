//go:build freebsd || netbsd || openbsd

package applet

import "golang.org/x/sys/unix"

// statHz returns the ticks in a second of the clock that counts the times
// of the processors.
func statHz() int {
	ci, err := unix.SysctlClockinfo("kern.clockrate")
	if err != nil {
		return 0
	}
	if ci.Stathz > 0 {
		return int(ci.Stathz)
	}
	return int(ci.Hz)
}
