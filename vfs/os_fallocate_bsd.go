//go:build freebsd || netbsd

package vfs

import (
	"errors"
	"io/fs"
	"os"
	"unsafe"

	"golang.org/x/sys/unix"
)

// fallocate does what fallocate(2) of Linux does on f, a file of the os
// backend. It allocates with posix_fallocate(2), which sets the size of
// the file to off+length when it is smaller, and frees a range with
// freeRange. It fails with EOPNOTSUPP for the other modes, and on a
// processor of 32 bits, where the calls split each offset in two words.
func fallocate(f File, mode uint32, off, length int64) error {
	of, ok := f.(*os.File)
	if !ok {
		return &fs.PathError{Op: "fallocate", Err: errors.ErrUnsupported}
	}
	var err error
	switch {
	case unsafe.Sizeof(uintptr(0)) < 8:
		err = unix.EOPNOTSUPP
	case mode == 0:
		err = posixFallocate(int(of.Fd()), off, length)
	case mode == FallocPunchHole|FallocKeepSize:
		err = freeRange(int(of.Fd()), off, length)
	default:
		err = unix.EOPNOTSUPP
	}
	if err != nil {
		return &fs.PathError{Op: "fallocate", Path: of.Name(), Err: err}
	}
	return nil
}

// posixFallocate calls posix_fallocate(2) on the file fd. The call gives
// its error as its value, and not in errno.
func posixFallocate(fd int, off, length int64) error {
	for {
		a := fallocArgs(fd, off, length)
		r, _, errno := unix.Syscall6(sysPosixFallocate, a[0], a[1], a[2], a[3], a[4], a[5])
		if errno == 0 {
			errno = unix.Errno(r)
		}
		switch errno {
		case 0:
			return nil
		case unix.EINTR:
			continue
		}
		return errno
	}
}
