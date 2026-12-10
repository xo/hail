package applet

import (
	"context"
	"errors"
	"fmt"
	"syscall"
	"time"
)

// This file holds the session of the terminal of a full-screen applet,
// such as top, watch, more, less and hail nano (W128, D58). The applet
// waits for its keys and for the changes of its terminal in one loop, with
// [Session.Next], and never calls os, os/signal or time itself. The part
// Terms of the host opens the session: the files session_*.go hold the
// sessions of the systems, and applettest holds the session of a test.

// EventKind is the kind of an [Event].
type EventKind int

// The kinds of events of a session.
const (
	// EventInput gives the bytes of one read of the terminal.
	EventInput EventKind = iota + 1
	// EventTimeout says that the wait of Next passed with no other
	// event.
	EventTimeout
	// EventResize gives the new size of the window.
	EventResize
	// EventStop says that the applet is to stop, after Ctrl-Z or SIGTSTP.
	// The applet leaves its screen and calls Next again, which stops it
	// and returns EventResume when it goes on.
	EventStop
	// EventResume says that the applet goes on after a stop. The session
	// set the mode of the applet again, and the applet draws its whole
	// screen again.
	EventResume
	// EventHangup says that the terminal hung up: SIGHUP, the end of the
	// file, or EIO on a read. Every call of Next after it returns
	// EventHangup again.
	EventHangup
)

// String returns the name of the kind k.
func (k EventKind) String() string {
	switch k {
	case EventInput:
		return "input"
	case EventTimeout:
		return "timeout"
	case EventResize:
		return "resize"
	case EventStop:
		return "stop"
	case EventResume:
		return "resume"
	case EventHangup:
		return "hangup"
	}
	return fmt.Sprintf("EventKind(%d)", int(k))
}

// Event is one event of a session of the terminal.
type Event struct {
	// Kind is the kind of the event.
	Kind EventKind
	// Input holds the bytes of an EventInput. They stay valid until the
	// next call of Next.
	Input []byte
	// Size is the size of the window of an EventResize.
	Size WinSize
}

// Mode is the mode of a terminal that a session asks for. It names what
// the applet wants, and not the bits of a system, so that one applet runs
// on every system. A field that is true keeps that part of the mode that
// the session found, and a field that is false turns it off. The session
// never turns on a part that was off. The zero Mode is the raw mode of a
// full-screen program: no echo, a key at a time, no signals and no flow
// control from the keys, and a newline that the terminal writes as it is.
type Mode struct {
	// Echo keeps the echo of the keys.
	Echo bool
	// Lines keeps the reads of a whole line at a time, which the terminal
	// edits.
	Lines bool
	// Signals keeps the signals of Ctrl-C, Ctrl-\ and Ctrl-Z: SIGINT,
	// SIGQUIT and SIGTSTP. Without it the applet reads them as keys.
	Signals bool
	// Suspend makes the key of a stop of the terminal, Ctrl-Z, stop the
	// applet when Signals is false: the session takes the key out of the
	// input and gives EventStop, as for SIGTSTP.
	Suspend bool
	// Newline keeps the output of a newline as CR LF. Without it, the
	// applet writes CR LF itself.
	Newline bool
	// Flow keeps the flow control of Ctrl-S and Ctrl-Q, which stop and
	// start the output (IXON). Without it the applet reads them as keys.
	// The console of Windows has no such flow control, so Flow changes
	// nothing there.
	Flow bool
}

// EscapeWait is how long an applet waits for the byte after an Escape
// before it takes the Escape as a key of its own, and not as the start of
// the sequence of a key such as an arrow.
const EscapeWait = 40 * time.Millisecond

// Gate holds an applet that runs in the process of the shell when its job
// stops, and lets it go on when the job goes on (W83). hail stops an applet
// at its next read, write, sleep or wait for an event, because no
// goroutine can be stopped from outside. The gate is nil for an applet
// that runs as a whole process, which the system stops itself.
type Gate interface {
	// Stopped returns a channel that closes when the job of the applet
	// stops.
	Stopped() <-chan struct{}
	// Wait waits while the job of the applet is stopped, until the job
	// goes on or ctx ends. It returns the error of ctx when ctx ends
	// first.
	Wait(ctx context.Context) error
	// Stop stops the job of the applet, as Ctrl-Z stops it.
	Stop()
}

// SessionOptions holds what a session needs from the invocation.
type SessionOptions struct {
	// Gate holds the applet at a stop of its job in the shell. When it is
	// nil, the session catches SIGTSTP itself, gives the terminal back its
	// mode, and stops its process.
	Gate Gate
	// Cancel ends the context of an applet that runs as a whole process,
	// or is nil. When it is not nil, the session catches SIGINT, SIGQUIT
	// and SIGTERM, and ends the context with the signal as the cause. It
	// also catches SIGHUP, which it gives as EventHangup.
	Cancel context.CancelCauseFunc
}

// TerminalSession is the session of one terminal, as the part Terms of the
// host gives it. [Session] wraps it for the applet.
type TerminalSession interface {
	// Next waits for the next event of the terminal, until ctx ends. It
	// returns the error of ctx when ctx ends first, and another error
	// when a read fails with an error that is not a hang up.
	Next(ctx context.Context) (Event, error)
	// SetMode puts the terminal in the mode m. The session gives the
	// terminal back the mode that it found at a stop and at Close, and
	// sets m again when the applet goes on.
	SetMode(m Mode) error
	// Close gives the terminal back the mode that the session found, and
	// ends the session.
	Close() error
}

// SessionOpener is an optional method of [Terminals]. OpenSession opens a
// session on the terminal of the files in and out. The session reads the
// keys from in, which can be nil for a session that reads no keys, and
// finds the size of the window on out. A session fails with ENOTTY when
// neither file is a terminal.
type SessionOpener interface {
	OpenSession(in, out any, opts SessionOptions) (TerminalSession, error)
}

// Session is a session of the terminal of an applet (W128). It gives the
// keys, the resizes, the stops, the resumes and the hang up of the
// terminal as events of one loop, and keeps the mode of the terminal: it
// gives the terminal back the mode that it found at a stop and at Close.
type Session struct {
	ts    TerminalSession
	terms Terminals
	in    any
	out   any
	clock Clock
	// stopping is true after EventStop. The next Next stops the applet,
	// and no time of Next ends that stop.
	stopping bool
}

// errTimeout is the cause of the end of the wait of Next.
var errTimeout = errors.New("the wait for an event passed")

// OpenSession opens a session on the terminal of the files in and out,
// such as inv.Stdin and inv.Stdout, or a file that the applet opened, such
// as /dev/tty. The applet reads its keys from in, which can be nil, and
// finds the size of the window on out. It fails with ENOTTY when neither
// file is a terminal, and with an error that wraps errors.ErrUnsupported
// on a system without terminals, such as WASI and the browser.
func (inv *Invocation) OpenSession(in, out any) (*Session, error) {
	t := inv.Host.Terms
	if t == nil {
		return nil, fmt.Errorf("terminal session: %w", syscall.ENOTTY)
	}
	o, ok := t.(SessionOpener)
	if !ok {
		return nil, fmt.Errorf("terminal session: %w", unsupported)
	}
	ts, err := o.OpenSession(in, out, SessionOptions{Gate: inv.Gate, Cancel: inv.cancel})
	if err != nil {
		return nil, err
	}
	return &Session{ts: ts, terms: t, in: in, out: out, clock: inv.Host.clock()}, nil
}

// Next waits for the next event of the terminal, for at most d on the
// clock of the invocation. A negative d waits without a limit. When d
// passes first, Next returns an event of the kind EventTimeout. When ctx
// ends first, it returns the error of ctx, and context.Cause gives the
// signal that ended it.
func (s *Session) Next(ctx context.Context, d time.Duration) (Event, error) {
	if d < 0 || s.stopping {
		ev, err := s.ts.Next(ctx)
		s.stopping = err == nil && ev.Kind == EventStop
		return ev, err
	}
	wctx, cancel := context.WithCancelCause(ctx)
	timer := Go(func() {
		if s.clock.Sleep(wctx, d) == nil {
			cancel(errTimeout)
		}
	})
	ev, err := s.ts.Next(wctx)
	cancel(nil)
	if perr := timer.Wait(); perr != nil {
		panic(perr)
	}
	if err != nil && ctx.Err() == nil && errors.Is(context.Cause(wctx), errTimeout) {
		return Event{Kind: EventTimeout}, nil
	}
	s.stopping = err == nil && ev.Kind == EventStop
	return ev, err
}

// SetMode puts the terminal in the mode m.
func (s *Session) SetMode(m Mode) error {
	return s.ts.SetMode(m)
}

// Size returns the size of the window of the terminal: that of out when it
// is a terminal, and otherwise that of in.
func (s *Session) Size() (WinSize, error) {
	if s.out != nil {
		if ws, err := s.terms.Size(s.out); err == nil {
			return ws, nil
		}
	}
	if s.in != nil {
		return s.terms.Size(s.in)
	}
	return WinSize{}, syscall.ENOTTY
}

// Close gives the terminal back the mode that the session found, and ends
// the session. It is safe to call more than once.
func (s *Session) Close() error {
	return s.ts.Close()
}
