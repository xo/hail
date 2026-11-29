//go:build unix && !wasip2

package proc

import "syscall"

// waitStatus gives the status of a child from the status of wait4. It reads
// the bits itself, with the layout that every Unix system shares: the low
// seven bits hold the signal that ended the child, or 0x7f for a stop with
// the signal above them, or 0 for an exit with the code above them. Only the
// status of a child that went on after a stop differs (continuedStatus).
// The methods of syscall.WaitStatus on macOS and the BSDs read a stop by
// SIGSTOP as a child that went on, and miss the status of a child that went
// on.
func waitStatus(ws syscall.WaitStatus) Status {
	w := uint32(ws)
	switch {
	case w == continuedStatus:
		return Status{Code: -1, Continued: true}
	case w&0x7f == 0x7f:
		return Status{Code: -1, Signal: syscall.Signal(w >> 8 & 0xff), Stopped: true}
	case w&0x7f != 0:
		return Status{Code: -1, Signal: syscall.Signal(w & 0x7f), CoreDumped: w&0x80 != 0}
	}
	return Status{Code: int(w >> 8 & 0xff)}
}
