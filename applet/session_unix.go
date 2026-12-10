//go:build (linux && !wasip2) || darwin || freebsd || netbsd || openbsd || dragonfly

package applet

// This file holds the session of the terminal on Linux, macOS and the BSD
// systems (W128). The session waits in poll for its terminal and for a
// pipe that wakes it, so that the end of the context, a signal and a stop
// of the job end a wait at once, and no read stays blocked after the
// applet ends.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"slices"
	"sync"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/xo/hail/internal/sigdie"
)

// OpenSession opens a session on the terminal of the files in and out. The
// mode that the session keeps is that of in, or of out when in is not a
// terminal. A file in without a descriptor of the system gives no keys.
func (systemTerminals) OpenSession(in, out any, opts SessionOptions) (TerminalSession, error) {
	s := &unixSession{opts: opts, inFd: -1, termFd: -1, outFd: -1}
	if in != nil {
		if fd, ok := descriptor(in); ok {
			s.inFd = fd
		}
	}
	if out != nil {
		if fd, ok := descriptor(out); ok {
			s.outFd = fd
		}
	}
	for _, fd := range []int{s.inFd, s.outFd} {
		if fd < 0 {
			continue
		}
		if t, err := unix.IoctlGetTermios(fd, reqGetMode); err == nil {
			s.termFd, s.orig = fd, *t
			break
		}
	}
	if s.termFd < 0 {
		return nil, fmt.Errorf("terminal session: %w", syscall.ENOTTY)
	}
	if s.outFd < 0 {
		s.outFd = s.termFd
	}
	if err := s.openWaker(); err != nil {
		return nil, fmt.Errorf("terminal session: %w", err)
	}
	s.done = make(chan struct{})
	s.rearm = make(chan struct{}, 1)
	s.sigs = make(chan os.Signal, 16)
	signal.Notify(s.sigs, syscall.SIGWINCH, syscall.SIGCONT)
	if opts.Cancel != nil {
		signal.Notify(s.sigs, syscall.SIGINT, syscall.SIGQUIT, syscall.SIGTERM, syscall.SIGHUP)
	}
	if opts.Gate == nil {
		s.tstp = make(chan os.Signal, 4)
		signal.Notify(s.tstp, syscall.SIGTSTP)
	}
	s.watcher = Go(s.watch)
	return s, nil
}

// unixSession is a session of a terminal of Unix.
type unixSession struct {
	opts SessionOptions
	// inFd is the descriptor of the keys, or -1. termFd is the terminal
	// whose mode the session keeps, and outFd the terminal of the size
	// of the window.
	inFd, termFd, outFd int
	// orig is the mode that the session found.
	orig unix.Termios
	// wakeR and wakeW are the ends of the pipe that wakes a wait.
	wakeR, wakeW int
	// sigs gets the signals that the session catches, and tstp SIGTSTP,
	// which a stop stops catching while it stops the process.
	sigs, tstp chan os.Signal
	// done closes at Close, and rearm tells the watcher to wait for the
	// next stop of the gate.
	done    chan struct{}
	rearm   chan struct{}
	watcher *Task
	buf     [512]byte

	mu sync.Mutex
	// mode is the mode that the applet asked for, or nil.
	mode *Mode
	// queue holds the events that the watcher found.
	queue []Event
	// stopping is true after EventStop: the next Next stops the applet.
	// byKey is true when the key of a stop asked for it. suspending is
	// true while the applet is stopped, so that the stop makes no second
	// EventStop.
	stopping, byKey, suspending bool
	// skipCont counts the SIGCONT that end a stop of the session itself.
	skipCont int
	// rest holds the input after the key of a stop.
	rest   []byte
	hungup bool
	closed bool
}

// eventCont is the kind of an event of the queue for SIGCONT. Next sets
// the mode again and gives EventResume.
const eventCont EventKind = -1

// openWaker opens the pipe that wakes a wait. macOS has no pipe2, so the
// flags come after the pipe, under syscall.ForkLock, so that no child
// starts in between with a copy of the pipe.
func (s *unixSession) openWaker() error {
	var p [2]int
	syscall.ForkLock.RLock()
	err := unix.Pipe(p[:])
	if err == nil {
		unix.CloseOnExec(p[0])
		unix.CloseOnExec(p[1])
	}
	syscall.ForkLock.RUnlock()
	if err != nil {
		return err
	}
	for _, fd := range p {
		if err := unix.SetNonblock(fd, true); err != nil {
			_ = unix.Close(p[0])
			_ = unix.Close(p[1])
			return err
		}
	}
	s.wakeR, s.wakeW = p[0], p[1]
	return nil
}

// wake ends a wait of Next.
func (s *unixSession) wake() {
	_, _ = unix.Write(s.wakeW, []byte{0})
}

// watch turns the signals and the stops of the gate into events, until
// Close.
func (s *unixSession) watch() {
	gate := s.opts.Gate
	armed := gate != nil
	for {
		var stopped <-chan struct{}
		if armed {
			stopped = gate.Stopped()
		}
		select {
		case <-s.done:
			return
		case <-s.rearm:
			armed = gate != nil
		case <-stopped:
			armed = false
			// A gate that went on already, as after a stop that the
			// session made itself, makes no stop.
			select {
			case <-gate.Stopped():
				s.push(Event{Kind: EventStop})
			default:
			}
		case <-s.tstp:
			s.push(Event{Kind: EventStop})
		case sig := <-s.sigs:
			s.signal(sig)
		}
		s.wake()
	}
}

// signal acts on the signal sig that the session caught.
func (s *unixSession) signal(sig os.Signal) {
	switch sig {
	case syscall.SIGWINCH:
		if ws, err := s.size(); err == nil {
			s.push(Event{Kind: EventResize, Size: ws})
		}
	case syscall.SIGCONT:
		s.mu.Lock()
		skip := s.skipCont > 0
		if skip {
			s.skipCont--
		}
		s.mu.Unlock()
		if !skip {
			s.push(Event{Kind: eventCont})
		}
	case syscall.SIGHUP:
		s.mu.Lock()
		s.hungup = true
		s.mu.Unlock()
	case syscall.SIGINT, syscall.SIGQUIT, syscall.SIGTERM:
		if n, ok := sig.(syscall.Signal); ok && s.opts.Cancel != nil {
			s.opts.Cancel(&SignalCause{Signal: n})
		}
	}
}

// push adds the event ev to the queue. A resize takes the place of one
// that waits, and a stop that waits or runs takes no second one.
func (s *unixSession) push(ev Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch ev.Kind {
	case EventResize:
		if i := slices.IndexFunc(s.queue, func(e Event) bool { return e.Kind == EventResize }); i >= 0 {
			s.queue[i] = ev
			return
		}
	case EventStop:
		if s.stopping || s.suspending || slices.ContainsFunc(s.queue, func(e Event) bool { return e.Kind == EventStop }) {
			return
		}
	}
	s.queue = append(s.queue, ev)
}

// size returns the size of the window of the terminal.
func (s *unixSession) size() (WinSize, error) {
	w, err := unix.IoctlGetWinsize(s.outFd, unix.TIOCGWINSZ)
	if err != nil {
		w, err = unix.IoctlGetWinsize(s.termFd, unix.TIOCGWINSZ)
	}
	if err != nil {
		return WinSize{}, err
	}
	return WinSize{Rows: w.Row, Cols: w.Col, XPixel: w.Xpixel, YPixel: w.Ypixel}, nil
}

// Next waits for the next event of the terminal.
func (s *unixSession) Next(ctx context.Context) (Event, error) {
	for {
		ev, ok, err := s.pending(ctx)
		if ok || err != nil {
			return ev, err
		}
		if err := ctx.Err(); err != nil {
			return Event{}, err
		}
		stop := context.AfterFunc(ctx, s.wake)
		readable, err := s.wait()
		stop()
		if err != nil {
			return Event{}, err
		}
		if !readable {
			continue
		}
		n, err := unix.Read(s.inFd, s.buf[:])
		switch {
		case n > 0:
			if ev, ok := s.input(s.buf[:n]); ok {
				return ev, nil
			}
		case err == nil, errors.Is(err, syscall.EIO):
			// The end of the file, or EIO, is a terminal that hung up.
			s.mu.Lock()
			s.hungup = true
			s.mu.Unlock()
		case errors.Is(err, syscall.EAGAIN), errors.Is(err, syscall.EINTR):
		default:
			return Event{}, fmt.Errorf("reading the terminal: %w", err)
		}
	}
}

// pending returns the event that waits, if one does: the stop that
// EventStop announced, an event of the queue, the input after the key of a
// stop, or the hang up.
func (s *unixSession) pending(ctx context.Context) (Event, bool, error) {
	s.mu.Lock()
	if s.stopping {
		s.stopping, s.suspending = false, true
		byKey := s.byKey
		s.byKey = false
		s.mu.Unlock()
		err := s.suspend(ctx, byKey)
		s.mu.Lock()
		s.suspending = false
		s.mu.Unlock()
		if err != nil {
			return Event{}, false, err
		}
		return Event{Kind: EventResume}, true, nil
	}
	if len(s.queue) > 0 {
		ev := s.queue[0]
		s.queue = s.queue[1:]
		switch ev.Kind {
		case EventStop:
			s.stopping = true
		case eventCont:
			// The process went on after a stop that the session did not
			// make, such as kill -STOP. The shell can have changed the
			// mode meanwhile.
			s.mu.Unlock()
			s.applyMode()
			return Event{Kind: EventResume}, true, nil
		}
		s.mu.Unlock()
		return ev, true, nil
	}
	if len(s.rest) > 0 {
		ev := Event{Kind: EventInput, Input: s.rest}
		s.rest = nil
		s.mu.Unlock()
		return ev, true, nil
	}
	hungup := s.hungup
	s.mu.Unlock()
	if hungup {
		return Event{Kind: EventHangup}, true, nil
	}
	return Event{}, false, nil
}

// input returns the input b as an event. With the mode Suspend, the key of
// a stop of the terminal becomes EventStop, and the input after it waits
// for the resume.
func (s *unixSession) input(b []byte) (Event, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.mode
	key := s.orig.Cc[unix.VSUSP]
	if m == nil || m.Signals || !m.Suspend || key == 0 || key == 0xff {
		return Event{Kind: EventInput, Input: b}, true
	}
	i := slices.Index(b, key)
	if i < 0 {
		return Event{Kind: EventInput, Input: b}, true
	}
	s.rest = append([]byte(nil), b[i+1:]...)
	s.byKey = true
	s.queue = append(s.queue, Event{Kind: EventStop})
	if i == 0 {
		return Event{}, false
	}
	return Event{Kind: EventInput, Input: b[:i]}, true
}

// wait waits until the keys can be read, or until the pipe wakes it. It
// reports whether the keys can be read.
func (s *unixSession) wait() (bool, error) {
	fds := []unix.PollFd{{Fd: int32(s.wakeR), Events: unix.POLLIN}}
	if s.inFd >= 0 {
		fds = append(fds, unix.PollFd{Fd: int32(s.inFd), Events: unix.POLLIN})
	}
	for {
		_, err := unix.Poll(fds, -1)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if err != nil {
			return false, fmt.Errorf("waiting for the terminal: %w", err)
		}
		break
	}
	if fds[0].Revents != 0 {
		var b [64]byte
		for {
			if n, _ := unix.Read(s.wakeR, b[:]); n <= 0 {
				break
			}
		}
	}
	return len(fds) > 1 && fds[1].Revents != 0, nil
}

// suspend gives the terminal back its mode, stops the applet, and sets the
// mode again when the applet goes on. In the shell, the gate of the job
// holds the applet. In a whole process, or in a shell without job control,
// the session sends SIGTSTP to the process with its default action, as
// less does: to the process group when the key of a stop asked for the
// stop, since the terminal sent no signal then, and to the process alone
// when it caught SIGTSTP from the terminal, which sent it to the whole
// group.
func (s *unixSession) suspend(ctx context.Context, byKey bool) error {
	s.restoreMode()
	if g := s.opts.Gate; g != nil {
		if byKey {
			g.Stop()
		}
		err := g.Wait(ctx)
		select {
		case s.rearm <- struct{}{}:
		default:
		}
		s.wake()
		if err != nil {
			return err
		}
	} else {
		s.mu.Lock()
		s.skipCont++
		s.mu.Unlock()
		signal.Stop(s.tstp)
		sigdie.Default(int(syscall.SIGTSTP))
		pid := unix.Getpid()
		if byKey {
			pid = 0
		}
		_ = unix.Kill(pid, syscall.SIGTSTP)
		// The process stops here, and goes on at SIGCONT.
		signal.Notify(s.tstp, syscall.SIGTSTP)
	}
	s.applyMode()
	return nil
}

// SetMode puts the terminal in the mode m.
func (s *unixSession) SetMode(m Mode) error {
	s.mu.Lock()
	s.mode = &m
	s.mu.Unlock()
	return s.applyMode()
}

// applyMode sets the mode that the applet asked for, if it asked for one.
func (s *unixSession) applyMode() error {
	s.mu.Lock()
	m := s.mode
	s.mu.Unlock()
	if m == nil {
		return nil
	}
	t := rawMode(s.orig, *m)
	if err := unix.IoctlSetTermios(s.termFd, reqSetMode, &t); err != nil {
		return fmt.Errorf("setting the mode of the terminal: %w", err)
	}
	return nil
}

// restoreMode gives the terminal back the mode that the session found,
// when the applet changed it.
func (s *unixSession) restoreMode() {
	s.mu.Lock()
	changed := s.mode != nil
	s.mu.Unlock()
	if changed {
		t := s.orig
		_ = unix.IoctlSetTermios(s.termFd, reqSetMode, &t)
	}
}

// rawMode returns the mode t with the parts that m does not keep turned
// off. A part that t has off stays off.
func rawMode(t unix.Termios, m Mode) unix.Termios {
	if !m.Echo {
		t.Lflag &^= unix.ECHO | unix.ECHONL
	}
	if !m.Lines {
		t.Lflag &^= unix.ICANON
		t.Cc[unix.VMIN] = 1
		t.Cc[unix.VTIME] = 0
	}
	if !m.Signals {
		t.Lflag &^= unix.ISIG
	}
	if !m.Flow {
		t.Iflag &^= unix.IXON
	}
	if !m.Newline {
		t.Oflag &^= unix.ONLCR
	}
	return t
}

// Close gives the terminal back its mode, and ends the session.
func (s *unixSession) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.mu.Unlock()
	signal.Stop(s.sigs)
	if s.tstp != nil {
		signal.Stop(s.tstp)
	}
	close(s.done)
	err := s.watcher.Wait()
	s.restoreMode()
	_ = unix.Close(s.wakeR)
	_ = unix.Close(s.wakeW)
	return err
}
