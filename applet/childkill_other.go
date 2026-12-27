//go:build (!unix && !windows) || wasip2

package applet

import (
	"errors"
	"syscall"

	"github.com/xo/hail/proc"
)

// killChild fails, because this build starts no child.
func killChild(int, syscall.Signal) error {
	return errors.ErrUnsupported
}

// goOn does nothing, because this build starts no child.
func goOn(int, proc.Status) {}
