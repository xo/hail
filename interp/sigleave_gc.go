//go:build unix && !tinygo && !wasip2

package interp

import (
	"os"
	"os/signal"
	"syscall"

	"github.com/xo/hail/internal/sigdie"
)

// leaveSignal gives the signal sig back the action that the runtime gives
// it as hail starts, after the hub caught or ignored it. wasIgnored is true
// after signal.Ignore. signal.Reset then leaves sig ignored, unless it is
// SIGHUP or SIGINT, as sigdisable of the runtime restores the old action
// only for a signal that has no handler of Go by default. A child would
// then start with sig ignored too.
func leaveSignal(sig syscall.Signal, wasIgnored bool) {
	if !wasIgnored {
		return
	}
	switch sig {
	case syscall.SIGTSTP, syscall.SIGTTIN, syscall.SIGTTOU, syscall.SIGCONT:
		// The runtime puts no handler on these as it starts.
		sigdie.Default(int(sig))
		return
	}
	// signal.Notify puts the handler of Go back, and signal.Stop keeps it.
	c := make(chan os.Signal, 1)
	signal.Notify(c, sig)
	signal.Stop(c)
}
