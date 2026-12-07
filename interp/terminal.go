package interp

import (
	"os"

	"github.com/xo/hail/internal/tty"
)

// isTerminal reports whether f is a terminal.
func isTerminal(f *os.File) bool {
	return tty.IsTerminal(f)
}
