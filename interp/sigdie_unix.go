//go:build unix && !linux && !darwin && !freebsd && !netbsd && !openbsd

package interp

import (
	"os"
	"os/signal"
	"syscall"
	"time"
)

// die ends hail with the signal n. The runtime of Go ends the process for
// SIGHUP, SIGINT and SIGTERM once no channel catches them. For another
// signal it keeps a handler that ignores it, and hail then exits with the
// status of the signal.
func (h *sigHub) die(n int) {
	signal.Reset(syscall.Signal(n))
	_ = syscall.Kill(os.Getpid(), syscall.Signal(n))
	time.Sleep(100 * time.Millisecond)
	os.Exit(128 + n)
}
