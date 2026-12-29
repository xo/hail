//go:build (!unix && (!windows || tinygo)) || wasip2

package interp

// This file stands in for sighub_unix.go and sighub_windows.go where hail
// receives no signal: WebAssembly, and a build of TinyGo for Windows, which
// has no os/signal.

import (
	"io"
	"os"
	"syscall"
)

// sigHub is empty: no signal reaches the shell.
type sigHub struct{}

// HandleSignals does nothing.
func (s *Shell) HandleSignals() {}

// syncSignals does nothing.
func (s *Shell) syncSignals() {}

// flushSignals does nothing.
func (s *Shell) flushSignals() {}

// die ends hail with the status of the signal n.
func (h *sigHub) die(n int) {
	os.Exit(128 + n)
}

// expectSelf does nothing.
func (h *sigHub) expectSelf(int) {}

// resync does nothing.
func (h *sigHub) resync(syscall.Signal) {}

// writeBuiltin writes text to w for a builtin. No signal comes from a
// write here.
func (h *sigHub) writeBuiltin(w io.Writer, text string) error {
	_, err := io.WriteString(w, text)
	return err
}

// softIgnored reports false: no signal that hail ignored as it started
// reaches the traps here.
func (h *sigHub) softIgnored(int) bool { return false }

// procIgnores reports false: hail ignores no signal here.
func (h *sigHub) procIgnores(int) bool { return false }

// receivedSignal reports true: the shell cannot tell here whether a signal
// that ended a program reached hail too.
func (s *Shell) receivedSignal(int) bool { return true }

// HandlesSignal reports false: the line editor catches no signal here.
func (s *Shell) HandlesSignal(os.Signal) bool { return false }
