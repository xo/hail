//go:build linux && !wasip2

package applet

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// waitBound is the bound of each wait of the tests of the session.
const waitBound = 5 * time.Second

// openPty opens a new pseudo-terminal, and returns its master and its
// slave. A host with no pseudo-terminals skips the test.
func openPty(t *testing.T) (*os.File, *os.File) {
	t.Helper()
	fd, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Skipf("no pseudo-terminal: %v", err)
	}
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		_ = unix.Close(fd)
		t.Skipf("unlocking the pseudo-terminal: %v", err)
	}
	n, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		_ = unix.Close(fd)
		t.Skipf("finding the pseudo-terminal: %v", err)
	}
	master := os.NewFile(uintptr(fd), "/dev/ptmx")
	slave, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		_ = master.Close()
		t.Skipf("opening the slave: %v", err)
	}
	t.Cleanup(func() {
		_ = master.Close()
		_ = slave.Close()
	})
	return master, slave
}

// next calls Next with the time d, and fails the test when Next does not
// return within waitBound.
func next(t *testing.T, s *Session, ctx context.Context, d time.Duration) (Event, error) {
	t.Helper()
	type result struct {
		ev  Event
		err error
	}
	ch := make(chan result, 1)
	go func() {
		ev, err := s.Next(ctx, d)
		ch <- result{ev, err}
	}()
	select {
	case r := <-ch:
		return r.ev, r.err
	case <-time.After(waitBound):
		t.Fatalf("Next did not return in %v", waitBound)
	}
	return Event{}, nil
}

// want calls Next and fails the test unless it returns an event of the
// kind k.
func want(t *testing.T, s *Session, ctx context.Context, d time.Duration, k EventKind) Event {
	t.Helper()
	ev, err := next(t, s, ctx, d)
	if err != nil {
		t.Fatalf("Next: %v, want %v", err, k)
	}
	if ev.Kind != k {
		t.Fatalf("Next = %v %q, want %v", ev.Kind, ev.Input, k)
	}
	return ev
}

// termios returns the settings of the terminal f.
func termios(t *testing.T, f *os.File) unix.Termios {
	t.Helper()
	tm, err := unix.IoctlGetTermios(int(f.Fd()), unix.TCGETS)
	if err != nil {
		t.Fatal(err)
	}
	return *tm
}

// openTestSession opens a session on the slave with the options opts.
func openTestSession(t *testing.T, slave *os.File, gate Gate, cancel context.CancelCauseFunc) *Session {
	t.Helper()
	inv := &Invocation{Host: SystemHost(), Gate: gate, cancel: cancel}
	s, err := inv.OpenSession(slave, slave)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// TestSessionPty drives a session on a pseudo-terminal: the mode, the
// keys, the time of a wait, the end of the context, a resize, a resume,
// the hang up and the mode that Close gives back.
func TestSessionPty(t *testing.T) {
	master, slave := openPty(t)
	orig := termios(t, slave)
	s := openTestSession(t, slave, nil, nil)
	ctx := context.Background()

	if err := s.SetMode(Mode{Signals: true, Newline: true}); err != nil {
		t.Fatal(err)
	}
	tm := termios(t, slave)
	if tm.Lflag&(unix.ICANON|unix.ECHO) != 0 || tm.Lflag&unix.ISIG == 0 || tm.Oflag&unix.ONLCR != orig.Oflag&unix.ONLCR {
		t.Errorf("mode: lflag %#o oflag %#o, from lflag %#o oflag %#o", tm.Lflag, tm.Oflag, orig.Lflag, orig.Oflag)
	}

	if _, err := master.Write([]byte("ab")); err != nil {
		t.Fatal(err)
	}
	if ev := want(t, s, ctx, -1, EventInput); string(ev.Input) != "ab" {
		t.Errorf("input = %q, want %q", ev.Input, "ab")
	}

	// A lone Escape is a key of its own when EscapeWait passes.
	if _, err := master.Write([]byte("\x1b")); err != nil {
		t.Fatal(err)
	}
	want(t, s, ctx, -1, EventInput)
	start := time.Now()
	want(t, s, ctx, EscapeWait, EventTimeout)
	if d := time.Since(start); d < EscapeWait {
		t.Errorf("the wait took %v, less than %v", d, EscapeWait)
	}

	// The end of the context ends a wait at once.
	cctx, cancel := context.WithCancel(ctx)
	time.AfterFunc(20*time.Millisecond, cancel)
	if _, err := next(t, s, cctx, -1); !errors.Is(err, context.Canceled) {
		t.Errorf("Next after the end of the context = %v, want %v", err, context.Canceled)
	}

	// A resize gives its size.
	ws := &unix.Winsize{Row: 33, Col: 99}
	if err := unix.IoctlSetWinsize(int(master.Fd()), unix.TIOCSWINSZ, ws); err != nil {
		t.Fatal(err)
	}
	if err := unix.Kill(unix.Getpid(), unix.SIGWINCH); err != nil {
		t.Fatal(err)
	}
	if ev := want(t, s, ctx, -1, EventResize); ev.Size.Rows != 33 || ev.Size.Cols != 99 {
		t.Errorf("size = %+v, want 33 rows of 99 columns", ev.Size)
	}

	// SIGCONT without a stop of the session sets the mode again.
	other := tm
	other.Lflag |= unix.ICANON
	if err := unix.IoctlSetTermios(int(slave.Fd()), unix.TCSETS, &other); err != nil {
		t.Fatal(err)
	}
	if err := unix.Kill(unix.Getpid(), unix.SIGCONT); err != nil {
		t.Fatal(err)
	}
	want(t, s, ctx, -1, EventResume)
	if tm := termios(t, slave); tm.Lflag&unix.ICANON != 0 {
		t.Error("the resume did not set the mode again")
	}

	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if tm := termios(t, slave); tm.Lflag != orig.Lflag || tm.Oflag != orig.Oflag || tm.Cc != orig.Cc {
		t.Errorf("Close left lflag %#o oflag %#o, want lflag %#o oflag %#o", tm.Lflag, tm.Oflag, orig.Lflag, orig.Oflag)
	}
}

// TestSessionHangup checks that a terminal whose master closes gives
// EventHangup, and again at each call after it.
func TestSessionHangup(t *testing.T) {
	master, slave := openPty(t)
	s := openTestSession(t, slave, nil, nil)
	if err := s.SetMode(Mode{}); err != nil {
		t.Fatal(err)
	}
	_ = master.Close()
	want(t, s, context.Background(), -1, EventHangup)
	want(t, s, context.Background(), -1, EventHangup)
}

// TestSessionSignal checks that SIGINT ends the context of a whole
// process, with the signal as the cause.
func TestSessionSignal(t *testing.T) {
	_, slave := openPty(t)
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	s := openTestSession(t, slave, nil, cancel)
	if err := unix.Kill(unix.Getpid(), unix.SIGINT); err != nil {
		t.Fatal(err)
	}
	if _, err := next(t, s, ctx, -1); err == nil {
		t.Fatal("Next returned no error after SIGINT")
	}
	var sc *SignalCause
	if !errors.As(context.Cause(ctx), &sc) || sc.Signal != syscall.SIGINT {
		t.Errorf("cause = %v, want SIGINT", context.Cause(ctx))
	}
}

// testGate is a gate of a test. Wait records the settings of the terminal
// while the applet is stopped.
type testGate struct {
	t     *testing.T
	slave *os.File

	mu      sync.Mutex
	stopped chan struct{}
	stops   int
	modes   []unix.Termios
}

func newTestGate(t *testing.T, slave *os.File) *testGate {
	return &testGate{t: t, slave: slave, stopped: make(chan struct{})}
}

func (g *testGate) Stopped() <-chan struct{} {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stopped
}

func (g *testGate) Wait(context.Context) error {
	tm := termios(g.t, g.slave)
	g.mu.Lock()
	defer g.mu.Unlock()
	g.modes = append(g.modes, tm)
	select {
	case <-g.stopped:
		g.stopped = make(chan struct{})
	default:
	}
	return nil
}

func (g *testGate) Stop() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.stops++
	select {
	case <-g.stopped:
	default:
		close(g.stopped)
	}
}

// TestSessionGate checks the stops through the gate of a job: the key of
// a stop with the mode Suspend, and a stop of the job. Each stop gives the
// terminal back its mode while the applet is stopped, and sets the mode
// again after it.
func TestSessionGate(t *testing.T) {
	master, slave := openPty(t)
	orig := termios(t, slave)
	g := newTestGate(t, slave)
	s := openTestSession(t, slave, g, nil)
	ctx := context.Background()
	if err := s.SetMode(Mode{Suspend: true}); err != nil {
		t.Fatal(err)
	}
	key := orig.Cc[unix.VSUSP]
	if _, err := master.Write([]byte{'a', key, 'b'}); err != nil {
		t.Fatal(err)
	}
	if ev := want(t, s, ctx, -1, EventInput); string(ev.Input) != "a" {
		t.Errorf("input before the stop = %q, want %q", ev.Input, "a")
	}
	want(t, s, ctx, -1, EventStop)
	// The time of Next does not end the stop.
	want(t, s, ctx, time.Millisecond, EventResume)
	if ev := want(t, s, ctx, -1, EventInput); string(ev.Input) != "b" {
		t.Errorf("input after the stop = %q, want %q", ev.Input, "b")
	}

	g.Stop()
	want(t, s, ctx, -1, EventStop)
	want(t, s, ctx, -1, EventResume)

	g.mu.Lock()
	defer g.mu.Unlock()
	if g.stops != 2 {
		t.Errorf("the gate stopped %d times, want 2", g.stops)
	}
	if len(g.modes) != 2 {
		t.Fatalf("the gate waited %d times, want 2", len(g.modes))
	}
	for i, tm := range g.modes {
		if tm.Lflag != orig.Lflag {
			t.Errorf("stop %d: lflag %#o while stopped, want %#o", i+1, tm.Lflag, orig.Lflag)
		}
	}
	if tm := termios(t, slave); tm.Lflag&unix.ICANON != 0 {
		t.Error("the resume did not set the mode again")
	}
}

// TestSessionFlow checks the flow control of Ctrl-S and Ctrl-Q (IXON): a
// mode without Flow turns it off, so that Ctrl-S reaches the applet as a
// key, a stop and Close give it back, and Flow keeps it but never turns
// it on.
func TestSessionFlow(t *testing.T) {
	master, slave := openPty(t)
	orig := termios(t, slave)
	orig.Iflag |= unix.IXON
	if err := unix.IoctlSetTermios(int(slave.Fd()), unix.TCSETS, &orig); err != nil {
		t.Fatal(err)
	}
	g := newTestGate(t, slave)
	s := openTestSession(t, slave, g, nil)
	ctx := context.Background()
	if err := s.SetMode(Mode{}); err != nil {
		t.Fatal(err)
	}
	if tm := termios(t, slave); tm.Iflag&unix.IXON != 0 {
		t.Error("the mode without Flow kept IXON")
	}
	if _, err := master.Write([]byte("\x13\x11")); err != nil {
		t.Fatal(err)
	}
	if ev := want(t, s, ctx, -1, EventInput); string(ev.Input) != "\x13\x11" {
		t.Errorf("input = %q, want Ctrl-S and Ctrl-Q", ev.Input)
	}

	g.Stop()
	want(t, s, ctx, -1, EventStop)
	want(t, s, ctx, -1, EventResume)
	g.mu.Lock()
	if len(g.modes) != 1 || g.modes[0].Iflag&unix.IXON == 0 {
		t.Error("the stop did not give the terminal back IXON")
	}
	g.mu.Unlock()
	if tm := termios(t, slave); tm.Iflag&unix.IXON != 0 {
		t.Error("the resume did not turn IXON off again")
	}

	if err := s.SetMode(Mode{Flow: true}); err != nil {
		t.Fatal(err)
	}
	if tm := termios(t, slave); tm.Iflag&unix.IXON == 0 {
		t.Error("the mode with Flow did not keep IXON")
	}
	if err := s.SetMode(Mode{}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if tm := termios(t, slave); tm.Iflag != orig.Iflag {
		t.Errorf("Close left iflag %#o, want %#o", tm.Iflag, orig.Iflag)
	}

	// Flow never turns on a flow control that was off.
	off := orig
	off.Iflag &^= unix.IXON
	if err := unix.IoctlSetTermios(int(slave.Fd()), unix.TCSETS, &off); err != nil {
		t.Fatal(err)
	}
	s = openTestSession(t, slave, nil, nil)
	if err := s.SetMode(Mode{Flow: true}); err != nil {
		t.Fatal(err)
	}
	if tm := termios(t, slave); tm.Iflag&unix.IXON != 0 {
		t.Error("Flow turned on IXON")
	}
}
