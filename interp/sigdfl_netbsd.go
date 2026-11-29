package interp

import (
	"syscall"
	"unsafe"
)

// sigDefault gives the signal n its default action with the system call
// __sigaction_sigtramp. A struct sigaction of zeros is SIG_DFL with no
// flags and an empty mask, which needs no trampoline.
func sigDefault(n int) {
	var dfl [4]uintptr
	_, _, _ = syscall.RawSyscall6(syscall.SYS___SIGACTION_SIGTRAMP, uintptr(n), uintptr(unsafe.Pointer(&dfl)), 0, 0, 0, 0)
}
