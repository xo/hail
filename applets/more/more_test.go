package more

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/regex"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of more and compares the answers with more of
// util-linux.
func TestGolden(t *testing.T) {
	applettest.Golden(t, More)
}

// TestSource checks the reads, the bytes put back and the moves of a
// source.
func TestSource(t *testing.T) {
	data := strings.Repeat("abcdefghij", 1000)
	s := newSource(strings.NewReader(data), true)
	var got []byte
	// The loop ends after one byte more than the data, even when getc
	// never reports the end.
	for range len(data) + 1 {
		c := s.getc()
		if c < 0 {
			break
		}
		got = append(got, byte(c))
	}
	if string(got) != data {
		t.Fatalf("read %d bytes, want %d", len(got), len(data))
	}
	if c := s.getc(); c != -1 {
		t.Errorf("getc at the end = %d, want -1", c)
	}
	if pos := s.tell(); pos != int64(len(data)) {
		t.Errorf("tell = %d, want %d", pos, len(data))
	}
	s.seek(5000)
	if c := s.getc(); c != 'a' {
		t.Errorf("getc after seek = %d, want %d", c, 'a')
	}
	s.ungetc('z')
	if c := s.getc(); c != 'z' {
		t.Errorf("getc after ungetc = %d, want %d", c, 'z')
	}
	if pos := s.tell(); pos != 5001 {
		t.Errorf("tell = %d, want 5001", pos)
	}
	// A reader that cannot seek stays where it is.
	p := newSource(bytes.NewBufferString("xy"), true)
	if pos := p.tell(); pos != -1 {
		t.Errorf("tell of a pipe = %d, want -1", pos)
	}
	p.getc()
	p.seek(0)
	if c := p.getc(); c != 'y' {
		t.Errorf("getc after seek of a pipe = %d, want %d", c, 'y')
	}
}

// TestOutput checks that the output buffers by lines on a terminal and by
// blocks otherwise.
func TestOutput(t *testing.T) {
	var w bytes.Buffer
	o := &output{w: &w, line: true}
	o.writeString("ab\ncd")
	if got := w.String(); got != "ab\n" {
		t.Errorf("on a terminal wrote %q, want %q", got, "ab\n")
	}
	o.flush()
	if got := w.String(); got != "ab\ncd" {
		t.Errorf("after flush wrote %q, want %q", got, "ab\ncd")
	}
	w.Reset()
	o = &output{w: &w}
	o.writeString("ab\ncd")
	if w.Len() != 0 {
		t.Errorf("off a terminal wrote %q before the block was full", w.String())
	}
	o.write(make([]byte, blockSize))
	if w.Len() != blockSize+5 {
		t.Errorf("off a terminal wrote %d bytes, want %d", w.Len(), blockSize+5)
	}
}

// wait is the bound of each wait of the tests of the terminal.
const wait = 5 * time.Second

// startMore runs more on the file f of 40 lines, on a console of 10 rows
// of 40 columns. It returns the console, the cancel of the context, and
// the channel of the result.
func startMore(t *testing.T) (*applettest.Console, context.CancelFunc, chan applet.Result) {
	t.Helper()
	mem := vfs.NewMem()
	if err := mem.Mkdir("w", 0o755); err != nil {
		t.Fatal(err)
	}
	var lines strings.Builder
	for i := range 40 {
		fmt.Fprintf(&lines, "line %02d\n", i+1)
	}
	if err := applettest.MakeTree(mem, "w", []applettest.File{{Path: "f", Data: lines.String()}}, 0o022); err != nil {
		t.Fatal(err)
	}
	tty := applettest.NewConsole(applet.WinSize{Rows: 10, Cols: 40})
	inv := &applet.Invocation{
		Args:   []string{"more", "f"},
		Stdin:  tty,
		Stdout: tty,
		Stderr: tty,
		FS:     applettest.System(mem),
		Dir:    applettest.Dir,
		Env:    applet.Environ([]string{"LC_ALL=C", "TERM=xterm"}),
		Host:   applet.SystemHost(),
		Applet: "more",
	}
	inv.Host.Terms = tty.Terms
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan applet.Result, 1)
	go func() { done <- More.Run(ctx, inv) }()
	t.Cleanup(func() {
		cancel()
		tty.Hangup()
		select {
		case res := <-done:
			done <- res
		case <-time.After(wait):
			t.Error("more did not end at the end of the test")
		}
	})
	return tty, cancel, done
}

// waitScreen waits until the console shows want and more waits for a key,
// for at most wait each.
func waitScreen(t *testing.T, tty *applettest.Console, want string) {
	t.Helper()
	if err := tty.WaitOutput(want, wait); err != nil {
		t.Fatal(err)
	}
	if err := tty.WaitIdle(wait); err != nil {
		t.Fatal(err)
	}
}

// waitResult waits for the end of more, for at most wait.
func waitResult(t *testing.T, done chan applet.Result) applet.Result {
	t.Helper()
	select {
	case res := <-done:
		done <- res
		return res
	case <-time.After(wait):
		t.Fatal("more did not end")
	}
	return applet.Result{}
}

// TestResize checks that more takes the new size of the window for its
// next screen, as it does on SIGWINCH.
func TestResize(t *testing.T) {
	tty, _, done := startMore(t)
	waitScreen(t, tty, "--More--")
	if out := tty.Output(); !strings.Contains(out, "line 09") || strings.Contains(out, "line 10") {
		t.Fatalf("the first screen is not 9 lines: %q", out)
	}
	tty.Resize(applet.WinSize{Rows: 20, Cols: 40})
	tty.Type(" ")
	// The next screen of 20 rows shows 19 lines, up to line 28.
	waitScreen(t, tty, "line 28")
	if out := tty.Output(); strings.Contains(out, "line 29") {
		t.Errorf("the screen after the resize is not 19 lines: %q", out)
	}
	tty.Type("q")
	if res := waitResult(t, done); res.Status != 0 {
		t.Errorf("status = %d, want 0", res.Status)
	}
}

// TestStop checks that more gives the terminal back its mode while it is
// stopped, and sets its mode again when it goes on.
func TestStop(t *testing.T) {
	tty, _, done := startMore(t)
	waitScreen(t, tty, "--More--")
	if m, raw := tty.Mode(); !raw || m != (applet.Mode{Signals: true, Newline: true, Flow: true}) {
		t.Fatalf("mode = %+v, %v, want the mode of more", m, raw)
	}
	tty.Stop()
	if err := tty.WaitStopped(wait); err != nil {
		t.Fatal(err)
	}
	if _, raw := tty.Mode(); raw {
		t.Error("the terminal kept the mode of more while more is stopped")
	}
	tty.Continue()
	if err := tty.WaitIdle(wait); err != nil {
		t.Fatal(err)
	}
	if _, raw := tty.Mode(); !raw {
		t.Error("the terminal is not in the mode of more after the stop")
	}
	tty.Type(" ")
	waitScreen(t, tty, "line 18")
	tty.Type("q")
	if res := waitResult(t, done); res.Status != 0 {
		t.Errorf("status = %d, want 0", res.Status)
	}
	if _, raw := tty.Mode(); raw {
		t.Error("the terminal kept the mode of more after its end")
	}
}

// TestContextEndsWaitForKey checks that the end of the context ends a
// wait for a key, and that the terminal gets its mode back.
func TestContextEndsWaitForKey(t *testing.T) {
	tty, cancel, done := startMore(t)
	waitScreen(t, tty, "--More--")
	cancel()
	if res := waitResult(t, done); res.Status != 1 && res.Signal == 0 {
		t.Errorf("result = %+v, want the end by the context", res)
	}
	if _, raw := tty.Mode(); raw {
		t.Error("the terminal kept the mode of more after its end")
	}
}

// TestTerminalNames checks that the name of a file sends no control character
// to a terminal.
func TestTerminalNames(t *testing.T) {
	const name = "a\x1b]0;x\x07b"
	for _, tt := range []struct {
		files []applettest.File
		want  string
	}{
		{nil, `cannot open a\033]0;x\ab: No such file or directory`},
		{[]applettest.File{{Path: name, Dir: true}}, `*** a\033]0;x\ab: directory ***`},
		{[]applettest.File{{Path: name, Data: "\x7fELF\x01\x02"}}, `******** a\033]0;x\ab: Not a text file ********`},
	} {
		got, err := applettest.Run(More, &applettest.Case{
			Args: []string{"more", name}, Env: []string{"TERM=dumb"}, Files: tt.files,
			Terminal: &applettest.Terminal{Stdin: true, Stdout: true, Stderr: true, Rows: 24, Cols: 80},
		})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(got.Stdout, tt.want) || strings.Contains(got.Stdout, name) {
			t.Errorf("more = %q, want %q in it", got.Stdout, tt.want)
		}
	}
}

// TestSearchLimit checks that a search that takes too many steps says so, and
// not that the text holds no match (D120).
func TestSearchLimit(t *testing.T) {
	old := regex.SetDefaultLimit(1)
	defer regex.SetDefaultLimit(old)
	tty, _, done := startMore(t)
	waitScreen(t, tty, "--More--")
	tty.Type("/", "\\(.\\)\\1\n")
	waitScreen(t, tty, "too many steps")
	if out := tty.Output(); strings.Contains(out, "not found") {
		t.Errorf("more takes the text for one without a match: %q", out)
	}
	tty.Type("q")
	if res := waitResult(t, done); res.Status != 0 {
		t.Errorf("status = %d, want 0", res.Status)
	}
}

// TestNoDatabase starts more on a terminal that the system does not know.
func TestNoDatabase(t *testing.T) {
	var out bytes.Buffer
	p := &pager{inv: &applet.Invocation{
		Args: []string{"more"}, Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out, FS: vfs.NewMem(), Dir: "/",
		Env:  applet.Environ{"TERM=vt100"},
		Host: applet.Host{Terms: applettest.NewTerms(applet.WinSize{Rows: 24, Cols: 80}, &out)},
	}}
	p.initTerm()
	if p.dumbTTY || p.clear == "" || p.eraseLine == "" || p.linesPerPage != 24 {
		t.Errorf("dumb %t, clear %q, erase %q, %d lines", p.dumbTTY, p.clear, p.eraseLine, p.linesPerPage)
	}
}
