//go:build !windows

package vfs

import (
	"os"
	"syscall"
)

// This file stands in for tty_windows.go. The other systems have /dev/tty
// themselves, and only a test makes a ttyFS there.

// ttyRoot is the root of a ttyFS.
const ttyRoot = devTTY

// openConsole fails, because these systems have no console of Windows.
func openConsole(bool) (*os.File, error) {
	return nil, syscall.ENXIO
}

// consolePairs returns false.
func consolePairs(*os.File) bool {
	return false
}
