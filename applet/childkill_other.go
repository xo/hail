//go:build (!unix && !windows) || wasip2

package applet

import (
	"errors"
	"syscall"
)

// killChild fails, because this build starts no child.
func killChild(int, syscall.Signal) error {
	return errors.ErrUnsupported
}
