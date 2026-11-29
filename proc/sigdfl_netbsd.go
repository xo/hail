//go:build !tinygo

package proc

import (
	"syscall"
	"unsafe"
)

// setDefault gives the signal sig of the process its default action, with
// a raw system call: os/signal gives back the action that the process
// started with, which can be to ignore the signal. A struct sigaction of
// zeros is SIG_DFL with no flags and an empty mask. SIG_DFL needs no
// trampoline, so the call passes none.
func setDefault(sig syscall.Signal) {
	var dfl [4]uintptr
	_, _, _ = syscall.RawSyscall6(syscall.SYS___SIGACTION_SIGTRAMP, uintptr(sig), uintptr(unsafe.Pointer(&dfl)), 0, 0, 0, 0)
}
