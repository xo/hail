//go:build darwin || freebsd || netbsd || openbsd || dragonfly

package tty

// This file finds a terminal on macOS and the BSDs, for test -t and the applets.

import (
	"os"

	"golang.org/x/sys/unix"
)

// IsTerminal reports whether f is a terminal. It reaches the descriptor
// through SyscallConn, because Fd puts f in blocking mode under Go.
func IsTerminal(f *os.File) bool {
	rc, err := f.SyscallConn()
	if err != nil {
		// TinyGo gives no SyscallConn, and Fd changes no mode there.
		_, err := unix.IoctlGetTermios(int(f.Fd()), unix.TIOCGETA)
		return err == nil
	}
	ok := false
	_ = rc.Control(func(fd uintptr) {
		_, err := unix.IoctlGetTermios(int(fd), unix.TIOCGETA)
		ok = err == nil
	})
	return ok
}
