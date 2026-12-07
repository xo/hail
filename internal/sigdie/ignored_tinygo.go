//go:build tinygo && linux && !wasip2

package sigdie

import (
	"syscall"
	"unsafe"
)

// Ignored reports whether the process started with the signal sig ignored.
// The runtime of TinyGo sets no action until os/signal asks, so the action
// of the kernel is still the one that the process started with.
func Ignored(sig syscall.Signal) bool {
	// The first word of an action is its handler, and 1 is SIG_IGN.
	var act [8]uintptr
	_, _, e := syscall.RawSyscall6(syscall.SYS_RT_SIGACTION, uintptr(sig), 0, uintptr(unsafe.Pointer(&act)), 8, 0, 0)
	return e == 0 && act[0] == 1
}
