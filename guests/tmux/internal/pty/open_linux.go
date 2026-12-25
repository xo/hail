//go:build !wasip2

package pty

import (
	"fmt"
	"strconv"

	"golang.org/x/sys/unix"
)

// open opens a pseudo-terminal. It returns the leader side and the path of
// the follower side.
func open() (int, string, error) {
	fd, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		return 0, "", fmt.Errorf("opening /dev/ptmx: %w", err)
	}
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		_ = unix.Close(fd)
		return 0, "", fmt.Errorf("unlocking it: %w", err)
	}
	n, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		_ = unix.Close(fd)
		return 0, "", fmt.Errorf("reading its number: %w", err)
	}
	return fd, "/dev/pts/" + strconv.Itoa(n), nil
}
