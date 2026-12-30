//go:build windows

package applet

import (
	"fmt"

	"golang.org/x/sys/windows"
)

// systemTerminals is the part Terminals of Windows, where a terminal is a
// console. It finds a console and the size of its window. Attr and SetAttr
// are not supported, because a console has no termios. A session of the
// terminal sets the mode of the console through a [Mode].
type systemTerminals struct{}

// consoleHandle returns the handle of the file f, when f has one.
func consoleHandle(f any) (windows.Handle, bool) {
	d, ok := f.(interface{ Fd() uintptr })
	if !ok {
		return 0, false
	}
	return windows.Handle(d.Fd()), true
}

// screenHandle returns the handle of the file f for its output. A file that
// has one handle to read and another to write, as [vfs.TTY] has, gives the
// second one with OutFd.
func screenHandle(f any) (windows.Handle, bool) {
	if d, ok := f.(interface{ OutFd() uintptr }); ok {
		return windows.Handle(d.OutFd()), true
	}
	return consoleHandle(f)
}

// IsTerminal reports whether f is a console: a handle whose console mode
// Windows can read.
func (systemTerminals) IsTerminal(f any) bool {
	h, ok := consoleHandle(f)
	var mode uint32
	return ok && windows.GetConsoleMode(h, &mode) == nil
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

// Size returns the size of the window of the console of the output f.
func (systemTerminals) Size(f any) (WinSize, error) {
	h, ok := screenHandle(f)
	if !ok {
		return WinSize{}, fmt.Errorf("console size: %w", windows.ERROR_INVALID_HANDLE)
	}
	var info windows.ConsoleScreenBufferInfo
	if err := windows.GetConsoleScreenBufferInfo(h, &info); err != nil {
		return WinSize{}, fmt.Errorf("console size: %w", err)
	}
	return WinSize{
		Rows: uint16(info.Window.Bottom - info.Window.Top + 1),
		Cols: uint16(info.Window.Right - info.Window.Left + 1),
	}, nil
}

func (systemTerminals) SetSize(any, WinSize) error {
	return fmt.Errorf("TIOCSWINSZ: %w", unsupported)
}
