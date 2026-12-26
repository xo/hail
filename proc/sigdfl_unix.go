//go:build unix && !linux && !tinygo && !darwin && !freebsd && !netbsd && !openbsd

package proc

import (
	"os/signal"
	"syscall"
)

// setDefault gives the signal sig of the process the action that it
// started with, which os/signal can give here. golang.org/x/sys/unix has
// no sigaction for this system.
func setDefault(sig syscall.Signal) {
	signal.Reset(sig)
}
