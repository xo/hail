//go:build unix

package server

import (
	"io"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/guests/tmux/internal/environ"
	"github.com/xo/hail/guests/tmux/internal/pty"
)

func TestScanNumbers(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		text, format string
		want         []uint32
	}{
		{"80x24", "%x%", []uint32{80, 24}},
		{"80x24rest", "%x%", []uint32{80, 24}},
		{" 80x\t+24", "%x%", []uint32{80, 24}},
		{"80,24", "%x%", []uint32{80}},
		{"80 x24", "%x%", []uint32{80}},
		{"@3:", "@%:%x%", []uint32{3}},
		{"@3", "@%:%x%", []uint32{3}},
		{"3", "@%:%x%", nil},
		{"", "%x%", nil},
		{"-", "%", nil},
		{"-1", "%", []uint32{4294967295}},
		{"4294967376x1", "%x%", []uint32{80, 1}},
		{"-99999999999999999999x1", "%x%", []uint32{4294967295, 1}},
	} {
		if got := scanNumbers(tt.text, tt.format); !slices.Equal(got, tt.want) {
			t.Errorf("scanNumbers(%q, %q) = %v, want %v", tt.text, tt.format, got, tt.want)
		}
	}
}

func FuzzScanNumbers(f *testing.F) {
	for _, s := range []string{"@1:2x3", "80x24", " -5,+6", "99999999999999999999"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, text string) {
		if n := scanNumbers(text, "@%:%x%"); len(n) > 3 || len(n) > 0 && text[0] != '@' {
			t.Errorf("scanNumbers(%q) = %v", text, n)
		}
	})
}

func TestPanForward(t *testing.T) {
	t.Parallel()
	// C counts without a sign, so a window that is too small gives no limit.
	if a, b, c := panForward(5, 3, 20), panForward(5, 30, 20), panForward(5, 3, -4); a != 8 || b != 20 || c != 8 {
		t.Errorf("got %d, %d and %d", a, b, c)
	}
}

func TestAppendOutput(t *testing.T) {
	t.Parallel()
	const want = `x\000\033[1m\134\015\012` + "\x7f\xc3\xa9\xff"
	if got := string(appendOutput([]byte("x"), []byte("\x00\x1b[1m\\\r\n\x7f\xc3\xa9\xff"))); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// controlTest is a client in control mode and a pane, without the loop of the
// server.
type controlTest struct {
	*testing.T
	c   *client
	p   *pane
	out *os.File
}

func newControlTest(t *testing.T) *controlTest {
	t.Helper()
	s, err := newServer(Config{Shell: "/bin/sh"})
	if err != nil {
		t.Fatal(err)
	}
	ses := s.newSession(sessionConfig{name: "a", named: true, cwd: "/", environ: &environ.Env{}, options: s.sessionOptions.NewChild()})
	w := s.newWindow(windowSize{width: 80, height: 24})
	l, err := ses.attach(w, 0)
	if err != nil {
		t.Fatal(err)
	}
	ses.current = l
	p := w.newPane(80, 24, 0)
	p.terminal = &pty.Terminal{}
	return attachControlTest(t, ses, p)
}

// attachControlTest adds a client in control mode to a session.
func attachControlTest(t *testing.T, ses *session, p *pane) *controlTest {
	t.Helper()
	s := ses.srv
	in, inEnd, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	out, outEnd, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	c := &client{srv: s, name: "control", stdin: in, stdout: outEnd, flags: clientControl, session: ses}
	c.queue, c.tty = &queue{srv: s, client: c}, newClientTTY(c)
	s.clients = append(s.clients, c)
	c.startControl()
	t.Cleanup(func() {
		c.control.stop()
		for _, f := range []*os.File{c.stdin, c.stdout, inEnd, out} {
			_ = f.Close()
		}
	})
	return &controlTest{T: t, c: c, p: p, out: out}
}

// program is output of the program in the pane.
func (t *controlTest) program(text string) {
	t.p.input = append(t.p.input, text...)
	t.c.control.paneOutput(t.p)
	t.p.parsed = t.p.inputEnd()
}

// finish lets the client take all, and returns what it read.
func (t *controlTest) finish() string {
	t.Helper()
	got := make(chan string)
	go func() {
		b, _ := io.ReadAll(t.out)
		got <- string(b)
	}()
	for end := time.Now().Add(10 * time.Second); t.c.control.blocks.Len() > 0 || t.c.control.writer.pending() > 0; {
		if time.Now().After(end) {
			t.Fatal("the output does not end")
		}
		t.c.control.wake()
		for _, fn := range t.c.srv.takeEvents() {
			fn()
		}
		t.c.srv.releaseStreams()
		time.Sleep(time.Millisecond)
	}
	_ = t.c.stdout.Close()
	return <-got
}

// fill makes the client slow: the pipe is full, and more waits.
func (t *controlTest) fill() int {
	const n = 1 << 20
	t.c.control.writeLine(strings.Repeat("f", n-1))
	return n
}

func TestControlOrder(t *testing.T) {
	t.Parallel()
	ct := newControlTest(t)
	k := ct.c.control
	n := ct.fill()
	ct.program("one\n")
	k.notify("%first")
	ct.program("two\n")
	at := time.Unix(5, 0)
	k.writeGuard("begin", at, 7, true)
	k.notify("%inside")
	k.writeLine("%end 5 7 1") // a text that looks like a guard
	k.writeGuard("begin", at, 8, false)
	k.writeGuard("error", at, 8, false)
	k.writeLine("")
	k.writeGuard("end", at, 7, true)
	k.notify("%last")
	if _, known, stopped := k.paneOffset(ct.p); !known || !stopped {
		t.Error("the pane goes on although the client is slow")
	}
	const want = "%output %0 one\\012\n%first\n%output %0 two\\012\n%begin 5 7 1\n%end 5 7 1\n%begin 5 8 0\n%error 5 8 0\n" +
		"\n%end 5 7 1\n%inside\n%last\n"
	if got := ct.finish(); got[n:] != want {
		t.Errorf("got %q, want %q", got[n:], want)
	}
	if k.replies != 0 {
		t.Errorf("%d bytes of replies are left", k.replies)
	}
}

func TestControlAge(t *testing.T) {
	t.Parallel()
	ct := newControlTest(t)
	k := ct.c.control
	n := ct.fill()
	ct.c.flags |= clientPauseAfter
	ct.c.pauseAfter = time.Second
	ct.program("one")
	k.panes[0].blocks[0].at = time.Now().Add(-2 * time.Second)
	ct.program("two")
	ct.program("three")
	if _, known, stopped := k.paneOffset(ct.p); known || stopped {
		t.Error("a pane with a pause holds output back")
	}
	k.continuePane(ct.p)
	ct.program("four")
	got := ct.finish()[n:]
	if !strings.HasPrefix(got, "%pause %0\n%continue %0\n%extended-output %0 ") || !strings.HasSuffix(got, " : four\n") {
		t.Errorf("got %q", got)
	}

	ct = newControlTest(t)
	ct.fill()
	ct.program("one")
	ct.c.control.panes[0].blocks[0].at = time.Now().Add(-controlMaxAge)
	ct.program("two")
	if ct.c.flags&clientExit == 0 || ct.c.exitMessage != "too far behind" || ct.c.control.blocks.Len() != 0 {
		t.Errorf("the client stays: %q", ct.c.exitMessage)
	}
}

func TestControlReplyLimit(t *testing.T) {
	t.Parallel()
	ct := newControlTest(t)
	line := strings.Repeat("x", controlMaxReplies/4)
	for range 3 {
		ct.c.control.writeLine(line)
	}
	if ct.c.flags&clientExit != 0 {
		t.Fatal("the client ends too early")
	}
	ct.c.control.writeLine(line)
	if ct.c.flags&(clientExit|clientControlDiscard) != clientExit|clientControlDiscard || ct.c.exitMessage != "too far behind" {
		t.Errorf("the client stays: %q", ct.c.exitMessage)
	}
	if ct.c.control.discard(false) {
		t.Error("the output that waits is lost")
	}
	if !ct.c.control.discard(true) {
		t.Error("the end by force waits")
	}
}

// TestSourcePause checks that a paused source keeps what it read, and the end
// after it.
func TestSourcePause(t *testing.T) {
	t.Parallel()
	s, err := newServer(Config{Shell: "/bin/sh"})
	if err != nil {
		t.Fatal(err)
	}
	from, to := io.Pipe()
	var got string
	ended := false
	var r *source
	r = s.newSource(from, func(b []byte) { got += string(b); r.resume() }, func(error) { ended = true })
	run := func(until func() bool) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); !until(); time.Sleep(time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("nothing comes")
			}
			for _, fn := range s.takeEvents() {
				fn()
			}
		}
	}
	r.pause()
	if _, err := to.Write([]byte("text")); err != nil {
		t.Fatal(err)
	}
	run(r.hasUnread)
	if got != "" {
		t.Errorf("got %q in the pause", got)
	}
	r.resume()
	run(func() bool { return got == "text" && !r.hasUnread() })
	r.pause()
	_ = to.Close()
	run(r.hasUnread)
	if ended {
		t.Error("the end came in the pause")
	}
	r.resume()
	run(func() bool { return ended })
}
