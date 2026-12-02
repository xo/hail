//go:build linux && !wasip2

package interp

import (
	"syscall"
	"unsafe"
)

// sigDefault gives the signal n its default action with a raw system call,
// because the runtime of Go keeps its own handler on most signals.
func sigDefault(n int) {
	var dfl [8]uintptr
	_, _, _ = syscall.RawSyscall6(syscall.SYS_RT_SIGACTION, uintptr(n), uintptr(unsafe.Pointer(&dfl)), 0, 8, 0, 0)
}
