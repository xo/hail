/*
 * Copyright (c) 2007 Nicholas Marriott <nicholas.marriott@gmail.com>
 *
 * Permission to use, copy, modify, and distribute this software for any
 * purpose with or without fee is hereby granted, provided that the above
 * copyright notice and this permission notice appear in all copies.
 *
 * THE SOFTWARE IS PROVIDED "AS IS" AND THE AUTHOR DISCLAIMS ALL WARRANTIES
 * WITH REGARD TO THIS SOFTWARE INCLUDING ALL IMPLIED WARRANTIES OF
 * MERCHANTABILITY AND FITNESS. IN NO EVENT SHALL THE AUTHOR BE LIABLE FOR
 * ANY SPECIAL, DIRECT, INDIRECT, OR CONSEQUENTIAL DAMAGES OR ANY DAMAGES
 * WHATSOEVER RESULTING FROM LOSS OF MIND, USE, DATA OR PROFITS, WHETHER
 * IN AN ACTION OF CONTRACT, NEGLIGENCE OR OTHER TORTIOUS ACTION, ARISING
 * OUT OF OR IN CONNECTION WITH THE USE OR PERFORMANCE OF THIS SOFTWARE.
 */

package server

import (
	"io"
	"sync"
)

// stream writes to a file, and the server never waits for it. It keeps all that
// the file does not take yet.
type stream struct {
	to io.Writer
	// drained runs on the goroutine of the server when all is written. It can
	// be nil. failed runs there after an error, which ends the stream.
	drained func()
	failed  func(error)
	srv     *server

	mu     sync.Mutex
	more   *sync.Cond
	data   []byte
	held   bool // data waits for the end of the turn of the server
	busy   int  // bytes that the goroutine writes now
	closed bool
}

func (s *server) newStream(to io.Writer, drained func(), failed func(error)) *stream {
	w := &stream{to: to, srv: s, drained: drained, failed: failed}
	w.more = sync.NewCond(&w.mu)
	go w.run()
	return w
}

// Write adds b to what the stream writes, and never fails. The file gets all of
// one turn of the server together, as in C, because a program that reads a part
// can answer it before it has the rest.
func (w *stream) Write(b []byte) (int, error) {
	if w == nil || len(b) == 0 {
		return len(b), nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.closed {
		w.data = append(w.data, b...)
		if !w.held {
			w.held = true
			w.srv.written = append(w.srv.written, w)
		}
	}
	return len(b), nil
}

// releaseStreams lets the streams write what they got in this turn.
func (s *server) releaseStreams() {
	for i, w := range s.written {
		w.mu.Lock()
		w.held = false
		w.more.Signal()
		w.mu.Unlock()
		s.written[i] = nil
	}
	s.written = s.written[:0]
}

// pending returns how many bytes the file has not taken.
func (w *stream) pending() int {
	if w == nil {
		return 0
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.data) + w.busy
}

// close ends the stream and drops the rest of its data. It does not close the
// file.
func (w *stream) close() {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.closed = true
	w.data = nil
	w.more.Signal()
}

func (w *stream) run() {
	var spare []byte
	for {
		w.mu.Lock()
		for (len(w.data) == 0 || w.held) && !w.closed {
			w.more.Wait()
		}
		if w.closed {
			w.mu.Unlock()
			return
		}
		b := w.data
		w.data, w.busy = spare[:0], len(b)
		w.mu.Unlock()

		_, err := w.to.Write(b)
		spare = b
		if cap(spare) > 1<<20 {
			spare = nil // do not keep the memory of a large paste
		}

		w.mu.Lock()
		w.busy = 0
		empty, closed := len(w.data) == 0, w.closed
		w.mu.Unlock()
		switch {
		case closed:
			return
		case err != nil:
			w.close()
			if w.failed != nil {
				w.srv.post(func() { w.failed(err) })
			}
			return
		case empty && w.drained != nil:
			w.srv.post(w.drained)
		}
	}
}

// source reads a file on a goroutine of its own. After each read it waits for
// resume, so that a fast program cannot fill the memory of the server.
type source struct {
	srv  *server
	next chan struct{}
	// waiting is set while the goroutine waits. Only the goroutine of the
	// server uses it and what follows.
	waiting, closed bool
	// atEnd says that nothing more comes.
	atEnd bool
	// paused holds back a read that comes, and held gives it later. unread is
	// set as long as that did not happen.
	paused, unread bool
	held           func()
}

// readSize is the most that one read takes.
const readSize = 16 << 10

// newSource calls got for each read, and ended at the end of the file, both on
// the goroutine of the server. The data is good until resume.
func (s *server) newSource(from io.Reader, got func([]byte), ended func(error)) *source {
	r := &source{next: make(chan struct{}, 1), srv: s}
	go func() {
		b := make([]byte, readSize)
		for {
			n, err := from.Read(b)
			if n > 0 {
				s.post(func() {
					r.deliver(func() {
						r.waiting = true
						got(b[:n])
					})
				})
				if _, ok := <-r.next; !ok {
					return
				}
			}
			if err != nil {
				s.post(func() { r.deliver(func() { r.atEnd = true; ended(err) }) })
				return
			}
		}
	}()
	return r
}

func (r *source) deliver(fn func()) {
	switch {
	case r.closed:
	case r.paused:
		r.unread = true
		r.held = func() { r.deliver(fn) }
	default:
		r.unread = false
		fn()
	}
}

func (r *source) resume() {
	if r == nil || r.closed {
		return
	}
	r.paused = false
	switch {
	case r.held != nil:
		r.srv.post(r.held)
		r.held = nil
	case r.waiting:
		r.waiting = false
		r.next <- struct{}{}
	}
}

// pause holds back what the source reads until resume. A read that goes on can
// still take data.
func (r *source) pause() {
	if r != nil {
		r.paused = true
	}
}

// hasUnread reports whether the source holds data back.
func (r *source) hasUnread() bool { return r != nil && r.unread }

// close ends the source after the read that is going on. The caller closes the
// file.
func (r *source) close() {
	if r != nil && !r.closed {
		r.closed = true
		close(r.next)
	}
}
