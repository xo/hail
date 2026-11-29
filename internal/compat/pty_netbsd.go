//go:build netbsd

package compat

import (
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/unix"
)

// ptmget is struct ptmget of sys/ttycom.h, as the kernel of NetBSD 11
// copies it out for TIOCPTSNAME: 40 bytes, as the request says, with names
// of 16 bytes. unix.Ptmget has names of 1024 bytes, so the name of the
// follower side is not where unix.Ptmget looks for it.
type ptmget struct {
	cfd, sfd int32
	cn, sn   [16]byte
}

// The size of ptmget must be the size in the request TIOCPTSNAME.
var _ [unix.TIOCPTSNAME >> 16 & 0x1fff]byte = [unsafe.Sizeof(ptmget{})]byte{}

// openPty opens a pseudo-terminal of ptyCols by ptyRows, as posix_openpt(3),
// grantpt(3) and ptsname(3) of NetBSD do. It returns the descriptor of the
// leader side, in non-blocking mode, and the follower side as a file for
// the shell. NetBSD unlocks the follower side as it opens the leader, so
// unlockpt has nothing to do.
func openPty() (int, *os.File, error) {
	fd, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, nil, fmt.Errorf("opening /dev/ptmx: %w", err)
	}
	fail := func(what string, err error) (int, *os.File, error) {
		_ = unix.Close(fd)
		return -1, nil, fmt.Errorf("%s: %w", what, err)
	}
	if err := unix.IoctlSetInt(fd, unix.TIOCGRANTPT, 0); err != nil {
		return fail("granting the pseudo-terminal", err)
	}
	var pt ptmget
	if _, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), unix.TIOCPTSNAME, uintptr(unsafe.Pointer(&pt))); errno != 0 {
		return fail("reading the name of the pseudo-terminal", errno)
	}
	name := unix.ByteSliceToString(pt.sn[:])
	if err := unix.SetNonblock(fd, true); err != nil {
		return fail("setting non-blocking mode", err)
	}
	return openFollower(fd, name, fail)
}
