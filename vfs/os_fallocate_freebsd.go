//go:build freebsd

package vfs

import (
	"unsafe"

	"golang.org/x/sys/unix"
)

// The calls of FreeBSD that fallocate makes.
const (
	sysPosixFallocate = unix.SYS_POSIX_FALLOCATE
	// sysFspacectl is fspacectl(2), of FreeBSD 14.
	sysFspacectl = 580
	// spacectlDealloc is SPACECTL_DEALLOC, the command of fspacectl that
	// frees a range.
	spacectlDealloc = 1
)

// fallocArgs returns the arguments of posix_fallocate(2) on a processor of
// 64 bits.
func fallocArgs(fd int, off, length int64) [6]uintptr {
	return [6]uintptr{uintptr(fd), uintptr(off), uintptr(length)}
}

// spacectlRange is struct spacectl_range of FreeBSD.
type spacectlRange struct {
	offset, length int64
}

// freeRange frees the range of length bytes at off of the file fd with
// fspacectl(SPACECTL_DEALLOC), and keeps its size. The bytes of a block
// that the range only covers in part become zeros.
func freeRange(fd int, off, length int64) error {
	req := spacectlRange{offset: off, length: length}
	var left spacectlRange
	for req.length > 0 {
		_, _, errno := unix.Syscall6(sysFspacectl, uintptr(fd), spacectlDealloc, uintptr(unsafe.Pointer(&req)), 0, uintptr(unsafe.Pointer(&left)), 0)
		switch errno {
		case 0:
			return nil
		case unix.EINTR:
			// left holds the range that is not yet freed.
			req = left
			continue
		}
		return errno
	}
	return nil
}
