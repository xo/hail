//go:build unix && !wasip2

package sigdie

import (
	"os"
	"syscall"
	"time"
)

// Die ends the process with the signal n. It gives n its default action
// first, because the runtime of Go keeps its own handler on most signals.
// If the signal does not end the process, Die exits with the status 128
// plus n, as a shell reports a death by n.
func Die(n int) {
	Default(n)
	_ = syscall.Kill(os.Getpid(), syscall.Signal(n))
	time.Sleep(100 * time.Millisecond)
	os.Exit(128 + n)
}
