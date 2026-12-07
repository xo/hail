//go:build !wasip2

package vfs

import (
	"errors"

	"golang.org/x/sys/unix"
)

// This file holds copyRange of the os backend on Linux, which copies with
// copy_file_range(2). It is part of the os backend. See os.go.

// copyRange copies at most n bytes from the descriptor rfd to wfd, from the
// offset of each, inside the kernel.
func copyRange(rfd, wfd, n int) (int, error) {
	for {
		c, err := unix.CopyFileRange(rfd, nil, wfd, nil, n, 0)
		if err != unix.EINTR {
			return c, err
		}
	}
}

// copyFallback reports whether err, from the first call of copyRange, says
// that the system or the files cannot copy this way, so that the caller
// copies with reads and writes. EXDEV comes from two file systems before
// Linux 5.3 and from two kinds of file system after 5.18. EINVAL comes from
// a file that is not regular, such as a pipe. EBADF comes from a file
// opened with O_APPEND. EPERM and ENOSYS come from a filter of system
// calls or an old kernel.
func copyFallback(err error) bool {
	switch {
	case errors.Is(err, unix.EXDEV), errors.Is(err, unix.EINVAL), errors.Is(err, unix.EBADF),
		errors.Is(err, unix.EOPNOTSUPP), errors.Is(err, unix.ENOSYS), errors.Is(err, unix.EPERM),
		errors.Is(err, unix.EISDIR), errors.Is(err, unix.ETXTBSY), errors.Is(err, unix.EOVERFLOW):
		return true
	}
	return false
}

// copyErrorOp returns "write" for an error of the destination, and "read"
// for the others.
func copyErrorOp(err error) string {
	switch {
	case errors.Is(err, unix.ENOSPC), errors.Is(err, unix.EDQUOT), errors.Is(err, unix.EFBIG), errors.Is(err, unix.EPIPE):
		return "write"
	}
	return "read"
}
