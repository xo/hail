//go:build linux && !wasip2

package sigdie

import (
	"syscall"
	"unsafe"
)

// Default gives the signal n its default action with a raw system call,
// because the runtime of Go keeps its own handler on most signals.
func Default(n int) {
	var dfl [8]uintptr
	_, _, _ = syscall.RawSyscall6(syscall.SYS_RT_SIGACTION, uintptr(n), uintptr(unsafe.Pointer(&dfl)), 0, 8, 0, 0)
}
