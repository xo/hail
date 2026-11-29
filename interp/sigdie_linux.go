//go:build linux && !wasip2

package interp

import (
	"os"
	"syscall"
	"time"
	"unsafe"
)

// die ends hail with the signal n. It gives n its default action with a raw
// system call, because the runtime of Go keeps its own handler on most
// signals, and then sends n to hail.
func (h *sigHub) die(n int) {
	var dfl [8]uintptr
	_, _, _ = syscall.RawSyscall6(syscall.SYS_RT_SIGACTION, uintptr(n), uintptr(unsafe.Pointer(&dfl)), 0, 8, 0, 0)
	_ = syscall.Kill(os.Getpid(), syscall.Signal(n))
	time.Sleep(100 * time.Millisecond)
	os.Exit(128 + n)
}
