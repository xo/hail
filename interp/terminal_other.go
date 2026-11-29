//go:build (!linux && !darwin && !freebsd && !netbsd && !openbsd && !dragonfly && (!windows || tinygo)) || wasip2

package interp

// This file stands in for terminal_linux.go and terminal_bsd.go on a
// system where hail does not find a terminal, and in a build of TinyGo for
// Windows, which cannot call the console.

import "os"

// isTerminal returns false.
func isTerminal(*os.File) bool {
	return false
}
