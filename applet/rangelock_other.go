//go:build unix && !linux && !wasip2

package applet

import "fmt"

// rangeLock fails: only Linux has the locks of an open file description.
func rangeLock(int, Lock) (bool, error) {
	return false, fmt.Errorf("fcntl F_OFD_SETLK: %w", unsupported)
}
