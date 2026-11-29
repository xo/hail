//go:build unix && !wasip2

package interp

// This file sends a signal to a process on Unix, for kill.

import "syscall"

// sendSignal sends the signal sig to the process pid, or to the process
// group -pid when pid is below -1.
func sendSignal(pid, sig int) error {
	return syscall.Kill(pid, syscall.Signal(sig))
}
