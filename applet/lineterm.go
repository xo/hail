package applet

import (
	"context"
	"io"
	"sync"
)

// LineTerminal is the terminal of a session as a line editor takes it,
// such as rline.WithTerminal: Read, Write and Size, with Resized and
// SetRaw. An applet that edits lines, such as a guest of D52, passes it to
// its line editor, and so reads its keys through the session on every
// system, the console of the browser build included.
type LineTerminal struct {
	s   *Session
	ctx context.Context
	out io.Writer

	// mu keeps one Read at a time, and guards buf, the input that Read
	// did not give yet.
	mu  sync.Mutex
	buf []byte
	// resized gets a value when the size of the window changes, and when
	// the applet goes on after a stop, so that the editor draws its line
	// again.
	resized chan struct{}
}

// Terminal returns the terminal of the session for a line editor. Read
// waits for the keys until ctx ends, and Write writes to out, such as
// inv.Stdout. The session keeps the mode of the terminal: close the
// session when the editor ends.
func (s *Session) Terminal(ctx context.Context, out io.Writer) *LineTerminal {
	return &LineTerminal{s: s, ctx: ctx, out: out, resized: make(chan struct{}, 1)}
}

// Read reads the keys that the user types. It returns io.EOF when the
// terminal hangs up, and the error of the context when it ends.
func (t *LineTerminal) Read(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for len(t.buf) == 0 {
		ev, err := t.s.Next(t.ctx, -1)
		if err != nil {
			return 0, err
		}
		switch ev.Kind {
		case EventInput:
			t.buf = append(t.buf, ev.Input...)
		case EventResize, EventResume:
			t.notify()
		case EventHangup:
			return 0, io.EOF
		}
	}
	n := copy(p, t.buf)
	t.buf = t.buf[n:]
	return n, nil
}

// notify tells the editor that it must draw its line again.
func (t *LineTerminal) notify() {
	select {
	case t.resized <- struct{}{}:
	default:
	}
}

// Write writes what the terminal shows.
func (t *LineTerminal) Write(p []byte) (int, error) {
	return t.out.Write(p) //nolint:wrapcheck // the error of the terminal, as it is
}

// Size returns the width and the height of the window, in characters, or
// 80 by 24 when the session cannot find them.
func (t *LineTerminal) Size() (cols, rows int) {
	ws, err := t.s.Size()
	if err != nil || ws.Cols == 0 || ws.Rows == 0 {
		return 80, 24
	}
	return int(ws.Cols), int(ws.Rows)
}

// Resized returns a channel that gets a value when the size of the window
// changes, or when the applet goes on after a stop.
func (t *LineTerminal) Resized() <-chan struct{} {
	return t.resized
}

// SetRaw turns raw mode on or off. Raw mode reads each key, with no echo,
// and gives Ctrl-C as a key. Ctrl-Z still stops the applet, and a newline
// that the editor writes still starts the next line at the left edge. The
// other mode is the mode that the session found.
func (t *LineTerminal) SetRaw(on bool) error {
	if on {
		return t.s.SetMode(Mode{Suspend: true, Newline: true})
	}
	return t.s.SetMode(Mode{Echo: true, Lines: true, Signals: true, Suspend: true, Newline: true, Flow: true})
}
