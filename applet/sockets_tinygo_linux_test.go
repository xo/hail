//go:build tinygo && linux && !wasip2

package applet

import (
	"errors"
	"net"
	"testing"

	"golang.org/x/sys/unix"
)

// TestSocketCloseInUse checks that Close leaves the descriptor open while a
// call uses it, so that no new socket gets its number. Before, a thread that
// still read a closed connection took the bytes of the next one.
func TestSocketCloseInUse(t *testing.T) {
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fds[1])
	open := func() bool {
		_, err := unix.FcntlInt(uintptr(fds[0]), unix.F_GETFD, 0)
		return err == nil
	}
	c := newFDConn(t.Context(), fds[0], "unix")
	if err := c.acquire(); err != nil {
		t.Fatal(err)
	}
	if err := c.Close(); err != nil {
		t.Errorf("Close = %v", err)
	}
	if !open() {
		t.Error("Close closed a descriptor that a call uses")
	}
	if err := c.Close(); !errors.Is(err, net.ErrClosed) {
		t.Errorf("the second Close = %v, want %v", err, net.ErrClosed)
	}
	if _, err := c.Read(make([]byte, 1)); !errors.Is(err, net.ErrClosed) {
		t.Errorf("Read after Close = %v, want %v", err, net.ErrClosed)
	}
	c.release()
	if open() {
		t.Error("the end of the last call did not close the descriptor")
	}
}
