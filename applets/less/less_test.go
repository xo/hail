package less

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/regex"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of less and compares the answers with less
// 710.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Less)
}

// blockReader is a pipe that gives data and then waits until it closes.
type blockReader struct {
	data   *strings.Reader
	closed chan struct{}
	once   sync.Once
}

func (r *blockReader) Read(p []byte) (int, error) {
	if r.data.Len() > 0 {
		return r.data.Read(p)
	}
	<-r.closed
	return 0, io.EOF
}

func (r *blockReader) close() {
	r.once.Do(func() { close(r.closed) })
}

// wait is the bound of each wait of the tests of the terminal.
const wait = 5 * time.Second

// startLess runs less with the arguments args on a console of 10 rows of
// 40 columns, with the standard input stdin. It returns the console, the
// cancel of the context, and the channel of the result.
func startLess(t *testing.T, args []string, stdin io.Reader) (*applettest.Console, context.CancelFunc, chan applet.Result) {
	t.Helper()
	mem := vfs.NewMem()
	if err := mem.Mkdir("w", 0o755); err != nil {
		t.Fatal(err)
	}
	var lines strings.Builder
	for i := range 40 {
		lines.WriteString("line " + string(rune('a'+i%26)) + "\n")
	}
	if err := applettest.MakeTree(mem, "w", []applettest.File{{Path: "f", Data: lines.String()}}, 0o022); err != nil {
		t.Fatal(err)
	}
	tty := applettest.NewConsole(applet.WinSize{Rows: 10, Cols: 40})
	inv := &applet.Invocation{
		Args:   append([]string{"less"}, args...),
		Stdin:  stdin,
		Stdout: tty,
		Stderr: tty,
		FS:     applettest.System(mem),
		Dir:    applettest.Dir,
		Env:    applet.Environ([]string{"LC_ALL=C", "TERM=xterm", "LESSSECURE=1"}),
		Host:   applet.SystemHost(),
		Applet: "less",
	}
	inv.Host.Terms = tty.Terms
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan applet.Result, 1)
	go func() { done <- Less.Run(ctx, inv) }()
	t.Cleanup(func() {
		cancel()
		tty.Hangup()
		select {
		case res := <-done:
			done <- res
		case <-time.After(wait):
			t.Error("less did not end at the end of the test")
		}
	})
	return tty, cancel, done
}

// waitOutput waits until the console shows want and less waits for a key,
// for at most wait each.
func waitOutput(t *testing.T, tty *applettest.Console, want string) {
	t.Helper()
	if err := tty.WaitOutput(want, wait); err != nil {
		t.Fatal(err)
	}
	if err := tty.WaitIdle(wait); err != nil {
		t.Fatal(err)
	}
}

// waitResult waits for the end of less, for at most wait.
func waitResult(t *testing.T, done chan applet.Result) applet.Result {
	t.Helper()
	select {
	case res := <-done:
		done <- res
		return res
	case <-time.After(wait):
		t.Fatal("less did not end")
	}
	return applet.Result{}
}

// TestContextEndsWaitForKey checks that the end of the context ends a
// wait for a key, and that the terminal gets its mode back.
func TestContextEndsWaitForKey(t *testing.T) {
	tty, cancel, done := startLess(t, []string{"f"}, strings.NewReader(""))
	waitOutput(t, tty, "line i")
	if m, raw := tty.Mode(); !raw || m != (applet.Mode{Suspend: true, Flow: true}) {
		t.Errorf("the terminal is not in the raw mode of less: %+v", m)
	}
	cancel()
	if res := waitResult(t, done); res.Status != 1 {
		t.Errorf("status = %d, want 1", res.Status)
	}
	if _, raw := tty.Mode(); raw {
		t.Error("the terminal kept the raw mode after the end of less")
	}
}

// TestContextEndsFollow checks that the end of the context ends follow
// mode on a pipe that gives no more data, which waits for a read of the
// pipe and for a key at once.
func TestContextEndsFollow(t *testing.T) {
	pipe := &blockReader{data: strings.NewReader("one\ntwo\n"), closed: make(chan struct{})}
	t.Cleanup(pipe.close)
	tty, cancel, done := startLess(t, []string{"+F"}, pipe)
	waitOutput(t, tty, "Waiting for data")
	cancel()
	if res := waitResult(t, done); res.Status != 1 {
		t.Errorf("status = %d, want 1", res.Status)
	}
}

// TestHangupEndsLess checks that a terminal that hangs up ends less with
// the status 15, as less ends.
func TestHangupEndsLess(t *testing.T) {
	tty, _, done := startLess(t, []string{"f"}, strings.NewReader(""))
	waitOutput(t, tty, "line i")
	tty.Hangup()
	if res := waitResult(t, done); res.Status != statusHangup {
		t.Errorf("status = %d, want %d", res.Status, statusHangup)
	}
}

// TestResize checks that less draws its screen again in the new size of
// the window.
func TestResize(t *testing.T) {
	tty, _, done := startLess(t, []string{"f"}, strings.NewReader(""))
	waitOutput(t, tty, "line i")
	tty.Resize(applet.WinSize{Rows: 20, Cols: 40})
	// The screen of 20 rows shows 19 lines, up to line s.
	waitOutput(t, tty, "line s")
	tty.Type("q")
	if res := waitResult(t, done); res.Status != 0 {
		t.Errorf("status = %d, want 0", res.Status)
	}
}

// TestStop checks that Ctrl-Z and SIGTSTP leave the screen and give the
// terminal back its mode while less is stopped, and that less takes the
// screen and its mode again when it goes on.
func TestStop(t *testing.T) {
	for _, how := range []string{"key", "signal"} {
		t.Run(how, func(t *testing.T) {
			tty, _, done := startLess(t, []string{"f"}, strings.NewReader(""))
			waitOutput(t, tty, "line i")
			if how == "key" {
				tty.Type("\x1a")
			} else {
				tty.Stop()
			}
			if err := tty.WaitStopped(wait); err != nil {
				t.Fatal(err)
			}
			if _, raw := tty.Mode(); raw {
				t.Error("the terminal kept the raw mode while less is stopped")
			}
			out := tty.Output()
			if !strings.HasSuffix(out, xterm.ke+xterm.te) {
				t.Errorf("less did not leave the screen before the stop: %q", out[max(len(out)-40, 0):])
			}
			n := len(out)
			tty.Continue()
			if err := tty.WaitOutput(xterm.ti, wait); err != nil {
				t.Fatal(err)
			}
			if err := waitFor(tty, n, "line a"); err != nil {
				t.Error(err)
			}
			if !strings.Contains(tty.Output()[n:], xterm.ti) {
				t.Errorf("less did not take the screen again: %q", tty.Output()[n:])
			}
			if _, raw := tty.Mode(); !raw {
				t.Error("the terminal is not in the raw mode of less after the stop")
			}
			tty.Type("q")
			if res := waitResult(t, done); res.Status != 0 {
				t.Errorf("status = %d, want 0", res.Status)
			}
		})
	}
}

// waitFor waits until the output of the console after its first n bytes
// holds want, for at most wait.
func waitFor(tty *applettest.Console, n int, want string) error {
	deadline := time.Now().Add(wait)
	for range 1000 {
		if strings.Contains(tty.Output()[n:], want) {
			return nil
		}
		if time.Now().After(deadline) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	return fmt.Errorf("the console does not show %q after the stop: %q", want, tty.Output()[n:])
}

// TestOptions checks the options of the variable LESS and of the
// arguments, and the toggles of the command -.
func TestOptions(t *testing.T) {
	var warnings []string
	o := defaults()
	ps := &parser{o: o, opts: table(), fatal: -1, warn: func(format string, args ...any) {
		warnings = append(warnings, format)
	}}
	if !ps.parseEnv("-N S --quiet") {
		t.Fatal("parseEnv failed")
	}
	if !ps.parseArgs([]string{"-+N", "-z5", "+20", "-p", "x", "--", "-f"}) {
		t.Fatal("parseArgs failed")
	}
	switch {
	case o.lineNumbers:
		t.Error("-+N did not reset -N")
	case !o.chop:
		t.Error("S in LESS did not set -S")
	case o.quiet != 1:
		t.Errorf("quiet = %d, want 1", o.quiet)
	case o.window != 5:
		t.Errorf("window = %d, want 5", o.window)
	case len(o.files) != 1 || o.files[0] != "-f":
		t.Errorf("files = %q, want [-f]", o.files)
	case len(o.commands) != 2 || o.commands[0] != "20" || o.commands[1] != "/x":
		t.Errorf("commands = %q, want [20 /x]", o.commands)
	case len(warnings) != 0:
		t.Errorf("warnings = %q", warnings)
	}
	// The small letter of a triple turns it on and off. The capital
	// turns on the other value.
	for _, step := range []struct {
		letter byte
		want   string
	}{
		{'i', "Ignore case in searches"},
		{'I', "Ignore case in searches and in patterns"},
		{'I', "Case is significant in searches"},
		{'G', "Don't highlight search matches"},
		{'g', "Highlight matches for previous search only"},
		{'g', "Don't highlight search matches"},
	} {
		toggle(o, step.letter)
		if got := describe(o, step.letter); got != step.want {
			t.Errorf("-%c: %q, want %q", step.letter, got, step.want)
		}
	}
}

// TestCRLF checks that a newline goes to the terminal as CR LF in the raw
// mode only.
func TestCRLF(t *testing.T) {
	var b bytes.Buffer
	c := &crlf{w: &b}
	if _, err := c.Write([]byte("a\nb")); err != nil {
		t.Fatal(err)
	}
	c.on = true
	if n, err := c.Write([]byte("\nc\n\n")); err != nil || n != 4 {
		t.Fatalf("Write = %d, %v, want 4, nil", n, err)
	}
	if got, want := b.String(), "a\nb\r\nc\r\n\r\n"; got != want {
		t.Errorf("output = %q, want %q", got, want)
	}
}

// TestSearchLimit checks that a search that takes too many steps says so, and
// not that the text holds no match (D120).
func TestSearchLimit(t *testing.T) {
	old := regex.SetDefaultLimit(1)
	defer regex.SetDefaultLimit(old)
	tty, _, done := startLess(t, []string{"f"}, strings.NewReader(""))
	waitOutput(t, tty, "line i")
	tty.Type("/(.)\\1\r")
	waitOutput(t, tty, "too many steps")
	if out := tty.Output(); strings.Contains(out, "not found") {
		t.Errorf("less takes the text for one without a match: %q", out)
	}
	tty.Type("q")
	if res := waitResult(t, done); res.Status != 0 {
		t.Errorf("status = %d, want 0", res.Status)
	}
}
