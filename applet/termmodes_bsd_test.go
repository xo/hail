//go:build darwin || freebsd || netbsd || openbsd || dragonfly

package applet

import (
	"testing"

	"golang.org/x/sys/unix"
)

// altwerase is a flag that Linux does not have. The package unix has no name for
// it on NetBSD.
const altwerase = 0x200

// TestTermiosOfLinux checks that settings of this system survive the way to the
// bits of Linux and back, with the ones that Linux does not have.
func TestTermiosOfLinux(t *testing.T) {
	var u unix.Termios
	setFlags(&u, unix.BRKINT|unix.ICRNL|unix.IXON|unix.IMAXBEL, unix.OPOST|unix.ONLCR|oxtabs|unix.ONOEOT,
		unix.CREAD|unix.CS8|unix.HUPCL, unix.ECHO|unix.ECHOE|unix.ISIG|unix.ICANON|unix.IEXTEN|altwerase)
	for i := range u.Cc {
		u.Cc[i] = uint8(i + 1)
	}
	u.Cc[unix.VEOL], u.Cc[unix.VMIN], u.Cc[unix.VTIME] = disabled, 1, 0
	got := linuxTermios(&u)
	if got.Iflag != 0x2502 || got.Oflag != 0x1805 || got.Cflag != 0x4b0 || got.Lflag != 0x801b {
		t.Errorf("got the flags %#x, %#x, %#x, %#x", got.Iflag, got.Oflag, got.Cflag, got.Lflag)
	}
	if got.Cc[2] != unix.VERASE+1 || got.Cc[11] != 0 || got.Cc[5] != 0 || got.Cc[6] != 1 {
		t.Errorf("got the characters %v", got.Cc)
	}
	back := u
	setLinuxTermios(&back, got)
	if back != u {
		t.Errorf("got %+v, want %+v", back, u)
	}
	got.Oflag &^= 0x1800
	got.Lflag &^= 0x8
	setLinuxTermios(&back, got)
	if back.Oflag&oxtabs != 0 || back.Lflag&unix.ECHO != 0 || back.Oflag&unix.ONOEOT == 0 || back.Lflag&altwerase == 0 {
		t.Errorf("got the flags %#x and %#x", back.Oflag, back.Lflag)
	}
}
