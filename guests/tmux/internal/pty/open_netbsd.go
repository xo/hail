package pty

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/unix"
)

// ptmget is struct ptmget of sys/ttycom.h as the kernel writes it. Ptmget of
// x/sys has longer names.
type ptmget struct {
	leader, follower         int32
	leaderName, followerName [16]byte
}

// open opens a pseudo-terminal. It returns the leader side and the path of
// the follower side.
func open() (int, string, error) {
	fd, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		return 0, "", fmt.Errorf("opening /dev/ptmx: %w", err)
	}
	if err := unix.IoctlSetInt(fd, unix.TIOCGRANTPT, 0); err != nil {
		_ = unix.Close(fd)
		return 0, "", fmt.Errorf("granting a new terminal: %w", err)
	}
	var p ptmget
	if _, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), unix.TIOCPTSNAME, uintptr(unsafe.Pointer(&p))); errno != 0 {
		_ = unix.Close(fd)
		return 0, "", fmt.Errorf("reading the name of a new terminal: %w", errno)
	}
	return fd, unix.ByteSliceToString(p.followerName[:]), nil
}
