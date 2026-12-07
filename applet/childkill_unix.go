//go:build unix && !wasip2

package applet

import "syscall"

// killChild sends the signal sig to the child pid, or to the process group
// -pid.
func killChild(pid int, sig syscall.Signal) error {
	return syscall.Kill(pid, sig)
}
