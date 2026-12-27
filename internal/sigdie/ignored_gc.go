//go:build unix && !tinygo

package sigdie

import (
	"os/signal"
	"runtime"
	"syscall"
)

// Ignored reports whether the process started with the signal sig ignored.
// The runtime of Go keeps that record only for SIGHUP and SIGINT: it puts
// its own handler on every other signal as it starts. After signal.Ignore,
// Ignored is true for that signal too.
//
// signal.Ignored panics for a number past the table of the runtime, which holds
// 31 signals on macOS, 32 on the BSD systems and 64 on Linux.
func Ignored(sig syscall.Signal) bool {
	last := syscall.Signal(31)
	if runtime.GOOS == "linux" {
		last = 64
	}
	return sig > 0 && sig <= last && signal.Ignored(sig)
}
