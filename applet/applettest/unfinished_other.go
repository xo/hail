//go:build !(unix && !wasip2) && !(windows && !tinygo)

package applettest

import (
	"errors"
	"syscall"
)

// canSignal reports false: this system has no signals.
func canSignal(syscall.Signal) bool {
	return false
}

// sendSignal fails.
func sendSignal(int, syscall.Signal) error {
	return errors.ErrUnsupported
}
