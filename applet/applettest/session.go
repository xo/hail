package applettest

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
)

// This file holds the session of the terminal of a test (W128). A test
// drives it through a [Console], or through the terminal of a case, whose
// reads give the keys of the case and then the end of the file.

// The bits and the places in the settings of a terminal of Linux, which
// [TerminalMode] holds.
const (
	lflagISIG   = 0o1
	lflagICANON = 0o2
	lflagECHO   = 0o10
	lflagECHONL = 0o100
	oflagONLCR  = 0o4
	ccVTIME     = 5
	ccVMIN      = 6
	ccVSUSP     = 10
)

// rawTermios returns the settings t with the parts that m does not keep
// turned off, as the session of Linux sets them.
func rawTermios(t applet.Termios, m applet.Mode) applet.Termios {
	if !m.Echo {
		t.Lflag &^= lflagECHO | lflagECHONL
	}
	if !m.Lines {
		t.Lflag &^= lflagICANON
		t.Cc[ccVMIN] = 1
		t.Cc[ccVTIME] = 0
	}
	if !m.Signals {
		t.Lflag &^= lflagISIG
	}
	if !m.Newline {
		t.Oflag &^= oflagONLCR
	}
	return t
}

// OpenSession opens a session of a test on the terminal t. When in or out
// is a [Console], the session takes its keys and its events from it.
// Otherwise it reads the keys from in: a read of the terminal of a case
// gives one key, and then the end of the file, which the session gives as
// EventHangup. A session with neither waits only for its context and for
// the time of Next.
func (t *Terms) OpenSession(in, out any, opts applet.SessionOptions) (applet.TerminalSession, error) {
	inTerm := in != nil && t.IsTerminal(in)
	if !inTerm && (out == nil || !t.IsTerminal(out)) {
		return nil, fmt.Errorf("terminal session: %w", syscall.ENOTTY)
	}
	t.mu.Lock()
	orig := t.Mode
	t.mu.Unlock()
	s := &memSession{terms: t, orig: orig, opts: opts}
	switch c, ok := in.(*Console); {
	case ok:
		s.console = c
	case in != nil:
		s.reader, _ = in.(io.Reader)
		if c, ok := out.(*Console); ok {
			s.console = c
		}
	default:
		if c, ok := out.(*Console); ok {
			s.console = c
			s.noKeys = true
		}
	}
	if s.console != nil {
		s.console.attach(s)
	}
	return s, nil
}

// memSession is a session of a test.
type memSession struct {
	terms   *Terms
	orig    applet.Termios
	opts    applet.SessionOptions
	console *Console
	// reader gives the keys when no console does. noKeys says that the
	// console gives no keys, as for a session with no input.
	reader io.Reader
	noKeys bool
	// reads gets the result of a read of reader that can block, which a
	// goroutine of the test makes.
	reads chan readResult
	buf   [512]byte

	mode     *applet.Mode
	stopping bool
	rest     []byte
	queue    []applet.Event
	hungup   bool
	closed   bool
}

// readResult is the result of one read.
type readResult struct {
	b   []byte
	err error
}

// Next waits for the next event.
func (s *memSession) Next(ctx context.Context) (applet.Event, error) {
	for {
		if s.stopping {
			s.stopping = false
			if err := s.suspend(ctx); err != nil {
				return applet.Event{}, err
			}
			return applet.Event{Kind: applet.EventResume}, nil
		}
		if c := s.console; c != nil {
			s.queue = append(s.queue, c.takeEvents()...)
		}
		if len(s.queue) > 0 {
			ev := s.queue[0]
			s.queue = s.queue[1:]
			if ev.Kind == applet.EventStop {
				s.stopping = true
			}
			return ev, nil
		}
		if len(s.rest) > 0 {
			ev := applet.Event{Kind: applet.EventInput, Input: s.rest}
			s.rest = nil
			return ev, nil
		}
		if s.hungup {
			return applet.Event{Kind: applet.EventHangup}, nil
		}
		if err := ctx.Err(); err != nil {
			return applet.Event{}, err
		}
		b, err := s.read(ctx)
		switch {
		case len(b) > 0:
			if ev, ok := s.input(b); ok {
				return ev, nil
			}
		case errors.Is(err, errWoken):
		case err == nil, errors.Is(err, io.EOF), errors.Is(err, syscall.EIO):
			s.hungup = true
		case ctx.Err() != nil:
			return applet.Event{}, ctx.Err()
		default:
			return applet.Event{}, err
		}
	}
}

// errWoken is the error of a read that the console ended for an event.
var errWoken = errors.New("woken")

// read reads the next keys, until ctx ends.
func (s *memSession) read(ctx context.Context) ([]byte, error) {
	if c := s.console; c != nil && s.reader == nil {
		return c.readKeys(ctx, s.noKeys)
	}
	var woken <-chan struct{}
	if c := s.console; c != nil {
		woken = c.woken()
	}
	if s.reader == nil {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-woken:
			return nil, errWoken
		}
	}
	switch s.reader.(type) {
	case *ttyFile, *strings.Reader, *bytes.Reader, *bytes.Buffer:
		// A read of these never waits.
		n, err := s.reader.Read(s.buf[:])
		return s.buf[:n], err
	}
	if s.reads == nil {
		s.reads = make(chan readResult, 1)
		r := s.reader
		go func() {
			buf := make([]byte, 512)
			n, err := r.Read(buf)
			s.reads <- readResult{b: buf[:n], err: err}
		}()
	}
	select {
	case res := <-s.reads:
		s.reads = nil
		return res.b, res.err
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-woken:
		return nil, errWoken
	}
}

// input returns the input b as an event, and makes the key of a stop
// EventStop when the mode asks for it.
func (s *memSession) input(b []byte) (applet.Event, bool) {
	m := s.mode
	key := s.orig.Cc[ccVSUSP]
	if m == nil || m.Signals || !m.Suspend || key == 0 {
		return applet.Event{Kind: applet.EventInput, Input: b}, true
	}
	i := slices.Index(b, key)
	if i < 0 {
		return applet.Event{Kind: applet.EventInput, Input: b}, true
	}
	s.rest = append([]byte(nil), b[i+1:]...)
	s.queue = append(s.queue, applet.Event{Kind: applet.EventStop})
	if i == 0 {
		return applet.Event{}, false
	}
	return applet.Event{Kind: applet.EventInput, Input: b[:i]}, true
}

// suspend gives the terminal back its mode, waits while the console holds
// the applet stopped, and sets the mode again. Without a console, the
// applet goes on at once.
func (s *memSession) suspend(ctx context.Context) error {
	s.restore()
	if c := s.console; c != nil {
		if err := c.hold(ctx); err != nil {
			return err
		}
	}
	if s.mode != nil {
		return s.SetMode(*s.mode)
	}
	return nil
}

// SetMode puts the terminal in the mode m.
func (s *memSession) SetMode(m applet.Mode) error {
	s.mode = &m
	s.terms.mu.Lock()
	s.terms.Mode = rawTermios(s.orig, m)
	s.terms.mu.Unlock()
	if c := s.console; c != nil {
		c.setMode(&m)
	}
	return nil
}

// restore gives the terminal back the mode that the session found.
func (s *memSession) restore() {
	if s.mode == nil {
		return
	}
	s.terms.mu.Lock()
	s.terms.Mode = s.orig
	s.terms.mu.Unlock()
	if c := s.console; c != nil {
		c.setMode(nil)
	}
}

// Close gives the terminal back its mode.
func (s *memSession) Close() error {
	if s.closed {
		return nil
	}
	s.closed = true
	s.restore()
	if c := s.console; c != nil {
		c.detach(s)
	}
	return nil
}

// Console is a terminal in memory that a test drives (W128). It is the
// standard input, output or error of an invocation, and its [Terms] are
// the part Terms of the host. Type gives keys, Resize changes the size of
// the window, Stop and Continue stop the applet and let it go on, as
// Ctrl-Z and fg do, and Hangup hangs up. Each wait of a test has a bound.
type Console struct {
	// Terms is the part Terms of the host, whose terminal is the console.
	Terms *Terms

	mu      sync.Mutex
	out     bytes.Buffer
	keys    []string
	events  []applet.Event
	mode    *applet.Mode
	session *memSession
	// stopped is true while the session holds the applet stopped, and
	// cont is true after Continue.
	stopped, cont bool
	hungup        bool
	// waiting is true while the session waits for a key or an event. A
	// change that the test makes sets it to false.
	waiting bool
	// changed closes at each change, and a new one takes its place.
	changed chan struct{}
}

// NewConsole returns a console with a window of the size ws, in the mode
// [TerminalMode].
func NewConsole(ws applet.WinSize) *Console {
	c := &Console{changed: make(chan struct{})}
	c.Terms = NewTerms(ws, c)
	return c
}

// signal tells each wait that the console changed. The caller holds mu.
func (c *Console) signal() {
	close(c.changed)
	c.changed = make(chan struct{})
}

// woken returns the channel that closes at the next change.
func (c *Console) woken() <-chan struct{} {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.changed
}

// Read gives the next key that Type gave, for an applet that reads the
// console without a session. It waits for a key, and gives the end of the
// file after Hangup.
func (c *Console) Read(p []byte) (int, error) {
	for {
		c.mu.Lock()
		if len(c.keys) > 0 {
			n := copy(p, c.keys[0])
			if c.keys[0] = c.keys[0][n:]; c.keys[0] == "" {
				c.keys = c.keys[1:]
			}
			c.mu.Unlock()
			return n, nil
		}
		if c.hungup {
			c.mu.Unlock()
			return 0, io.EOF
		}
		ch := c.changed
		c.mu.Unlock()
		<-ch
	}
}

// Write adds p to the output, or fails with EIO after Hangup.
func (c *Console) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.hungup {
		return 0, syscall.EIO
	}
	n, err := c.out.Write(p)
	c.signal()
	return n, err
}

// Type gives keys. Each key comes whole in one read, as one write to a
// pseudo-terminal does.
func (c *Console) Type(keys ...string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, k := range keys {
		if k != "" {
			c.keys = append(c.keys, k)
		}
	}
	c.waiting = false
	c.signal()
}

// Resize changes the size of the window, and gives the session an event
// of the kind EventResize.
func (c *Console) Resize(ws applet.WinSize) {
	c.Terms.mu.Lock()
	c.Terms.Win = ws
	c.Terms.mu.Unlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events = append(c.events, applet.Event{Kind: applet.EventResize, Size: ws})
	c.waiting = false
	c.signal()
}

// Stop stops the applet, as SIGTSTP from the terminal does: the session
// gives EventStop, and at the next Next gives the terminal back its mode
// and waits for Continue.
func (c *Console) Stop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cont = false
	c.events = append(c.events, applet.Event{Kind: applet.EventStop})
	c.waiting = false
	c.signal()
}

// Continue lets a stopped applet go on, as fg does.
func (c *Console) Continue() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cont = true
	c.waiting = false
	c.signal()
}

// Hangup hangs up the terminal: a read gives the end of the file, a write
// fails with EIO, and the session gives EventHangup.
func (c *Console) Hangup() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.hungup = true
	c.waiting = false
	c.signal()
}

// Output returns what the applet wrote.
func (c *Console) Output() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.out.String()
}

// Mode returns the mode that the session set, and false when the terminal
// has the mode that the session found, as before the session, at a stop
// and after Close.
func (c *Console) Mode() (applet.Mode, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.mode == nil {
		return applet.Mode{}, false
	}
	return *c.mode, true
}

// Opened reports whether a session is open on the console.
func (c *Console) Opened() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.session != nil
}

// WaitOutput waits until the output holds want, for at most d. It fails
// with the output when d passes first.
func (c *Console) WaitOutput(want string, d time.Duration) error {
	return c.waitFor(d, func() bool { return strings.Contains(c.out.String(), want) },
		func() error { return fmt.Errorf("the console does not show %q in %v: %q", want, d, c.out.String()) })
}

// WaitStopped waits until the session holds the applet stopped, with the
// terminal in the mode that the session found, for at most d.
func (c *Console) WaitStopped(d time.Duration) error {
	return c.waitFor(d, func() bool { return c.stopped },
		func() error { return fmt.Errorf("the applet did not stop in %v", d) })
}

// WaitIdle waits until the session waits for a key or an event after the
// last change that the test made, for at most d. The applet then wrote all
// that it writes before its next key.
func (c *Console) WaitIdle(d time.Duration) error {
	return c.waitFor(d, func() bool { return c.waiting },
		func() error { return fmt.Errorf("the applet did not wait for a key in %v", d) })
}

// WaitOpened waits until a session is open on the console, for at most d.
func (c *Console) WaitOpened(d time.Duration) error {
	return c.waitFor(d, func() bool { return c.session != nil },
		func() error { return fmt.Errorf("no session opened in %v", d) })
}

// waitFor waits until ok, which runs under mu, reports true, for at most
// d. It returns the error of fail, which runs under mu, when d passes
// first.
func (c *Console) waitFor(d time.Duration, ok func() bool, fail func() error) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	for {
		c.mu.Lock()
		if ok() {
			c.mu.Unlock()
			return nil
		}
		ch := c.changed
		c.mu.Unlock()
		select {
		case <-ch:
		case <-timer.C:
			c.mu.Lock()
			defer c.mu.Unlock()
			if ok() {
				return nil
			}
			return fail()
		}
	}
}

// attach records the session s.
func (c *Console) attach(s *memSession) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.session = s
	c.signal()
}

// detach forgets the session s.
func (c *Console) detach(s *memSession) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.session == s {
		c.session = nil
	}
	c.signal()
}

// setMode records the mode m of the session, or nil for the mode that the
// session found.
func (c *Console) setMode(m *applet.Mode) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.mode = m
	c.signal()
}

// takeEvents returns the events that wait, and the hang up.
func (c *Console) takeEvents() []applet.Event {
	c.mu.Lock()
	defer c.mu.Unlock()
	evs := c.events
	c.events = nil
	if c.hungup {
		evs = append(evs, applet.Event{Kind: applet.EventHangup})
	}
	return evs
}

// readKeys waits for the next key, an event, a hang up or the end of ctx.
// It returns errWoken for an event, and the end of the file for a hang
// up. With noKeys, it gives no keys and waits only for the rest.
func (c *Console) readKeys(ctx context.Context, noKeys bool) ([]byte, error) {
	for {
		c.mu.Lock()
		switch {
		case len(c.events) > 0:
			c.mu.Unlock()
			return nil, errWoken
		case c.hungup:
			c.mu.Unlock()
			return nil, io.EOF
		case len(c.keys) > 0 && !noKeys:
			k := c.keys[0]
			c.keys = c.keys[1:]
			c.mu.Unlock()
			return []byte(k), nil
		}
		c.waiting = true
		c.signal()
		ch := c.changed
		c.mu.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
		}
		c.mu.Lock()
		c.waiting = false
		c.mu.Unlock()
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
}

// hold marks the applet stopped, and waits for Continue, a hang up or the
// end of ctx.
func (c *Console) hold(ctx context.Context) error {
	c.mu.Lock()
	c.stopped = true
	c.signal()
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.stopped, c.cont = false, false
		c.signal()
		c.mu.Unlock()
	}()
	for {
		c.mu.Lock()
		done := c.cont || c.hungup
		ch := c.changed
		c.mu.Unlock()
		if done {
			return nil
		}
		select {
		case <-ch:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
