//go:build !unix || wasip2

package applet

import (
	"fmt"
	"syscall"
)

// systemLocks is the part Locks where the system has no locks that hail
// can take. A file without a descriptor, such as a file in memory, has
// no locks of the system, and every lock on it succeeds.
type systemLocks struct{}

// TryLock succeeds for a file without a descriptor, and fails otherwise.
func (systemLocks) TryLock(f any, _ Lock) (bool, error) {
	if _, ok := f.(interface{ Fd() uintptr }); !ok {
		return true, nil
	}
	return false, fmt.Errorf("flock: %w", unsupported)
}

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
