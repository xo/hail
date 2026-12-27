//go:build unix && !wasip2

package applet

import (
	"syscall"

	"github.com/xo/hail/proc"
)

// killChild sends the signal sig to the child pid, or to the process group
// -pid.
func killChild(pid int, sig syscall.Signal) error {
	return syscall.Kill(pid, sig)
}

// goOn makes the child pid go on, when st says that SIGTSTP stopped it.
func goOn(pid int, st proc.Status) {
	if st.Signal == syscall.SIGTSTP {
		_ = syscall.Kill(pid, syscall.SIGCONT)
	}
}
