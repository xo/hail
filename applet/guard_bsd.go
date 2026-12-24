//go:build darwin || freebsd || netbsd || openbsd || dragonfly

package applet

import "golang.org/x/sys/unix"

// guardMemory makes the process one that leaves no core file.
func guardMemory() {
	_ = unix.Setrlimit(unix.RLIMIT_CORE, &unix.Rlimit{})
}
