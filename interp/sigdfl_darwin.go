package interp

import (
	"syscall"
	"unsafe"
)

// sigDefault gives the signal n its default action with the system call
// sigaction, through syscall(2) of the C library. The kernel of macOS
// takes a struct __sigaction, which holds a trampoline beside the handler.
// A struct of zeros is SIG_DFL with no flags and an empty mask, which
// needs no trampoline.
func sigDefault(n int) {
	var dfl [4]uintptr
	_, _, _ = syscall.RawSyscall(syscall.SYS_SIGACTION, uintptr(n), uintptr(unsafe.Pointer(&dfl)), 0)
}
