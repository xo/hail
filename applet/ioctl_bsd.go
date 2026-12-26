//go:build freebsd || netbsd || openbsd

package applet

import (
	"unsafe"

	"golang.org/x/sys/unix"
)

// askDevice makes the request req of ioctl on the descriptor fd with the
// bytes b, which the kernel can change. OpenBSD ends a program that calls
// the kernel by itself, and x/sys exports no call for any bytes. So the bytes
// go through a call of x/sys that passes its pointer on.
func askDevice(fd int, req uint, b []byte) error {
	// The kernel copies as many bytes as req says, and never sees a Termios.
	room := make([]byte, max(len(b), int(unsafe.Sizeof(unix.Termios{}))))
	copy(room, b)
	err := unix.IoctlSetTermios(fd, req, (*unix.Termios)(unsafe.Pointer(&room[0])))
	copy(b, room)
	return err
}
