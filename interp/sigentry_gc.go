//go:build unix && !tinygo

package interp

import (
	"os/signal"
	"syscall"
)

// entryIgnored reports whether hail started with the signal sig ignored.
// The runtime of Go keeps that record only for SIGHUP and SIGINT: it puts
// its own handler on every other signal as it starts.
func entryIgnored(sig syscall.Signal) bool {
	return signal.Ignored(sig)
}
