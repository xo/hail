//go:build windows && !tinygo

package applettest

import (
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/proc"
)

// canSignal reports whether a test can send the signal sig to a process.
// Windows has Ctrl-Break, in place of SIGINT.
func canSignal(sig syscall.Signal) bool {
	return sig == applet.SIGINT
}

// sendSignal sends the signal sig to the process pid, which leads a process
// group: Ctrl-Break for SIGINT. Any other signal ends the process.
func sendSignal(pid int, sig syscall.Signal) error {
	return proc.Kill(pid, sig)
}
