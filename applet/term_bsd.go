//go:build darwin || freebsd || netbsd || openbsd || dragonfly

package applet

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// systemTerminals is the part Terminals of macOS and the BSD systems. It
// finds a terminal and the size of its window. Attr and SetAttr are not
// supported here, because a Termios holds the bits of Linux, which stty
// reads. A session of the terminal sets its mode through a [Mode], which
// holds no bits of a system.
type systemTerminals struct{}

// IsTerminal asks for the settings with TIOCGETA, as isatty of the C
// library does.
func (systemTerminals) IsTerminal(f any) bool {
	return control(f, func(fd int) error {
		_, err := unix.IoctlGetTermios(fd, unix.TIOCGETA)
		return err
	}) == nil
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

// Size reads the size with TIOCGWINSZ.
func (systemTerminals) Size(f any) (WinSize, error) {
	var ws WinSize
	err := control(f, func(fd int) error {
		w, err := unix.IoctlGetWinsize(fd, unix.TIOCGWINSZ)
		if err != nil {
			return err
		}
		ws = WinSize{Rows: w.Row, Cols: w.Col, XPixel: w.Xpixel, YPixel: w.Ypixel}
		return nil
	})
	return ws, err
}

// SetSize changes the size with TIOCSWINSZ.
func (systemTerminals) SetSize(f any, ws WinSize) error {
	return control(f, func(fd int) error {
		return unix.IoctlSetWinsize(fd, unix.TIOCSWINSZ, &unix.Winsize{Row: ws.Rows, Col: ws.Cols, Xpixel: ws.XPixel, Ypixel: ws.YPixel})
	})
}
