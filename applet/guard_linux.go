//go:build linux && !wasip2

package applet

import "golang.org/x/sys/unix"

// guardMemory makes the process one that no other process of the user can
// trace and that leaves no core file.
func guardMemory() {
	_ = unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0)
	_ = unix.Setrlimit(unix.RLIMIT_CORE, &unix.Rlimit{})
}
