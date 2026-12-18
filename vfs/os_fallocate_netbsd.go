//go:build netbsd

package vfs

import "golang.org/x/sys/unix"

// The calls of NetBSD that fallocate makes. Each takes a word of padding
// before its first offset.
const (
	// sysPosixFallocate is posix_fallocate(2).
	sysPosixFallocate = 479
	// sysFdiscard is fdiscard(2).
	sysFdiscard = 480
)

// fallocArgs returns the arguments of posix_fallocate(2) on a processor of
// 64 bits.
func fallocArgs(fd int, off, length int64) [6]uintptr {
	return [6]uintptr{uintptr(fd), 0, uintptr(off), uintptr(length)}
}

// freeRange frees the range of length bytes at off of the file fd with
// fdiscard(2), and keeps its size.
func freeRange(fd int, off, length int64) error {
	for {
		_, _, errno := unix.Syscall6(sysFdiscard, uintptr(fd), 0, uintptr(off), uintptr(length), 0, 0)
		switch errno {
		case 0:
			return nil
		case unix.EINTR:
			continue
		}
		return errno
	}
}
