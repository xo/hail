//go:build linux && !wasip2

package interp

// This file finds a terminal on Linux, for test -t.

import (
	"os"

	"golang.org/x/sys/unix"
)

// isTerminal reports whether f is a terminal. It reaches the descriptor
// through SyscallConn, because Fd puts f in blocking mode under Go.
func isTerminal(f *os.File) bool {
	rc, err := f.SyscallConn()
	if err != nil {
		// TinyGo gives no SyscallConn, and Fd changes no mode there.
		_, err := unix.IoctlGetTermios(int(f.Fd()), unix.TCGETS)
		return err == nil
	}
	ok := false
	_ = rc.Control(func(fd uintptr) {
		_, err := unix.IoctlGetTermios(int(fd), unix.TCGETS)
		ok = err == nil
	})
	return ok
}
