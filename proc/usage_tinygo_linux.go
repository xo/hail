//go:build tinygo && linux && !wasip2

package proc

import (
	"errors"
	"fmt"
	"syscall"
)

// WaitUsage waits for the child to end, as Wait does, and also gives the
// resources that it used, for the applet time.
func (p *Process) WaitUsage() (Status, Usage, error) {
	for {
		var ws syscall.WaitStatus
		var ru syscall.Rusage
		_, err := syscall.Wait4(p.Pid, &ws, syscall.WUNTRACED|syscall.WCONTINUED, &ru)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if err != nil {
			return Status{}, Usage{}, fmt.Errorf("waiting for process %d: %w", p.Pid, err)
		}
		st := waitStatus(ws)
		if st.Stopped || st.Continued {
			continue
		}
		return st, usageOf(&ru), nil
	}
}
