//go:build unix && !linux && !darwin && !freebsd && !netbsd && !openbsd

package pty

import "errors"

// open fails, because this package does not know the system.
func open() (int, string, error) {
	return 0, "", errors.ErrUnsupported
}
