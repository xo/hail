//go:build unix && !tinygo

package main

import "syscall"

// endProcess sends the signal sig to the process pid.
func endProcess(pid int, sig syscall.Signal) error {
	return syscall.Kill(pid, sig)
}
