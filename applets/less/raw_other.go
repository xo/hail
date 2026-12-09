//go:build !linux || wasip2

package less

import "github.com/xo/hail/applet"

// The bits of the mode of a terminal, as most kinds of Linux define them.
// hail reads and changes the settings of a terminal on Linux only.
const (
	isig   = 0x1
	icanon = 0x2
	echo   = 0x8
	echoe  = 0x10
	echok  = 0x20
	echonl = 0x40
	opost  = 0x1
	onlcr  = 0x4
	vtime  = 5
	vmin   = 6
)

// rawMode returns the mode t without the line editing, the echo and the
// signals of the keys, and with a read that waits at most a tenth of a
// second for a key. The terminal writes a newline as it is, because less
// writes CR LF itself.
func rawMode(t applet.Termios) applet.Termios {
	t.Lflag &^= icanon | echo | echoe | echok | echonl | isig
	t.Oflag = t.Oflag&^onlcr | opost
	t.Cc[vmin] = 0
	t.Cc[vtime] = 1
	return t
}
