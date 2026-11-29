//go:build windows && !tinygo

package interp

// This file sends a signal to a process on Windows, for kill, through
// proc.Kill, which maps each signal to Ctrl-Break or to the end of the
// process and its job object.

import (
	"syscall"

	"github.com/xo/hail/proc"
)

// sendSignal sends the signal sig to the process pid, or to the process
// group -pid when pid is below -1.
func sendSignal(pid, sig int) error {
	return proc.Kill(pid, syscall.Signal(sig))
}
