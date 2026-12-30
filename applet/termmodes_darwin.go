package applet

import "golang.org/x/sys/unix"

// setFlags sets the four flags of u, which have 64 bits on macOS.
func setFlags(u *unix.Termios, iflag, oflag, cflag, lflag uint64) {
	u.Iflag, u.Oflag, u.Cflag, u.Lflag = iflag, oflag, cflag, lflag
}
