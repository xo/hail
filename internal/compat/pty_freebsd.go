//go:build freebsd

package compat

import (
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/unix"
)

// fiodgnameArg is struct fiodgname_arg of sys/filio.h. Go aligns the
// pointer as C does.
type fiodgnameArg struct {
	len int32
	buf *byte
}

// fiodgname is the request FIODGNAME of FreeBSD, _IOW('f', 120, struct
// fiodgname_arg), which gives the name of the device of a descriptor, as
// ptsname(3) uses it. x/sys/unix does not give it. It is 0x80106678 on a
// system of 64 bits.
const fiodgname = 0x80000000 | (unsafe.Sizeof(fiodgnameArg{})&0x1fff)<<16 | 'f'<<8 | 120

// openPty opens a pseudo-terminal of ptyCols by ptyRows, as posix_openpt(3)
// and ptsname(3) of FreeBSD do. It returns the descriptor of the leader side,
// in non-blocking mode, and the follower side as a file for the shell.
// FreeBSD makes the follower side ready as it opens the leader, so grantpt
// and unlockpt have nothing to do.
func openPty() (int, *os.File, error) {
	r, _, errno := unix.Syscall(unix.SYS_POSIX_OPENPT, unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0, 0)
	if errno != 0 {
		return -1, nil, fmt.Errorf("opening a pseudo-terminal: %w", errno)
	}
	fd := int(r)
	fail := func(what string, err error) (int, *os.File, error) {
		_ = unix.Close(fd)
		return -1, nil, fmt.Errorf("%s: %w", what, err)
	}
	var buf [64]byte
	arg := fiodgnameArg{len: int32(len(buf)), buf: &buf[0]}
	if _, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), fiodgname, uintptr(unsafe.Pointer(&arg))); errno != 0 {
		return fail("reading the name of the pseudo-terminal", errno)
	}
	name := "/dev/" + unix.ByteSliceToString(buf[:])
	if err := unix.SetNonblock(fd, true); err != nil {
		return fail("setting non-blocking mode", err)
	}
	return openFollower(fd, name, fail)
}
