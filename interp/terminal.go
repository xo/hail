package interp

import (
	"os"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/internal/tty"
)

// isTerminal reports whether f is a terminal.
func isTerminal(f *os.File) bool {
	return tty.IsTerminal(f)
}

// isTerminalFile reports whether the open file f of the shell is a
// terminal, for test -t. A file with a real descriptor asks the system. A
// file without one, such as the console of a host page, asks the part
// Terms of Config, as an applet does through the same file.
func (s *Shell) isTerminalFile(f *openFile) bool {
	switch {
	case f == nil:
		return false
	case f.f != nil:
		return isTerminal(f.f)
	}
	c, ok := s.fam.terms.(applet.TerminalChecker)
	return ok && c.IsTerminal(appletFile(f))
}
