//go:build !wasip2

package reset

import (
	"github.com/xo/hail/applet"
	"golang.org/x/sys/unix"
)

// The places of the characters of -e, -i and -k in Termios.Cc.
const (
	indexErase = unix.VERASE
	indexIntr  = unix.VINTR
	indexKill  = unix.VKILL
)

// sane returns the modes t with the control characters and the flags that
// reset of ncurses sets.
func sane(t applet.Termios) applet.Termios {
	for i, c := range map[int]uint8{
		unix.VINTR: 0x03, unix.VQUIT: 0x1c, unix.VERASE: 0x7f, unix.VKILL: 0x15,
		unix.VEOF: 0x04, unix.VSTART: 0x11, unix.VSTOP: 0x13, unix.VSUSP: 0x1a,
		unix.VREPRINT: 0x12, unix.VDISCARD: 0x0f, unix.VWERASE: 0x17, unix.VLNEXT: 0x16,
	} {
		t.Cc[i] = c
	}
	t.Cc[unix.VMIN], t.Cc[unix.VTIME] = 1, 0
	t.Iflag &^= unix.IGNBRK | unix.PARMRK | unix.INPCK | unix.ISTRIP | unix.INLCR | unix.IGNCR | unix.IUCLC | unix.IXANY | unix.IXOFF
	t.Iflag |= unix.BRKINT | unix.IGNPAR | unix.ICRNL | unix.IXON | unix.IMAXBEL
	t.Oflag &^= unix.OLCUC | unix.OCRNL | unix.ONOCR | unix.ONLRET | unix.OFILL | unix.OFDEL |
		unix.NLDLY | unix.CRDLY | unix.TABDLY | unix.BSDLY | unix.VTDLY | unix.FFDLY
	t.Oflag |= unix.OPOST | unix.ONLCR
	t.Cflag &^= unix.CSIZE | unix.CSTOPB | unix.PARENB | unix.PARODD | unix.CLOCAL
	t.Cflag |= unix.CS8 | unix.CREAD | unix.HUPCL
	t.Lflag &^= unix.ECHONL | unix.NOFLSH | unix.TOSTOP | unix.ECHOPRT | unix.XCASE | unix.FLUSHO | unix.PENDIN
	t.Lflag |= unix.ISIG | unix.ICANON | unix.ECHO | unix.ECHOE | unix.ECHOK | unix.ECHOCTL | unix.ECHOKE | unix.IEXTEN
	return t
}
