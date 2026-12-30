//go:build unix && !tinygo && !wasip2

package applet

import (
	"os"
	"time"
)

// wakeRead ends a read of the pipe f that waits. A read that starts later
// ends at once.
func wakeRead(f *os.File) {
	_ = f.SetReadDeadline(time.Unix(1, 0))
}

// readReady reads what the pipe f holds now into b, and does not wait. It
// returns 0 when the pipe is empty or at its end.
func readReady(f *os.File, b []byte) (n int, err error) {
	if err := f.SetReadDeadline(time.Time{}); err != nil {
		return 0, err
	}
	c, err := f.SyscallConn()
	if err != nil {
		return 0, err
	}
	// The runtime sets a pipe to not block, so read returns EAGAIN for an
	// empty one.
	cerr := c.Read(func(fd uintptr) bool {
		n, err = RawDescriptor(fd).Read(b)
		return true
	})
	if err == nil {
		err = cerr
	}
	return n, err
}
