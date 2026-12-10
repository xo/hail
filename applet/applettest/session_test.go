package applettest

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/xo/hail/applet"
)

// wait is the bound of each wait of the tests of the session.
const wait = 5 * time.Second

// next calls Next and fails the test unless it returns an event of the
// kind k within wait.
func next(t *testing.T, s *applet.Session, ctx context.Context, d time.Duration, k applet.EventKind) applet.Event {
	t.Helper()
	type result struct {
		ev  applet.Event
		err error
	}
	ch := make(chan result, 1)
	go func() {
		ev, err := s.Next(ctx, d)
		ch <- result{ev, err}
	}()
	select {
	case r := <-ch:
		if r.err != nil || r.ev.Kind != k {
			t.Fatalf("Next = %v %q, %v, want %v", r.ev.Kind, r.ev.Input, r.err, k)
		}
		return r.ev
	case <-time.After(wait):
		t.Fatalf("Next did not return in %v", wait)
	}
	return applet.Event{}
}

// TestConsole drives a session on a console: keys, a resize, a stop with
// Ctrl-Z and with Stop, the time of a wait, the end of the context, and
// the hang up.
func TestConsole(t *testing.T) {
	c := NewConsole(applet.WinSize{Rows: 24, Cols: 80})
	inv := &applet.Invocation{Stdin: c, Stdout: c, Host: applet.SystemHost()}
	inv.Host.Terms = c.Terms
	s, err := inv.OpenSession(c, c)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if !c.Opened() {
		t.Error("the console has no session")
	}
	if err := s.SetMode(applet.Mode{Suspend: true}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	c.Type("ab")
	if ev := next(t, s, ctx, -1, applet.EventInput); string(ev.Input) != "ab" {
		t.Errorf("input = %q, want %q", ev.Input, "ab")
	}
	next(t, s, ctx, time.Millisecond, applet.EventTimeout)

	c.Resize(applet.WinSize{Rows: 30, Cols: 100})
	if ev := next(t, s, ctx, -1, applet.EventResize); ev.Size.Rows != 30 || ev.Size.Cols != 100 {
		t.Errorf("size = %+v, want 30 rows of 100 columns", ev.Size)
	}
	if ws, err := s.Size(); err != nil || ws.Rows != 30 {
		t.Errorf("Size = %+v, %v, want 30 rows", ws, err)
	}

	// Ctrl-Z in the mode Suspend stops the applet, and the input after it
	// waits for the resume.
	for _, how := range []string{"key", "Stop"} {
		if how == "key" {
			c.Type("x\x1ay")
		} else {
			c.Stop()
		}
		if how == "key" {
			if ev := next(t, s, ctx, -1, applet.EventInput); string(ev.Input) != "x" {
				t.Errorf("input before the stop = %q, want %q", ev.Input, "x")
			}
		}
		next(t, s, ctx, -1, applet.EventStop)
		done := make(chan applet.Event, 1)
		go func() {
			// The stop holds Next until Continue. Its result goes to the
			// goroutine of the test, as only that one can end the test.
			ev, _ := s.Next(ctx, -1)
			done <- ev
		}()
		if err := c.WaitStopped(wait); err != nil {
			t.Fatal(err)
		}
		if _, raw := c.Mode(); raw {
			t.Errorf("%s: the console kept the mode while stopped", how)
		}
		c.Continue()
		select {
		case ev := <-done:
			if ev.Kind != applet.EventResume {
				t.Fatalf("%s: Next = %v, want %v", how, ev.Kind, applet.EventResume)
			}
		case <-time.After(wait):
			t.Fatalf("%s: no resume in %v", how, wait)
		}
		if m, raw := c.Mode(); !raw || !m.Suspend {
			t.Errorf("%s: mode = %+v, %v after the resume", how, m, raw)
		}
		if how == "key" {
			if ev := next(t, s, ctx, -1, applet.EventInput); string(ev.Input) != "y" {
				t.Errorf("input after the stop = %q, want %q", ev.Input, "y")
			}
		}
	}

	cctx, cancel := context.WithCancel(ctx)
	time.AfterFunc(10*time.Millisecond, cancel)
	if _, err := s.Next(cctx, -1); !errors.Is(err, context.Canceled) {
		t.Errorf("Next after the end of the context = %v", err)
	}

	c.Hangup()
	next(t, s, ctx, -1, applet.EventHangup)
	next(t, s, ctx, -1, applet.EventHangup)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, raw := c.Mode(); raw || c.Opened() {
		t.Error("Close left the mode or the session")
	}
}

// TestCaseTerminal checks that a session on the terminal of a case gives
// one key on each read, and then the end of the file as EventHangup.
func TestCaseTerminal(t *testing.T) {
	tty := newTTYFile([]string{"a", "b"})
	terms := NewTerms(applet.WinSize{Rows: 24, Cols: 80}, tty)
	inv := &applet.Invocation{Stdin: tty, Stdout: tty, Host: applet.SystemHost()}
	inv.Host.Terms = terms
	s, err := inv.OpenSession(tty, tty)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	for _, want := range []string{"a", "b"} {
		if ev := next(t, s, ctx, -1, applet.EventInput); string(ev.Input) != want {
			t.Errorf("input = %q, want %q", ev.Input, want)
		}
	}
	next(t, s, ctx, -1, applet.EventHangup)
}
