package applet

import (
	"io"
	"os"
	"sync"
)

// sharedInput is the standard input of an applet that is not a file of the
// system, once the applet ran a program on it. The programs that the
// applet runs one after another, and the applet itself, read it in turn,
// as processes that inherit one descriptor do. It keeps the bytes that it
// read and that no program took, and gives them first to the next reader.
//
// One read of the input waits at a time, in a task of its own, so that a
// copy for a program can stop while that read waits. The bytes of that
// read stay for the next reader.
type sharedInput struct {
	in io.Reader

	mu sync.Mutex
	// buf holds the bytes that were read and that no reader took yet.
	buf []byte
	// err is the error that ended the input, such as io.EOF.
	err error
	// reading is true while the task reads the input. ready closes when
	// that read ends.
	reading bool
	ready   chan struct{}
}

// shareInput returns the shared input of inv, and makes it the standard
// input of inv when it was not yet.
func shareInput(inv *Invocation) *sharedInput {
	if s, ok := inv.Stdin.(*sharedInput); ok {
		return s
	}
	s := &sharedInput{in: inv.Stdin}
	inv.Stdin = s
	return s
}

// Read reads from the bytes that wait, and else from the input.
func (s *sharedInput) Read(p []byte) (int, error) {
	n, err, _ := s.read(p, nil)
	return n, err
}

// read reads as Read does, but returns stopped when stop closes before
// any byte comes. A read of the input that waits then goes on, and its
// bytes stay for the next reader.
func (s *sharedInput) read(p []byte, stop <-chan struct{}) (n int, err error, stopped bool) {
	if len(p) == 0 {
		return 0, nil, false
	}
	for {
		s.mu.Lock()
		if len(s.buf) > 0 {
			n = copy(p, s.buf)
			s.buf = s.buf[n:]
			s.mu.Unlock()
			return n, nil, false
		}
		if s.err != nil {
			err = s.err
			s.mu.Unlock()
			return 0, err, false
		}
		if !s.reading {
			s.reading = true
			s.ready = make(chan struct{})
			ready := s.ready
			Go(func() { s.fill(ready) })
		}
		ready := s.ready
		s.mu.Unlock()
		select {
		case <-ready:
		case <-stop:
			return 0, nil, true
		}
	}
}

// ReadInput reads the standard input of inv as Read does, but returns
// stopped when stop closes before any byte comes, as for nc, which ends
// while a read of its input waits. That read goes on in a task of its own,
// and its bytes stay for the next reader of the input of inv.
func (inv *Invocation) ReadInput(p []byte, stop <-chan struct{}) (n int, stopped bool, err error) {
	n, err, stopped = shareInput(inv).read(p, stop)
	return n, stopped, err
}

// fill reads the input once, keeps what it read, and closes ready.
func (s *sharedInput) fill(ready chan struct{}) {
	b := make([]byte, 32*1024)
	n, err := s.in.Read(b)
	s.mu.Lock()
	s.buf = append(s.buf, b[:n]...)
	if err != nil {
		s.err = err
	}
	s.reading = false
	s.mu.Unlock()
	close(ready)
}

// unread gives the bytes p back, before every byte that waits.
func (s *sharedInput) unread(p []byte) {
	if len(p) == 0 {
		return
	}
	s.mu.Lock()
	s.buf = append(append(make([]byte, 0, len(p)+len(s.buf)), p...), s.buf...)
	s.mu.Unlock()
}

// inputCopy copies a shared input into the pipe of the standard input of a
// program.
type inputCopy struct {
	in *sharedInput
	// r is the end of the pipe that the program reads. The runner keeps
	// its own copy, so that it can take back what the program did not
	// read.
	r    *os.File
	stop chan struct{}
	task *Task
}

// copyInput starts the copy of in into the pipe whose ends are r and w.
func copyInput(in *sharedInput, r, w *os.File) *inputCopy {
	c := &inputCopy{in: in, r: r, stop: make(chan struct{})}
	c.task = Go(func() {
		defer func() { _ = w.Close() }()
		b := make([]byte, 32*1024)
		for {
			select {
			case <-c.stop:
				return
			default:
			}
			n, err, stopped := in.read(b, c.stop)
			if stopped {
				return
			}
			// The write of TinyGo to a pipe can take part of b and return
			// no error, so the copy writes until every byte is in the pipe.
			for off := 0; off < n; {
				m, werr := w.Write(b[off:n])
				off += m
				if werr != nil || m == 0 {
					in.unread(b[off:n])
					return
				}
			}
			if err != nil {
				return
			}
		}
	})
	return c
}

// finish ends the copy after the program ended, or did not start. It
// takes back the bytes that are still in the pipe, which the program did
// not read, and gives them to the next reader before the rest of the
// input.
func (c *inputCopy) finish() {
	close(c.stop)
	// The copy closes its end of the pipe when it stops, and a write that
	// waits for room ends as this read empties the pipe.
	rest, _ := io.ReadAll(c.r)
	_ = c.task.Wait()
	_ = c.r.Close()
	c.in.unread(rest)
}

// leave lets the copy go on alone for a program that goes on alone. It
// ends when the input ends or the program stops reading.
func (c *inputCopy) leave() {
	_ = c.r.Close()
}
