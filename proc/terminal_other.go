//go:build !unix || (tinygo && !linux) || wasip2

package proc

// This build has no process groups that hail can move the terminal
// between.

// setForeground fails.
func setForeground(int, int) error {
	return ErrNotSupported
}

// foreground fails.
func foreground(int) (int, error) {
	return 0, ErrNotSupported
}

// getpgrp returns 0.
func getpgrp() int {
	return 0
}

// setOwnGroup fails.
func setOwnGroup() error {
	return ErrNotSupported
}
