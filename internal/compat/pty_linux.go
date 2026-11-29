//go:build linux

package compat

import (
	"fmt"
	"os"
	"strconv"

	"golang.org/x/sys/unix"
)

// openPty opens a pseudo-terminal of ptyCols by ptyRows, with the settings
// that Linux gives a new one. It returns the descriptor of the leader side,
// in non-blocking mode, and the follower side as a file for the shell.
func openPty() (int, *os.File, error) {
	fd, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, nil, fmt.Errorf("opening /dev/ptmx: %w", err)
	}
	fail := func(what string, err error) (int, *os.File, error) {
		_ = unix.Close(fd)
		return -1, nil, fmt.Errorf("%s: %w", what, err)
	}
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		return fail("unlocking the pseudo-terminal", err)
	}
	n, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		return fail("reading the number of the pseudo-terminal", err)
	}
	ws := &unix.Winsize{Row: ptyRows, Col: ptyCols}
	if err := unix.IoctlSetWinsize(fd, unix.TIOCSWINSZ, ws); err != nil {
		return fail("setting the size of the terminal", err)
	}
	if err := unix.SetNonblock(fd, true); err != nil {
		return fail("setting non-blocking mode", err)
	}
	name := "/dev/pts/" + strconv.Itoa(n)
	ffd, err := unix.Open(name, unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		return fail("opening "+name, err)
	}
	return fd, os.NewFile(uintptr(ffd), name), nil
}
