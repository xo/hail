//go:build unix && !tinygo

package sigdie

import (
	"os/signal"
	"syscall"
)

// Ignored reports whether the process started with the signal sig ignored.
// The runtime of Go keeps that record only for SIGHUP and SIGINT: it puts
// its own handler on every other signal as it starts.
func Ignored(sig syscall.Signal) bool {
	return signal.Ignored(sig)
}
