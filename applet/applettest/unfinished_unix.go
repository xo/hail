//go:build unix && !wasip2

package applettest

import "syscall"

// canSignal reports whether a test can send the signal sig to a process.
func canSignal(syscall.Signal) bool {
	return true
}

// sendSignal sends the signal sig to the process pid.
func sendSignal(pid int, sig syscall.Signal) error {
	return syscall.Kill(pid, sig)
}
