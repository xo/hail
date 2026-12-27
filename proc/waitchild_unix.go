//go:build !tinygo && unix && !freebsd

package proc

import (
	"errors"
	"syscall"
)

// waitChild is wait4(2), called again after a signal interrupts it.
func waitChild(pid int, ws *syscall.WaitStatus, options int, ru *syscall.Rusage) (int, error) {
	for {
		got, err := syscall.Wait4(pid, ws, options, ru)
		if !errors.Is(err, syscall.EINTR) {
			return got, err
		}
	}
}
