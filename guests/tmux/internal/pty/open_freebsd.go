package pty

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/unix"
)

// nameArg is struct fiodgname_arg of sys/filio.h.
type nameArg struct {
	size int32
	buf  *byte
}

// fiodgname is FIODGNAME of sys/filio.h, which x/sys does not have.
const fiodgname = 0x80000000 | unsafe.Sizeof(nameArg{})<<16 | 'f'<<8 | 120

// open opens a pseudo-terminal. It returns the leader side and the path of
// the follower side.
func open() (int, string, error) {
	fd, _, errno := unix.Syscall(unix.SYS_POSIX_OPENPT, unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0, 0)
	if errno != 0 {
		return 0, "", fmt.Errorf("calling posix_openpt: %w", errno)
	}
	var name [64]byte
	arg := nameArg{size: int32(len(name)), buf: &name[0]}
	if _, _, errno := unix.Syscall(unix.SYS_IOCTL, fd, fiodgname, uintptr(unsafe.Pointer(&arg))); errno != 0 {
		_ = unix.Close(int(fd))
		return 0, "", fmt.Errorf("reading the name of a new terminal: %w", errno)
	}
	return int(fd), "/dev/" + unix.ByteSliceToString(name[:]), nil
}
