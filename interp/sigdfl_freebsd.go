package interp

import (
	"syscall"
	"unsafe"
)

// sigDefault gives the signal n its default action with the system call
// sigaction. A struct sigaction of zeros is SIG_DFL with no flags and an
// empty mask.
func sigDefault(n int) {
	var dfl [4]uintptr
	_, _, _ = syscall.RawSyscall(syscall.SYS_SIGACTION, uintptr(n), uintptr(unsafe.Pointer(&dfl)), 0)
}
