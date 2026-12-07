//go:build windows && !tinygo

package tty

// This file finds a console on Windows, for test -t, the REPL and the applets.

import (
	"os"

	"golang.org/x/sys/windows"
)

// IsTerminal reports whether f is a console: a handle whose console mode
// Windows can read.
func IsTerminal(f *os.File) bool {
	var mode uint32
	return windows.GetConsoleMode(windows.Handle(f.Fd()), &mode) == nil
}
