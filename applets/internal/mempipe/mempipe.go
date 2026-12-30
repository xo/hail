// Package mempipe holds a pipe in memory with a buffer, for the applets that
// give the output of one program to another.
package mempipe

import (
	"io"
	"sync"
	"syscall"
)

// pipeSize is the most bytes that a pipe holds, as a pipe of Linux.
const pipeSize = 64 * 1024

// ErrPipe is the error of a write to a pipe that nobody reads.
var ErrPipe error = syscall.EPIPE

// Pipe is a pipe in memory with a buffer. A program that writes less than
// pipeSize ends well even when the reader does not read all of it, as with a
// pipe of the system. That decides the status of zcmp and of ifne.
type Pipe struct {
	mu   sync.Mutex
	cond *sync.Cond
	// buf holds the bytes from at to end.
	buf     []byte
	at, end int
	// written is true after the end of the writer, and closed after that
	// of the reader.
	written, closed bool
	// Patient is true when the writer can fill the buffer after the end
	// of the reader, as when the writer was faster. The status of an applet
	// then does not depend on which of the two is faster.
	Patient bool
}

// New returns an empty pipe.
func New() *Pipe {
	p := &Pipe{buf: make([]byte, pipeSize)}
	p.cond = sync.NewCond(&p.mu)
	return p
}

// Read satisfies [io.Reader]. It gives io.EOF after Close.
func (p *Pipe) Read(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(b) == 0 {
		return 0, nil
	}
	for p.at == p.end && !p.written && !p.closed {
		p.cond.Wait()
	}
	if p.at == p.end || p.closed {
		return 0, io.EOF
	}
	n := copy(b, p.buf[p.at:p.end])
	if p.at += n; p.at == p.end {
		p.at, p.end = 0, 0
	}
	p.cond.Broadcast()
	return n, nil
}

// Write satisfies [io.Writer].
func (p *Pipe) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for {
		if p.closed && !p.Patient {
			return n, ErrPipe
		}
		if n == len(b) {
			return n, nil
		}
		if p.end == len(p.buf) && p.at > 0 {
			p.end = copy(p.buf, p.buf[p.at:p.end])
			p.at = 0
		}
		if p.end == len(p.buf) {
			if p.closed {
				return n, ErrPipe
			}
			p.cond.Wait()
			continue
		}
		c := copy(p.buf[p.end:], b[n:])
		p.end += c
		n += c
		p.cond.Broadcast()
	}
}

// Finish ends the data. The writer calls it.
func (p *Pipe) Finish() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.written = true
	p.cond.Broadcast()
}

// Close makes later writes fail. The reader calls it.
func (p *Pipe) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	p.cond.Broadcast()
}
