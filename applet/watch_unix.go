//go:build (linux && !wasip2) || darwin || freebsd || netbsd || openbsd || dragonfly

package applet

import (
	"sync"
	"syscall"

	"golang.org/x/sys/unix"
)

// watchWaker is a pipe that ends a wait for the events of files.
type watchWaker struct {
	r int

	// mu guards w. The wake of a context can come after close, when another
	// file can have the number of the pipe.
	mu sync.Mutex
	w  int
}

// newWatchWaker opens the pipe. macOS has no pipe2, so the flags come after
// the pipe, under syscall.ForkLock, so that no child starts in between with a
// copy of the pipe.
func newWatchWaker() (*watchWaker, error) {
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
	return &watchWaker{r: p[0], w: p[1]}, nil
}

// wake ends the wait, or the next one.
func (w *watchWaker) wake() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.w >= 0 {
		_, _ = unix.Write(w.w, []byte{0})
	}
}

// drain takes the bytes of wake out of the pipe.
func (w *watchWaker) drain() {
	var b [64]byte
	for {
		if n, err := unix.Read(w.r, b[:]); n <= 0 || err != nil {
			return
		}
	}
}

// close closes the pipe.
func (w *watchWaker) close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.w >= 0 {
		_ = unix.Close(w.r)
		_ = unix.Close(w.w)
		w.w = -1
	}
}
