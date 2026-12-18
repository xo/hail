package app

// This file gives the applets of a hosted shell the console of the host
// page as their terminal (hail-site's W6): stty, clear and a full-screen
// applet such as hail nano find it, and an applet that edits lines, such
// as a guest of D52, gets a session on it.

import (
	"context"
	"errors"
	"io"
	"sync"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/console"
)

// The bits of Lflag that the console follows, as Linux numbers them.
const (
	termISIG   = 0o1
	termICANON = 0o2
	termECHO   = 0o10
)

// consoleMode is the mode of the console in its line mode, as a terminal of
// Linux has it after stty sane.
var consoleMode = applet.Termios{
	Iflag:  0o2400,   // ICRNL IXON
	Oflag:  0o5,      // OPOST ONLCR
	Cflag:  0o277,    // B38400 CS8 CREAD
	Lflag:  0o105073, // ISIG ICANON ECHO ECHOE ECHOK ECHOCTL ECHOKE IEXTEN
	Cc:     [19]uint8{3, 28, 127, 21, 4, 0, 1, 0, 17, 19, 26, 0, 18, 15, 23, 22},
	Ispeed: 38400,
	Ospeed: 38400,
}

// consoleTerms is the part Terms of the host of a hosted shell. Its one
// terminal is the console. Every other file fails with ENOTTY, as a pipe
// does.
type consoleTerms struct {
	c *console.Console
	// mu guards mode, the settings that stty gave, apart from raw mode,
	// which the console holds.
	mu   sync.Mutex
	mode applet.Termios
}

// newConsoleTerms returns the part Terms of the console c.
func newConsoleTerms(c *console.Console) *consoleTerms {
	return &consoleTerms{c: c, mode: consoleMode}
}

// IsTerminal reports whether f is the console: the console itself, or a
// file of an invocation whose host file is the console or its reader. The
// host file of an applet in a shell that another shell started, as for
// sh -c, is a file of an invocation too, so IsTerminal follows host files
// down to the one that the page gave.
func (t *consoleTerms) IsTerminal(f any) bool {
	// Each shell adds one host file, and a bound stops a file that gives
	// itself.
	for range 64 {
		h, ok := f.(applet.HostFiler)
		if !ok {
			break
		}
		f = h.HostFile()
	}
	switch v := f.(type) {
	case *console.Console:
		return v == t.c
	case io.Reader:
		return v == t.c.Stdin()
	}
	return false
}

// check fails with ENOTTY when f is not the console.
func (t *consoleTerms) check(f any) error {
	if !t.IsTerminal(f) {
		return syscall.ENOTTY
	}
	return nil
}

// Name returns the name of the console.
func (t *consoleTerms) Name(f any) (string, error) {
	if err := t.check(f); err != nil {
		return "", err
	}
	return "/dev/console", nil
}

// Attr returns the settings of the console. ICANON, ECHO and ISIG are off
// in raw mode.
func (t *consoleTerms) Attr(f any) (applet.Termios, error) {
	if err := t.check(f); err != nil {
		return applet.Termios{}, err
	}
	t.mu.Lock()
	m := t.mode
	t.mu.Unlock()
	if t.c.Raw() {
		m.Lflag &^= termICANON | termECHO | termISIG
	} else {
		m.Lflag |= termICANON | termECHO | termISIG
	}
	return m, nil
}

// SetAttr changes the settings of the console. Without ICANON, the console
// goes to raw mode, and with it, back to its line mode.
func (t *consoleTerms) SetAttr(f any, _ int, m applet.Termios) error {
	if err := t.check(f); err != nil {
		return err
	}
	t.mu.Lock()
	t.mode = m
	t.mu.Unlock()
	return t.c.SetRaw(m.Lflag&termICANON == 0) //nolint:wrapcheck // the console gives no error of its own
}

// Size returns the size of the window of the console.
func (t *consoleTerms) Size(f any) (applet.WinSize, error) {
	if err := t.check(f); err != nil {
		return applet.WinSize{}, err
	}
	cols, rows := t.c.Size()
	return applet.WinSize{Cols: uint16(min(cols, 0xffff)), Rows: uint16(min(rows, 0xffff))}, nil
}

// SetSize fails: the page sets the size of its terminal.
func (t *consoleTerms) SetSize(f any, _ applet.WinSize) error {
	if err := t.check(f); err != nil {
		return err
	}
	return syscall.EPERM
}

// OpenSession opens a session on the console, when in or out is the
// console.
func (t *consoleTerms) OpenSession(in, out any, _ applet.SessionOptions) (applet.TerminalSession, error) {
	if (in == nil || !t.IsTerminal(in)) && (out == nil || !t.IsTerminal(out)) {
		return nil, syscall.ENOTTY
	}
	s := &consoleSession{c: t.c, raw: t.c.Raw(), keys: in != nil && t.IsTerminal(in)}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	if s.keys {
		s.claim = t.c.Claim()
	}
	return s, nil
}

// consoleSession is a session of the terminal on the console. The page
// has no job control, so a session never stops.
type consoleSession struct {
	c *console.Console
	// raw is the mode that the session found, which Close gives back.
	raw bool
	// keys is true when the session reads the keys of the console.
	keys bool
	// pending holds keys that a read took while a resize ended the wait.
	pending []byte
	// hungup is true after the end of the input.
	hungup bool
	// ctx ends at Close, and so ends a read that still waits.
	ctx    context.Context
	cancel context.CancelFunc
	// claim holds the input of the console while the session reads its
	// keys, or is nil.
	claim *console.Claim
}

// Next waits for the keys or a resize of the console.
func (s *consoleSession) Next(ctx context.Context) (applet.Event, error) {
	if s.hungup {
		return applet.Event{Kind: applet.EventHangup}, nil
	}
	if len(s.pending) > 0 {
		in := s.pending
		s.pending = nil
		return applet.Event{Kind: applet.EventInput, Input: in}, nil
	}
	if !s.keys {
		select {
		case <-s.c.Resized():
			return s.resize(), nil
		case <-ctx.Done():
			return applet.Event{}, ctx.Err()
		}
	}
	rctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(s.ctx, cancel)
	defer stop()
	type result struct {
		b   []byte
		err error
	}
	done := make(chan result, 1)
	go func() {
		b := make([]byte, 4096)
		n, err := s.claim.Read(rctx, b)
		done <- result{b[:n], err}
	}()
	select {
	case r := <-done:
		cancel()
		// When the read ended before this select started, a resize can
		// wait beside the keys, and select picks one of the two at random.
		// Give the resize first, and the keys at the next call. The resize
		// gives the size of now, so it does no harm when it came after
		// the keys.
		if len(r.b) > 0 {
			select {
			case <-s.c.Resized():
				s.pending = r.b
				return s.resize(), nil
			default:
			}
		}
		return s.read(ctx, r.b, r.err)
	case <-s.c.Resized():
		cancel()
		if r := <-done; len(r.b) > 0 {
			s.pending = r.b
		}
		return s.resize(), nil
	case <-ctx.Done():
		cancel()
		if r := <-done; len(r.b) > 0 {
			s.pending = r.b
		}
		return applet.Event{}, ctx.Err()
	}
}

// read returns the event of a read of the console that gave b and err.
func (s *consoleSession) read(ctx context.Context, b []byte, err error) (applet.Event, error) {
	switch {
	case len(b) > 0:
		return applet.Event{Kind: applet.EventInput, Input: b}, nil
	case ctx.Err() != nil:
		return applet.Event{}, ctx.Err()
	case err == nil, errors.Is(err, io.EOF):
		s.hungup = true
		return applet.Event{Kind: applet.EventHangup}, nil
	}
	return applet.Event{}, err
}

// resize returns the event of a change of the size of the console.
func (s *consoleSession) resize() applet.Event {
	cols, rows := s.c.Size()
	return applet.Event{Kind: applet.EventResize, Size: applet.WinSize{Cols: uint16(min(cols, 0xffff)), Rows: uint16(min(rows, 0xffff))}}
}

// SetMode puts the console in raw mode, unless m keeps the lines.
func (s *consoleSession) SetMode(m applet.Mode) error {
	return s.c.SetRaw(!m.Lines) //nolint:wrapcheck // the console gives no error of its own
}

// Close gives the console back the mode that the session found, ends a
// read that waits, and gives the input back to the shell.
func (s *consoleSession) Close() error {
	s.cancel()
	if s.claim != nil {
		s.claim.Release()
	}
	return s.c.SetRaw(s.raw) //nolint:wrapcheck // the console gives no error of its own
}
