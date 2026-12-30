//go:build freebsd || netbsd || openbsd || dragonfly

package applet

import "golang.org/x/sys/unix"

// setFlags sets the four flags of u, which have 32 bits on the BSD systems.
func setFlags(u *unix.Termios, iflag, oflag, cflag, lflag uint64) {
	u.Iflag, u.Oflag, u.Cflag, u.Lflag = uint32(iflag), uint32(oflag), uint32(cflag), uint32(lflag)
}
