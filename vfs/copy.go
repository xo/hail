package vfs

import (
	"context"
	"io"
	"syscall"
)

// CopyError is an error of [CopyFileRange]. Op is "read" when the error
// came from the source, and "write" when it came from the destination, as
// far as the error number of the system tells them apart.
type CopyError struct {
	Op  string
	Err error
}

// Error returns the text of the error under e.
func (e *CopyError) Error() string { return e.Op + ": " + e.Err.Error() }

// Unwrap returns the error under e.
func (e *CopyError) Unwrap() error { return e.Err }

// copyChunk is the most that one call of the system copies. The context is
// checked between two calls.
const copyChunk = 16 << 20

// CopyFileRange copies the rest of src to dst inside the kernel, from the
// offset of each file, with copy_file_range(2) on Linux. The data does not
// pass through hail. src and dst must be files of the os backend, with a
// descriptor.
//
// handled is false when the system or the files do not allow the copy,
// such as a pipe, a file opened with O_APPEND, or a platform other than
// Linux. Then nothing was copied, and the caller copies with reads and
// writes. It is also false when the first call copies nothing, because a
// file of /proc or /sys can give its data to read but not to
// copy_file_range.
//
// An error after the start of the copy is a [*CopyError]. ctx is checked
// between the calls, and its error ends the copy.
func CopyFileRange(ctx context.Context, dst io.Writer, src io.Reader) (written int64, handled bool, err error) {
	rfd, ok := descriptor(src)
	if !ok {
		return 0, false, nil
	}
	wfd, ok := descriptor(dst)
	if !ok {
		return 0, false, nil
	}
	for {
		if err := ctx.Err(); err != nil {
			return written, true, err
		}
		n, err := copyRange(rfd, wfd, copyChunk)
		if err != nil {
			if written == 0 && copyFallback(err) {
				return 0, false, nil
			}
			return written, true, &CopyError{Op: copyErrorOp(err), Err: err}
		}
		if n == 0 {
			return written, written > 0, nil
		}
		written += int64(n)
	}
}

// descriptor returns the descriptor of the file f, when it has one. It
// asks SyscallConn first, because Fd of the os package puts the file in
// blocking mode under Go. TinyGo gives no SyscallConn, and its Fd has no
// such effect.
func descriptor(f any) (int, bool) {
	if s, ok := f.(interface {
		SyscallConn() (syscall.RawConn, error)
	}); ok {
		if rc, err := s.SyscallConn(); err == nil {
			fd := -1
			if err := rc.Control(func(d uintptr) { fd = int(d) }); err != nil || fd < 0 {
				return 0, false
			}
			return fd, true
		}
	}
	if d, ok := f.(interface{ Fd() uintptr }); ok {
		if fd := d.Fd(); fd != ^uintptr(0) {
			return int(fd), true
		}
	}
	return 0, false
}
