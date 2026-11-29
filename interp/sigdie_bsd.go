//go:build darwin || freebsd || netbsd

package interp

import (
	"os"
	"syscall"
	"time"
)

// die ends hail with the signal n. It gives n its default action with a raw
// system call (sigDefault), because the runtime of Go keeps its own handler
// on most signals, and then sends n to hail.
func (h *sigHub) die(n int) {
	sigDefault(n)
	_ = syscall.Kill(os.Getpid(), syscall.Signal(n))
	time.Sleep(100 * time.Millisecond)
	os.Exit(128 + n)
}
