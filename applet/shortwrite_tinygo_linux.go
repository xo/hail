//go:build tinygo && linux && !wasip2

package applet

import (
	"errors"
	"io"

	"golang.org/x/sys/unix"
)

// lostReader reports whether err is a short write to the standard output, and
// that is a pipe that no process reads. When the last reader goes away in the
// middle of a write, the kernel raises SIGPIPE and returns the bytes that
// went before. Go writes the rest and gets EPIPE. TinyGo returns the short
// count, and bufio makes io.ErrShortWrite of it.
func (inv *Invocation) lostReader(err error) bool {
	if !errors.Is(err, io.ErrShortWrite) {
		return false
	}
	fd, ok := descriptor(inv.Stdout)
	if !ok {
		return false
	}
	fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLOUT}}
	n, err := unix.Poll(fds, 0)
	return err == nil && n > 0 && fds[0].Revents&unix.POLLERR != 0
}
