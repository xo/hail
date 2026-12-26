package applet

import (
	"os"
	"syscall"
)

// SIGINT and SIGQUIT are the signals 2 and 3, which Ctrl-C and Ctrl-\ send.
const (
	SIGINT  = syscall.Signal(2)
	SIGQUIT = syscall.Signal(3)
)

// SignalCatcher gives an applet in the process of the shell the signals that
// it catches (W256). Without it, a signal that ends a program ends the
// context of the applet, and the applet can write nothing more.
type SignalCatcher interface {
	// Catch returns a channel that gets each signal of sigs that reaches
	// the applet, in place of the end of its context, until the applet
	// calls stop.
	Catch(sigs ...syscall.Signal) (ch <-chan os.Signal, stop func())
}

// CatchSignals returns a channel that gets each signal of sigs, in place of
// the end of the applet, until the applet calls stop. An applet that writes
// a summary after Ctrl-C uses it, such as ping. The channel is nil when no
// signal reaches the applet, as in a test.
func (inv *Invocation) CatchSignals(sigs ...syscall.Signal) (ch <-chan os.Signal, stop func()) {
	if inv.Catcher != nil {
		return inv.Catcher.Catch(sigs...)
	}
	return inv.WatchSignals(sigs...)
}
