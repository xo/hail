//go:build !tinygo

package proc

import (
	"syscall"
	"unsafe"
)

// setDefault gives the signal sig of the process its default action, with
// the system call sigaction, through syscall(2) of the C library:
// os/signal gives back the action that the process started with, which can
// be to ignore the signal. The kernel of macOS takes a struct __sigaction,
// which holds a trampoline beside the handler. A struct of zeros is SIG_DFL
// with no flags and an empty mask, which needs no trampoline.
func setDefault(sig syscall.Signal) {
	var dfl [4]uintptr
	_, _, _ = syscall.RawSyscall(syscall.SYS_SIGACTION, uintptr(sig), uintptr(unsafe.Pointer(&dfl)), 0)
}
