//go:build (!linux && !darwin && !dragonfly && !freebsd && !netbsd && !openbsd) || wasip2

package applet

import "fmt"

// systemKernel is the part Kernel where the system has no syslog(2).
type systemKernel struct{}

// Read fails.
func (systemKernel) Read() ([]byte, error) {
	return nil, fmt.Errorf("syslog: %w", unsupported)
}

// Clear fails.
func (systemKernel) Clear() error {
	return fmt.Errorf("syslog: %w", unsupported)
}

// Console fails.
func (systemKernel) Console(int) error {
	return fmt.Errorf("syslog: %w", unsupported)
}
