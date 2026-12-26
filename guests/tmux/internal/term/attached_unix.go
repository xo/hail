//go:build unix && !wasip2

package term

import (
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

// ForAttachedClient returns the modes that tmux gives the terminal of an
// attached client: each byte arrives as it is and the output does not change.
func (m *Modes) ForAttachedClient() *Modes {
	t := m.termios
	t.Iflag &^= unix.IXON | unix.IXOFF | unix.ICRNL | unix.INLCR | unix.IGNCR | unix.IMAXBEL | unix.ISTRIP
	t.Iflag |= unix.IGNBRK
	t.Oflag &^= unix.OPOST | unix.ONLCR | unix.OCRNL | unix.ONLRET
	t.Lflag &^= unix.IEXTEN | unix.ICANON | unix.ECHO | unix.ECHOE | unix.ECHONL | unix.ECHOCTL |
		unix.ECHOPRT | unix.ECHOKE | unix.ISIG
	t.Cc[unix.VMIN], t.Cc[unix.VTIME] = 1, 0
	return &Modes{termios: t}
}

// Erase returns the character of the backspace key, or 0 when there is none.
func (m *Modes) Erase() byte {
	if c := m.termios.Cc[unix.VERASE]; c != disabledCharacter {
		return c
	}
	return 0
}

// GetSize returns the size of the terminal f.
func GetSize(f *os.File) (Size, error) {
	var s Size
	err := control(f, func(fd uintptr) error {
		ws, err := unix.IoctlGetWinsize(int(fd), unix.TIOCGWINSZ)
		if err != nil {
			return fmt.Errorf("reading the size: %w", err)
		}
		s = Size{int(ws.Col), int(ws.Row), int(ws.Xpixel), int(ws.Ypixel)}
		return nil
	})
	return s, err
}

// DropOutput drops the output that the terminal f did not show yet.
func DropOutput(f *os.File) error {
	return control(f, func(fd uintptr) error {
		if err := dropOutput(int(fd)); err != nil {
			return fmt.Errorf("dropping the output: %w", err)
		}
		return nil
	})
}
