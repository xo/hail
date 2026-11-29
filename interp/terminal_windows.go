//go:build windows && !tinygo

package interp

// This file finds a console on Windows, for test -t and for the REPL.

import (
	"os"

	"golang.org/x/sys/windows"
)

// isTerminal reports whether f is a console: a handle whose console mode
// Windows can read.
func isTerminal(f *os.File) bool {
	var mode uint32
	return windows.GetConsoleMode(windows.Handle(f.Fd()), &mode) == nil
}
