//go:build !windows && !(linux && !wasip2) && !darwin && !freebsd && !netbsd && !openbsd && !dragonfly

package applet

import (
	"fmt"
	"os"

	"github.com/xo/hail/internal/tty"
)

// systemTerminals is the part Terminals of a system where hail reads no
// settings of a terminal, such as WASI and the browser.
type systemTerminals struct{}

// IsTerminal reports whether f is a file of the system that is a
// terminal.
func (systemTerminals) IsTerminal(f any) bool {
	osf, ok := f.(*os.File)
	return ok && osf != nil && tty.IsTerminal(osf)
}

func (systemTerminals) Name(any) (string, error) {
	return "", fmt.Errorf("ttyname: %w", unsupported)
}

func (systemTerminals) Attr(any) (Termios, error) {
	return Termios{}, fmt.Errorf("tcgetattr: %w", unsupported)
}

func (systemTerminals) SetAttr(any, int, Termios) error {
	return fmt.Errorf("tcsetattr: %w", unsupported)
}

func (systemTerminals) Size(any) (WinSize, error) {
	return WinSize{}, fmt.Errorf("TIOCGWINSZ: %w", unsupported)
}

func (systemTerminals) SetSize(any, WinSize) error {
	return fmt.Errorf("TIOCSWINSZ: %w", unsupported)
}
