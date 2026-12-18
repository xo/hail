//go:build !linux

package main

import (
	"errors"
	"os"
	"syscall"

	"github.com/xo/hail/applet/applettest"
)

// openPTY fails: the golden files come from Linux (D51), so the recorder
// opens a pseudo-terminal only there.
func openPTY(*applettest.Terminal) (master, slave *os.File, err error) {
	return nil, nil, errors.ErrUnsupported
}

// sessionAttr returns no attributes.
func sessionAttr(int) *syscall.SysProcAttr {
	return nil
}

// hasPTY is false: openPTY always fails.
const hasPTY = false
