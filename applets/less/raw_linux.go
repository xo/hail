//go:build !wasip2

package less

import (
	"github.com/xo/hail/applet"
	"golang.org/x/sys/unix"
)

// rawMode returns the mode t without the line editing, the echo and the
// signals of the keys, and with a read that waits at most a tenth of a
// second for a key. The terminal writes a newline as it is, because less
// writes CR LF itself.
func rawMode(t applet.Termios) applet.Termios {
	t.Lflag &^= unix.ICANON | unix.ECHO | unix.ECHOE | unix.ECHOK | unix.ECHONL | unix.ISIG
	t.Oflag = t.Oflag&^unix.ONLCR | unix.OPOST
	t.Cc[unix.VMIN] = 0
	t.Cc[unix.VTIME] = 1
	return t
}
