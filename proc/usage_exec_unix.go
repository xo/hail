//go:build !tinygo && unix

package proc

import (
	"fmt"
	"syscall"
)

// WaitUsage waits for the child to end, as Wait does, and also gives the
// resources that it used, for the applet time. It calls changed with each stop
// and each continue of the child.
func (p *Process) WaitUsage(changed func(Status)) (Status, Usage, error) {
	for {
		var ws syscall.WaitStatus
		var ru syscall.Rusage
		if _, err := waitChild(p.Pid, &ws, syscall.WUNTRACED|waitContinued, &ru); err != nil {
			return Status{}, Usage{}, fmt.Errorf("waiting for process %d: %w", p.Pid, err)
		}
		st := waitStatus(ws)
		if st.Stopped || st.Continued {
			changed(st)
			continue
		}
		_ = p.sys.cmd.Process.Release()
		return st, usageOf(&ru), nil
	}
}
