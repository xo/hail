//go:build windows && !tinygo

package interp

// This file receives Ctrl-C and the end of the console on Windows, through
// os/signal. Windows sends a process no other signal. The runtime of Go
// gives Ctrl-C and Ctrl-Break as SIGINT, and the close of the console, the
// end of the session and the shutdown as SIGTERM.
//
// The console sends Ctrl-C to every process in its process group: hail and
// each program of the foreground. A process that does not catch it ends,
// and os/signal cannot ignore it: an ignored SIGINT ends a program of Go on
// Windows. So hail always catches both, and the shell decides what each
// one does, as for a signal on Unix.

import (
	"io"
	"os"
	"os/signal"
	"syscall"
)

// sigHub is the receiver of signals of a process of hail. Only the shell at
// the top has one, and only after Shell.HandleSignals.
type sigHub struct {
	fam *family
	ch  chan os.Signal
}

// HandleSignals makes the shell at the top receive Ctrl-C and the end of
// the console, and act on them as bash acts on SIGINT and SIGTERM. Call it
// once, after the options of the command line and before the program.
func (s *Shell) HandleSignals() {
	if s.fam.hub != nil {
		return
	}
	h := &sigHub{fam: s.fam, ch: make(chan os.Signal, 8)}
	s.fam.hub = h
	signal.Notify(h.ch, os.Interrupt, syscall.SIGTERM)
	go h.receive()
}

// receive gives each signal that arrives to the shell at the top.
func (h *sigHub) receive() {
	for sig := range h.ch {
		n := sigTERM
		if sig == os.Interrupt {
			n = sigINT
		}
		if n == sigINT {
			// Ctrl-C stops the loops of an interactive shell at once, and
			// a command that waits for input.
			h.fam.receiveInt(true)
			continue
		}
		h.fam.top.push(n)
	}
}

// syncSignals does nothing: hail catches both signals all the time, and
// the shell acts on each one by its traps.
func (s *Shell) syncSignals() {}

// flushSignals does nothing: on Windows, hail gets Ctrl-C and the end of
// the console, and no signal that a program sends to it.
func (s *Shell) flushSignals() {}

// die ends hail as the signal n would. Windows has no such end, so hail
// exits with STATUS_CONTROL_C_EXIT for SIGINT, as a program that Ctrl-C
// ends, which proc reads back as SIGINT. Any other signal gives the status
// 128+n.
func (h *sigHub) die(n int) {
	signal.Stop(h.ch)
	if n == sigINT {
		// A constant of this size does not fit in an int of 32 bits.
		status := uint32(0xC000013A)
		os.Exit(int(status))
	}
	os.Exit(128 + n)
}

// expectSelf does nothing: on Windows, kill gives a signal for the group of
// hail to the shell, and sends none to the process.
func (h *sigHub) expectSelf(int) {}

// resync does nothing, as no call takes away a handler on Windows.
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
