//go:build unix && !wasip2

package server

import (
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

// pollable returns f as a file that never blocks a thread, and closes f. A
// deadline or a close then ends a read that waits. As with C tmux, the client
// sees the mode too, because it has the same open file.
func pollable(f *os.File) (*os.File, error) {
	raw, err := f.SyscallConn()
	if err != nil {
		return nil, fmt.Errorf("reading the descriptor: %w", err)
	}
	fd := -1
	var set error
	err = raw.Control(func(old uintptr) {
		if set = unix.SetNonblock(int(old), true); set == nil {
			fd, set = unix.FcntlInt(old, unix.F_DUPFD_CLOEXEC, 0)
		}
	})
	if err == nil {
		err = set
	}
	if err != nil {
		return nil, fmt.Errorf("changing the mode: %w", err)
	}
	// NewFile looks at the mode, so only a new file uses the poller.
	own := os.NewFile(uintptr(fd), f.Name())
	_ = f.Close() // nothing was written through it
	return own, nil
}

// controlFileOf returns f as a file of a control client, or nil.
func controlFileOf(f *os.File) controlFile {
	switch {
	case f == nil:
		return nil
	case runtime.GOOS != "linux":
		return &polledFile{file: f}
	}
	return f
}

// polledFile uses a file that never blocks, without the poller of Go. That one
// uses kqueue. On OpenBSD kqueue refuses one end of a named pipe, and on macOS
// it does not tell the end of one. Nor does poll there, so a read follows each
// wait.
type polledFile struct {
	file          *os.File
	reads, writes stopper
}

// stopper ends the waits of one direction of a file.
type stopper struct {
	mu      sync.Mutex
	stopped bool
	wake    *os.File // closing it ends the wait that goes on
}

func (s *stopper) stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopped = true
	if s.wake != nil {
		_ = s.wake.Close() // nothing is written to it
		s.wake = nil
	}
}

func (s *stopper) isStopped() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stopped
}

// start returns a file that becomes ready with stop. It is nil when the system
// has no more descriptors, and the wait then ends after its step.
func (s *stopper) start() *os.File {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		return nil
	}
	r, w, err := os.Pipe()
	if err != nil {
		return nil
	}
	s.wake = w
	return r
}

// end closes what start made.
func (s *stopper) end(r *os.File) {
	if r == nil {
		return
	}
	_ = r.Close() // nothing was written through it
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.wake != nil {
		_ = s.wake.Close() // as above
		s.wake = nil
	}
}

// SetReadDeadline ends the reads, whatever the time is.
func (p *polledFile) SetReadDeadline(time.Time) error {
	p.reads.stop()
	return nil
}

// SetWriteDeadline ends the writes, whatever the time is.
func (p *polledFile) SetWriteDeadline(time.Time) error {
	p.writes.stop()
	return nil
}

func (p *polledFile) Read(b []byte) (int, error) {
	n, err := p.try(&p.reads, unix.POLLIN, func(fd int) (int, error) { return unix.Read(fd, b) })
	if err == nil && n == 0 && len(b) > 0 {
		return 0, io.EOF
	}
	return n, err
}

func (p *polledFile) Write(b []byte) (int, error) {
	done := 0
	for done < len(b) {
		n, err := p.try(&p.writes, unix.POLLOUT, func(fd int) (int, error) { return unix.Write(fd, b[done:]) })
		if err != nil {
			return done, err
		}
		done += n
	}
	return done, nil
}

// try calls fn until it does not have to wait, or until stop.
func (p *polledFile) try(stop *stopper, events int16, fn func(fd int) (int, error)) (int, error) {
	const step = 200 * time.Millisecond
	raw, err := p.file.SyscallConn()
	if err != nil {
		return 0, fmt.Errorf("using the descriptor: %w", err)
	}
	wake := stop.start()
	defer stop.end(wake)
	for !stop.isStopped() {
		n, ready := 0, false
		var ferr error
		err := raw.Control(func(fd uintptr) {
			ready = pollFile(int(fd), events, step, wake)
			// A client that ends gives the file back in its old mode, and a
			// call could then block for ever.
			mode, err := unix.FcntlInt(fd, unix.F_GETFL, 0)
			blocks := err != nil || mode&unix.O_NONBLOCK == 0
			if stop.isStopped() || blocks && (!ready || events != unix.POLLIN) {
				ferr = unix.EINTR
				if ready && blocks {
					time.Sleep(step / 20)
				}
				return
			}
			n, ferr = fn(int(fd))
		})
		switch {
		case err != nil:
			return 0, fmt.Errorf("using the descriptor: %w", err)
		case ferr == nil:
			return n, nil
		case errors.Is(ferr, unix.EAGAIN):
			if ready { // poll does not know this kind of file
				time.Sleep(step / 20)
			}
		case !errors.Is(ferr, unix.EINTR):
			return 0, fmt.Errorf("using the file: %w", ferr)
		}
	}
	return 0, os.ErrDeadlineExceeded
}
