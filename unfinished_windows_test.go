//go:build !tinygo

package main

import (
	"syscall"

	"github.com/xo/hail/proc"
)

// endProcess sends Ctrl-Break to the process pid for SIGINT, and ends it for
// any other signal.
func endProcess(pid int, sig syscall.Signal) error {
	return proc.Kill(pid, sig)
}
