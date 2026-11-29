//go:build linux && !wasip2

package proc

import (
	"syscall"
	"unsafe"
)

// setDefault gives the signal sig of the process its default action, with
// a raw system call: os/signal gives back the action that the process
// started with, which can be to ignore the signal.
func setDefault(sig syscall.Signal) {
	var dfl [8]uintptr
	_, _, _ = syscall.RawSyscall6(syscall.SYS_RT_SIGACTION, uintptr(sig), uintptr(unsafe.Pointer(&dfl)), 0, 8, 0, 0)
}
