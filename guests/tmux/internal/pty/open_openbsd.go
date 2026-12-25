package pty

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/unix"
)

// ptmget is struct ptmget of sys/tty.h.
type ptmget struct {
	leader, follower         int32
	leaderName, followerName [16]byte
}

// reqPTMGet is PTMGET of sys/tty.h, which x/sys does not have.
const reqPTMGet = 0x40287401

// The kernel writes a ptmget into a unix.Termios, so it must fit.
var _ [unsafe.Sizeof(unix.Termios{}) - unsafe.Sizeof(ptmget{})]byte

// open opens a pseudo-terminal. It returns the leader side and the path of
// the follower side.
//
// OpenBSD allows a system call only through its C library, and x/sys exports
// no ioctl that takes any pointer. IoctlGetTermios gives the kernel a buffer
// that is large enough.
func open() (int, string, error) {
	ptm, err := unix.Open("/dev/ptm", unix.O_RDWR|unix.O_CLOEXEC, 0)
	if err != nil {
		return 0, "", fmt.Errorf("opening /dev/ptm: %w", err)
	}
	defer func() { _ = unix.Close(ptm) }()
	buf, err := unix.IoctlGetTermios(ptm, reqPTMGet)
	if err != nil {
		return 0, "", fmt.Errorf("asking for a new terminal: %w", err)
	}
	p := (*ptmget)(unsafe.Pointer(buf))
	unix.CloseOnExec(int(p.leader))
	_ = unix.Close(int(p.follower))
	return int(p.leader), unix.ByteSliceToString(p.followerName[:]), nil
}
