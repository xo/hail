//go:build unix && !linux && !darwin && !freebsd && !netbsd

package interp

import (
	"os/signal"
	"syscall"
)

// sigDefault gives the signal n the action that hail started with, which
// os/signal can give here. golang.org/x/sys/unix has no sigaction for this
// system.
func sigDefault(n int) {
	signal.Reset(syscall.Signal(n))
}
