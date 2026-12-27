package applet

import (
	"syscall"

	"github.com/xo/hail/proc"
)

// killChild sends the signal sig to the child pid, or to its group -pid,
// as proc.Kill gives signals on Windows.
func killChild(pid int, sig syscall.Signal) error {
	return proc.Kill(pid, sig)
}

// goOn does nothing, because Windows has no stops.
func goOn(int, proc.Status) {}
