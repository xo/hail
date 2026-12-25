package pty

import (
	"fmt"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// open opens a pseudo-terminal. It returns the leader side and the path of
// the follower side.
func open() (int, string, error) {
	fd, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		return 0, "", fmt.Errorf("opening /dev/ptmx: %w", err)
	}
	// TIOCPTYGNAME writes 128 bytes. The other two write nothing.
	var name [128]byte
	for _, req := range []uintptr{unix.TIOCPTYGRANT, unix.TIOCPTYUNLK, unix.TIOCPTYGNAME} {
		_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), req, uintptr(unsafe.Pointer(&name[0])))
		if errno != 0 {
			_ = unix.Close(fd)
			return 0, "", fmt.Errorf("request %#x of a new terminal: %w", req, errno)
		}
	}
	return fd, unix.ByteSliceToString(name[:]), nil
}
