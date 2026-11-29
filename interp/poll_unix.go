//go:build unix && !wasip2

package interp

// This file waits for input on a descriptor with poll, for read -t.

import (
	"errors"
	"os"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// waitReadable waits until f has input to read, or until d has passed. A
// negative d waits without a limit. It returns false when d passed first.
// It reaches the descriptor through SyscallConn, because Fd puts f in
// blocking mode.
func waitReadable(f *os.File, d time.Duration) bool {
	if d < 0 {
		return true
	}
	rc, err := f.SyscallConn()
	if err != nil {
		return true
	}
	ready := true
	deadline := time.Now().Add(d)
	_ = rc.Control(func(fd uintptr) {
		for {
			ms := int(time.Until(deadline) / time.Millisecond)
			if ms < 0 {
				ms = 0
			}
			fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
			n, err := unix.Poll(fds, ms)
			if errors.Is(err, syscall.EINTR) {
				continue
			}
			ready = err != nil || n > 0
			return
		}
	})
	return ready
}

// waker wakes a shell that waits in poll for input when a signal reaches
// it: it is a pipe, whose read end becomes readable.
type waker struct {
	r, w int
}

// newWaker makes a waker.
func newWaker() (*waker, error) {
	// macOS has no pipe2, so the flags come after the pipe. syscall.ForkLock
	// keeps a child from starting in between with a copy of the pipe.
	var p [2]int
	syscall.ForkLock.RLock()
	err := unix.Pipe(p[:])
	if err == nil {
		unix.CloseOnExec(p[0])
		unix.CloseOnExec(p[1])
	}
	syscall.ForkLock.RUnlock()
	if err != nil {
		return nil, err
	}
	for _, fd := range p {
		if err := unix.SetNonblock(fd, true); err != nil {
			_ = unix.Close(p[0])
			_ = unix.Close(p[1])
			return nil, err
		}
	}
	return &waker{r: p[0], w: p[1]}, nil
}

// wake makes the read end readable.
func (w *waker) wake() {
	_, _ = unix.Write(w.w, []byte{0})
}

// close closes both ends.
func (w *waker) close() {
	_ = unix.Close(w.r)
	_ = unix.Close(w.w)
}

// pollInput waits until f has input to read, until d has passed, or until
// w wakes. A negative d waits without a limit. It reports whether f has
// input, and whether w woke, and then empties w.
func pollInput(f *os.File, d time.Duration, w *waker) (ready, woken bool) {
	ready = true
	deadline := time.Now().Add(d)
	control := func(fn func(uintptr)) {
		rc, err := f.SyscallConn()
		if err != nil {
			// TinyGo gives no SyscallConn, and Fd changes no mode there.
			fn(f.Fd())
			return
		}
		_ = rc.Control(fn)
	}
	control(func(fd uintptr) {
		for {
			ms := -1
			if d >= 0 {
				ms = max(int(time.Until(deadline)/time.Millisecond), 0)
			}
			fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}, {Fd: int32(w.r), Events: unix.POLLIN}}
			n, err := unix.Poll(fds, ms)
			if errors.Is(err, syscall.EINTR) {
				continue
			}
			if err != nil {
				return
			}
			if fds[1].Revents != 0 {
				var b [16]byte
				for {
					if m, _ := unix.Read(w.r, b[:]); m <= 0 {
						break
					}
				}
				ready, woken = fds[0].Revents != 0, true
				return
			}
			ready = n > 0
			return
		}
	})
	return ready, woken
}
