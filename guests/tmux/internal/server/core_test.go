package server

import (
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/key"
)

// coreServer returns a server without a socket, and a client of 80x24 that is
// attached to its only session. Nothing runs in the pane.
func coreServer(t *testing.T) (*server, *client) {
	t.Helper()
	shell := "/bin/sh"
	if runtime.GOOS == "windows" {
		shell = os.Getenv("COMSPEC")
	}
	s, err := newServer(Config{Dir: os.TempDir(), Home: t.TempDir(), Shell: shell, Name: "tmux"})
	if err != nil {
		t.Fatal(err)
	}
	s.startHooks()
	s.configured.done = true
	c := &client{
		srv: s, name: "test", flags: clientIdentified | clientFocused | clientUTF8 | clientAttached, uid: -1,
		table: s.keyTable("root", true), themeColours: noThemeColours(), environ: s.environ,
	}
	c.queue = &queue{srv: s, client: c}
	c.tty = newClientTTY(c)
	c.mouse.reset()
	s.clients = append(s.clients, c)
	ses := s.newSession(sessionConfig{name: "one", named: true, cwd: "/", environ: s.environ, options: s.sessionOptions.NewChild()})
	sp := &spawn{session: ses, client: c, index: -1, flags: spawnEmpty}
	if _, err := sp.window(); err != nil {
		t.Fatal(err)
	}
	c.setSession(ses)
	ses.current.window.resize(windowSize{width: 80, height: 23})
	coreTurn(c)
	return s, c
}

// coreRun runs commands in a queue.
func coreRun(t *testing.T, c *client, q *queue, line string) {
	t.Helper()
	list, err := c.srv.parser(nil).String(nil, line)
	if err != nil {
		t.Fatalf("%s: %v", line, err)
	}
	q.append(c.srv.commandItems(list, nil))
	coreTurn(c)
}

func coreTurn(c *client) {
	for n := 1; n != 0; {
		n = c.srv.queue.run() + c.queue.run()
		for _, fn := range c.srv.takeEvents() {
			fn()
			n++
		}
	}
}

// shownText returns the lines of the pane as it shows them.
func shownText(p *pane) string {
	var b strings.Builder
	for y := range p.view.Shown.SY() {
		b.WriteString(strings.TrimRight(p.view.Shown.Print(y), " ") + "\n")
	}
	return b.String()
}

func TestNewSessionName(t *testing.T) {
	s, c := coreServer(t)
	coreRun(t, c, c.queue, "new-session -d -s '' ; new-session -d ; new-session -d -t one")
	got := make([]string, 0, len(s.sessions))
	for _, ses := range s.sessions {
		got = append(got, ses.name)
	}
	if want := []string{"", "2", "one", "one-3"}; !slices.Equal(got, want) {
		t.Errorf("sessions %q, want %q", got, want)
	}
}

// A command that a command of the server adds has the client that the first one
// found.
func TestAddedItemsHaveClient(t *testing.T) {
	s, c := coreServer(t)
	coreRun(t, c, s.queue, "set-hook -g after-set-option 'set-buffer from-hook'")
	s.messages = nil
	coreRun(t, c, s.queue, "set -g @a 1")
	var got string
	for _, m := range s.messages {
		if strings.Contains(m.text, "from-hook") {
			got = m.text
		}
	}
	if want := "test command: set-buffer from-hook"; got != want {
		t.Errorf("message %q, want %q", got, want)
	}
}

func TestAssumedPaste(t *testing.T) {
	_, c := coreServer(t)
	coreRun(t, c, c.queue, "set -g assume-paste-time 5000")
	for _, test := range []struct {
		gap  time.Duration
		want bool
	}{{500 * time.Millisecond, true}, {1500 * time.Millisecond, false}} {
		c.lastActivity = time.Now()
		c.activity = c.lastActivity.Add(test.gap)
		c.isAssumedPaste() // the first fast key only starts it
		if got := c.isAssumedPaste(); got != test.want {
			t.Errorf("after %v: %v", test.gap, got)
		}
	}
}

func TestClockText(t *testing.T) {
	for _, test := range []struct {
		style int64
		hour  int
		want  string
	}{
		{0, 1, " 1:02 AM"}, {0, 12, "12:02 PM"}, {0, 23, "11:02 PM"}, {1, 1, "01:02"}, {2, 0, "12:02:03 AM"}, {3, 23, "23:02:03"},
	} {
		if got := clockText(test.style, time.Date(2026, 1, 1, test.hour, 2, 3, 0, time.UTC)); got != test.want {
			t.Errorf("style %d at %d: %q, want %q", test.style, test.hour, got, test.want)
		}
	}
}

func TestClockMode(t *testing.T) {
	_, c := coreServer(t)
	p := c.session.current.window.active
	coreRun(t, c, c.queue, "clock-mode")
	if p.modeName() != clockModeName || !strings.Contains(shownText(p), "#####") {
		t.Errorf("mode %q:\n%s", p.modeName(), shownText(p))
	}
	p.key(c, c.session, c.session.current, 'x', nil)
	if len(p.modes) != 0 {
		t.Error("a key does not end the clock")
	}
}

func TestDisplayPanes(t *testing.T) {
	_, c := coreServer(t)
	w := c.session.current.window
	coreRun(t, c, c.queue, "split-window -h -E ; split-window -v -E ; select-pane -t :.0 ; display-panes -d 0")
	p := w.active
	if len(w.panes) != 3 || p.modeName() != panesModeName || w.flags&windowZoomed == 0 {
		t.Fatalf("%d panes, mode %q", len(w.panes), p.modeName())
	}
	text := shownText(p)
	for _, want := range []string{"40x23", "39x11"} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in\n%s", want, text)
		}
	}
	p.key(c, c.session, c.session.current, '2', nil)
	coreTurn(c)
	if w.active != w.panes[2] || w.flags&windowZoomed != 0 || len(p.modes) != 0 {
		t.Errorf("the pane %d is active", w.active.index())
	}

	coreRun(t, c, c.queue, "display-panes -d 0 -t :.0 'set -g @got \"%%\"'")
	p.key(c, c.session, c.session.current, '1', nil)
	coreTurn(c)
	if got, want := c.srv.sessionOptions.Text("@got"), "%1"; got != want {
		t.Errorf("the command got %q, want %q", got, want)
	}

	coreRun(t, c, c.queue, "display-panes -N -d 0 -t :.0")
	p.key(c, c.session, c.session.current, '1', nil)
	if p.modeName() != panesModeName {
		t.Error("a key ends the mode with -N")
	}
	p.key(c, c.session, c.session.current, key.C0ESC, nil)
	if len(p.modes) != 0 {
		t.Error("Escape does not end the mode with -N")
	}
}

func TestMarkLine(t *testing.T) {
	for _, test := range []struct {
		start, end int
		want       string
	}{
		{0, 3, "\x02\x03\x01\x00"}, {1, 2, "\x00\x03\x00\x00"}, {-2, 9, "\x02\x03\x03\x01"}, {2, 2, "\x00\x00\x00\x00"},
		// The sums of C tmux wrap, so the line goes to the end.
		{-5, -2, "\x02\x03\x03\x01"},
	} {
		got := make([]byte, 4)
		markLine(test.start, test.end, 4, lineLeft, lineRight, func(at int, sides lineSides) { got[at] |= byte(sides) })
		if string(got) != test.want {
			t.Errorf("%d to %d: %q, want %q", test.start, test.end, got, test.want)
		}
	}
	if got := (lineAcross | lineDown).kind(); got != grid.CellLRD {
		t.Errorf("kind %d", got)
	}
}
