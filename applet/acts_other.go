//go:build (!unix && !windows) || wasip2

package applet

import (
	"fmt"
	"syscall"
)

// systemSignals is the part Signals where the system has no kill(2).
type systemSignals struct{}

// Kill fails.
func (systemSignals) Kill(int, syscall.Signal) error {
	return fmt.Errorf("kill: %w", unsupported)
}

// systemPriority is the part Priority where the system has no
// getpriority(2).
type systemPriority struct{}

// Priority fails.
func (systemPriority) Priority(int, int) (int, error) {
	return 0, fmt.Errorf("getpriority: %w", unsupported)
}

// SetPriority fails.
func (systemPriority) SetPriority(int, int, int) error {
	return fmt.Errorf("setpriority: %w", unsupported)
}
