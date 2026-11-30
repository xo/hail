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
