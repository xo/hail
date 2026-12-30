package watch

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of watch and compares the answers with
// procps-ng.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Watch)
}

// fakeClock is a clock that moves only when a run or a sleep moves it.
type fakeClock struct {
	now    time.Time
	sleeps []time.Duration
}

func (c *fakeClock) Now() time.Time {
	return c.now
}

func (c *fakeClock) Sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.sleeps = append(c.sleeps, d)
	c.now = c.now.Add(d)
	return nil
}

// fakeRunner answers each run with the next output and status, and takes
// took of the clock. After the last answer, it repeats the last one.
type fakeRunner struct {
	clock   *fakeClock
	took    time.Duration
	outputs []string
	status  []int
	argv    [][]string
}

// maxRuns bounds the runs of one fakeRunner. A watch that does not stop
// gets an error at the next run and ends, so that a test cannot run
// without end even when watch is wrong.
const maxRuns = 50

func (r *fakeRunner) Run(ctx context.Context, inv *applet.Invocation, argv []string) (applet.Result, error) {
	if len(r.argv) >= maxRuns {
		return applet.Result{}, errors.New("too many runs")
	}
	i := min(len(r.argv), len(r.outputs)-1)
	r.argv = append(r.argv, argv)
	r.clock.now = r.clock.now.Add(r.took)
	if _, err := io.WriteString(inv.Stdout, r.outputs[i]); err != nil {
		return applet.Result{}, err
	}
	st := 0
	if i < len(r.status) {
		st = r.status[i]
	}
	return applet.Exit(st), nil
}

// fakeTerms is the size of the terminal of the standard output. A size of
// 0 puts the output on no terminal.
type fakeTerms struct {
	cols, rows int
}

// runWatch runs watch with the runner r and the terminal terms.
func runWatch(ctx context.Context, r *fakeRunner, terms fakeTerms, args ...string) (string, string, int) {
	return runWatchEnv(ctx, r, terms, nil, args...)
}

// runWatchEnv runs watch as runWatch does, with the variables env.
func runWatchEnv(ctx context.Context, r *fakeRunner, terms fakeTerms, env []string, args ...string) (string, string, int) {
	var stdout, stderr bytes.Buffer
	var t applet.Terminals
	if terms.cols > 0 {
		t = applettest.NewTerms(applet.WinSize{Cols: uint16(terms.cols), Rows: uint16(terms.rows)}, &stdout)
	}
	inv := &applet.Invocation{
		Args: append([]string{"watch"}, args...), Stdin: strings.NewReader("\n"), Stdout: &stdout, Stderr: &stderr,
		FS: vfs.NewMem(), Dir: "/", Env: append(applet.Environ{"LC_ALL=C", "TZ=UTC"}, env...),
		Host: applet.Host{Clock: r.clock, Terms: t},
	}
	if r.outputs != nil {
		inv.Runner = r
	}
	st := Watch.Run(ctx, inv).Status
	return stdout.String(), stderr.String(), st
}

// newRunner returns a runner of the outputs, on a clock at noon of
// 2026-12-06.
func newRunner(outputs ...string) *fakeRunner {
	return &fakeRunner{clock: &fakeClock{now: time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)}, outputs: outputs}
}

// TestBatch checks the output that is not a terminal: each run after the
// last, with the title, and the conditions that end watch.
func TestBatch(t *testing.T) {
	r := newRunner("hi\n")
	got, stderr, st := runWatch(context.Background(), r, fakeTerms{}, "-q", "2", "echo", "hi")
	want := "Every 2.0s: echo hi  Sun Dec  6 12:00:00 2026\n\nhi\n" +
		"Every 2.0s: echo hi  Sun Dec  6 12:00:02 2026\n\nhi\n" +
		"Every 2.0s: echo hi  Sun Dec  6 12:00:04 2026\n\nhi\n"
	if got != want || stderr != "" || st != 0 {
		t.Errorf("-q 2: got %q, %q, %d, want %q", got, stderr, st, want)
	}
	if len(r.argv) != 3 || strings.Join(r.argv[0], "|") != "sh|-c|echo hi" {
		t.Errorf("-q 2: ran %q", r.argv)
	}

	// watch of procps-ng 4.0.7 ran the command twice for -q 0 and -q -5,
	// as for -q 1.
	for _, q := range []string{"0", "-5", "1"} {
		r = newRunner("hi\n")
		_, _, st = runWatch(context.Background(), r, fakeTerms{}, "-t", "-q", q, "x")
		if len(r.argv) != 2 || st != 0 {
			t.Errorf("-q %s: ran %d times, status %d, want 2 times", q, len(r.argv), st)
		}
	}

	r = newRunner("a\n", "a\n", "b\n", "c\n")
	got, _, st = runWatch(context.Background(), r, fakeTerms{}, "-g", "-t", "-n", "0,5", "-x", "cmd", "x y")
	if got != "a\na\nb\n" || st != 0 || len(r.argv) != 3 || strings.Join(r.argv[0], "|") != "cmd|x y" {
		t.Errorf("-g: got %q, %d, ran %q", got, st, r.argv)
	}
	if want := []time.Duration{500 * time.Millisecond, 500 * time.Millisecond}; !equalDurations(r.clock.sleeps, want) {
		t.Errorf("-g: slept %v, want %v", r.clock.sleeps, want)
	}

	r = newRunner("ok\n", "boom\n")
	r.status = []int{0, 3}
	got, _, st = runWatch(context.Background(), r, fakeTerms{}, "-e", "-b", "-t", "-n", "-1", "x")
	if got != "ok\n\aboom\n" || st != 3 {
		t.Errorf("-e: got %q, %d", got, st)
	}
	if want := []time.Duration{100 * time.Millisecond}; !equalDurations(r.clock.sleeps, want) {
		t.Errorf("-e: slept %v, want %v", r.clock.sleeps, want)
	}

	r = newRunner("x\n")
	r.took = 500 * time.Millisecond
	runWatch(context.Background(), r, fakeTerms{}, "-p", "-q", "1", "-t", "x")
	if want := []time.Duration{1500 * time.Millisecond}; !equalDurations(r.clock.sleeps, want) {
		t.Errorf("-p: slept %v, want %v", r.clock.sleeps, want)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r = newRunner("x\n")
	if _, _, st := runWatch(ctx, r, fakeTerms{}, "x"); st == 0 {
		t.Errorf("a canceled watch exits with status 0")
	}
}

// equalDurations reports whether a and b hold the same durations.
func equalDurations(a, b []time.Duration) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestScreen checks the screen of a terminal: the title, the time and the
// status of the run, the wrapping of long lines, tabs and escapes, and
// the differences of -d.
func TestScreen(t *testing.T) {
	r := newRunner("a\tb\x1b[1mlong line here\nshort\n")
	got, _, st := runWatch(context.Background(), r, fakeTerms{cols: 40, rows: 5}, "-q", "1", "-n", "1", "echo")
	frame := func(sec string) string {
		return "\x1b[H\x1b[2JEvery 1.0s: ec\u2026 Sun Dec  6 12:00:" + sec + " 2026\r\n" +
			strings.Repeat(" ", 26) + "in <0.001s (0)\r\n" +
			"a       b[1mlong line here\r\nshort"
	}
	want := "\x1b[?1049h\x1b[?25l" + frame("00") + frame("01") + "\x1b[?25h\x1b[?1049l"
	if got != want || st != 0 {
		t.Errorf("screen:\ngot  %q, %d\nwant %q", got, st, want)
	}

	r = newRunner("long line here\nend\n")
	got, _, _ = runWatch(context.Background(), r, fakeTerms{cols: 6, rows: 3}, "-t", "-q", "1", "x")
	want = "\x1b[?1049h\x1b[?25l" + strings.Repeat("\x1b[H\x1b[2Jlong l\r\nine he\r\nre", 2) + "\x1b[?25h\x1b[?1049l"
	if got != want {
		t.Errorf("wrap:\ngot  %q\nwant %q", got, want)
	}

	r = newRunner("long line here\nend\n")
	got, _, _ = runWatch(context.Background(), r, fakeTerms{cols: 6, rows: 3}, "-t", "-w", "-f", "-q", "1", "x")
	want = "\x1b[?1049h\x1b[?25l\x1b[H\x1b[2Jlong l\r\nend" + "\r\nlong l\r\nend" + "\x1b[?25h\x1b[?1049l"
	if got != want {
		t.Errorf("-w -f:\ngot  %q\nwant %q", got, want)
	}

	r = newRunner("abc\n", "abd\n")
	got, _, _ = runWatch(context.Background(), r, fakeTerms{cols: 20, rows: 5}, "-t", "-w", "-d", "-q", "1", "x")
	want = "\x1b[?1049h\x1b[?25l\x1b[H\x1b[2Jabc\x1b[H\x1b[2Jab\x1b[7md\x1b[m\x1b[H\x1b[2Jabd\x1b[?25h\x1b[?1049l"
	if got != want {
		t.Errorf("-d:\ngot  %q\nwant %q", got, want)
	}
}

// TestColors checks the control characters of the output. watch of
// procps-ng 4.0.7 showed none of them without -c. With -c it passed the
// sequences of colors to the terminal, and they took no column.
func TestColors(t *testing.T) {
	for _, tt := range []struct {
		args []string
		cols int
		out  string
		want string
	}{
		{nil, 20, "a\x01b\x7fc\x1bd\te\n", "abcd    e"},
		{nil, 20, "\x1b[31mred\x1b[0m x\n", "[31mred[0m x"},
		{[]string{"-c"}, 20, "\x1b[31mred\x1b[0m x\n", "\x1b[31mred\x1b[0m x"},
		// The form of ITU T.416, with colons, which 4.0.8 reads too.
		{[]string{"-c"}, 20, "\x1b[38:5:245mgrey\x1b[0m x\n", "\x1b[38:5:245mgrey\x1b[0m x"},
		{[]string{"-c"}, 6, "\x1b[1;31mabcdef\x1b[m gh\n", "\x1b[1;31mabcdef\x1b[m\r\n gh"},
		{[]string{"-c", "-w"}, 6, "\x1b[1;31mabcdef\x1b[m gh\n", "\x1b[1;31mabcdef\x1b[m"},
		{[]string{"-c"}, 20, "\x1b]0;title\x07ab\n", "]0;titleab"},
		{[]string{"-c", "-C"}, 20, "\x1b[31mred\n", "[31mred"},
	} {
		r := newRunner(tt.out)
		got, _, _ := runWatch(context.Background(), r, fakeTerms{cols: tt.cols, rows: 5}, append(tt.args, "-t", "-q", "1", "x")...)
		frame := "\x1b[H\x1b[2J" + tt.want
		want := "\x1b[?1049h\x1b[?25l" + frame + frame + "\x1b[?25h\x1b[?1049l"
		if got != want {
			t.Errorf("%q of %q:\ngot  %q\nwant %q", tt.args, tt.out, got, want)
		}
	}
}

// TestInterval checks WATCH_INTERVAL, which -n overrides, and the
// intervals that watch of procps-ng 4.0.7 took and refused.
func TestInterval(t *testing.T) {
	for _, tt := range []struct {
		env    []string
		args   []string
		want   time.Duration
		stderr string
	}{
		{[]string{"WATCH_INTERVAL=0.5"}, nil, 500 * time.Millisecond, ""},
		{[]string{"WATCH_INTERVAL=1,5"}, nil, 1500 * time.Millisecond, ""},
		{[]string{"WATCH_INTERVAL=-5"}, nil, 100 * time.Millisecond, ""},
		{[]string{"WATCH_INTERVAL= "}, nil, 100 * time.Millisecond, ""},
		{[]string{"WATCH_INTERVAL=0.5"}, []string{"-n", "3"}, 3 * time.Second, ""},
		{nil, []string{"-n", " "}, 100 * time.Millisecond, ""},
		{[]string{"WATCH_INTERVAL=x"}, nil, 0, "watch: Could not parse interval from WATCH_INTERVAL: 'x': Invalid argument\n"},
		{[]string{"WATCH_INTERVAL=1e3"}, []string{"-h"}, 0, "watch: Could not parse interval from WATCH_INTERVAL: '1e3': Invalid argument\n"},
		{[]string{"WATCH_INTERVAL="}, []string{"-n", "x"}, 0, "watch: Could not parse interval from WATCH_INTERVAL: ''\n"},
		{nil, []string{"-n", ""}, 0, "watch: failed to parse argument: ''\n"},
	} {
		r := newRunner("x\n")
		args := append(append(tt.args, "-t", "-q", "1"), "x")
		_, stderr, st := runWatchEnv(context.Background(), r, fakeTerms{}, tt.env, args...)
		switch {
		case tt.stderr != "":
			if stderr != tt.stderr || st != 1 {
				t.Errorf("%q %q: got %q, %d, want %q", tt.env, tt.args, stderr, st, tt.stderr)
			}
		case stderr != "" || st != 0 || !equalDurations(r.clock.sleeps, []time.Duration{tt.want}):
			t.Errorf("%q %q: slept %v, %q, %d, want %v", tt.env, tt.args, r.clock.sleeps, stderr, st, tt.want)
		}
	}
}

// TestUsage checks the errors that print the usage, and the error of a
// build that cannot run a program.
func TestUsage(t *testing.T) {
	for _, tt := range []struct {
		args   []string
		runner bool
		stderr string
		status int
	}{
		{nil, true, "Try 'watch --help' for more information.\n", 1},
		{[]string{"-n", "1e3", "x"}, true, "watch: failed to parse argument: '1e3': Invalid argument\n", 1},
		{[]string{"-q", "x", "x"}, true, "watch: failed to parse argument: 'x'\n", 1},
		{[]string{"x"}, false, "watch: unable to execute 'sh': " + applet.ErrorText(errors.ErrUnsupported) + "\n", 4},
	} {
		r := newRunner()
		if tt.runner {
			r.outputs = []string{""}
		}
		_, stderr, st := runWatch(context.Background(), r, fakeTerms{}, tt.args...)
		if stderr != tt.stderr || st != tt.status {
			t.Errorf("watch %q: got %q, %d, want %q, %d", tt.args, stderr, st, tt.stderr, tt.status)
		}
	}
}

// blockClock is a clock whose sleep waits for its context to end, so that
// only an event of the terminal ends it. It gives up after two seconds, so
// that a test ends when watch ignores the event.
type blockClock struct{}

func (blockClock) Now() time.Time {
	return time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
}

func (blockClock) Sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(2 * time.Second):
		return nil
	}
}

// TestSession drives watch on a console. A resize ends the wait between
// runs, so that the next run comes at once in the new size, and a stop
// leaves the screen of full-screen programs until watch goes on.
func TestSession(t *testing.T) {
	const wait = 5 * time.Second
	const (
		enter = "\x1b[?1049h\x1b[?25l"
		leave = "\x1b[?25h\x1b[?1049l"
		clear = "\x1b[H\x1b[2J"
	)
	r := newRunner("0123456789abcdefghij\n")
	tty := applettest.NewConsole(applet.WinSize{Cols: 10, Rows: 5})
	var stderr bytes.Buffer
	inv := &applet.Invocation{
		Args: []string{"watch", "-t", "-n", "1", "x"}, Stdin: tty, Stdout: tty, Stderr: &stderr,
		FS: vfs.NewMem(), Dir: "/", Env: applet.Environ{"LC_ALL=C", "TZ=UTC"},
		Host:   applet.Host{Clock: blockClock{}, Terms: tty.Terms},
		Runner: r,
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan applet.Result, 1)
	go func() { done <- Watch.Run(ctx, inv) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(wait):
			t.Error("watch did not end at the end of the test")
		}
	})
	if err := tty.WaitIdle(wait); err != nil {
		t.Fatal(err)
	}
	if got, want := tty.Output(), enter+clear+"0123456789\r\nabcdefghij"; got != want {
		t.Fatalf("first screen:\ngot  %q\nwant %q", got, want)
	}
	// blockClock waits two seconds, so only the resize can run the
	// command again at once.
	start := time.Now()
	tty.Resize(applet.WinSize{Cols: 20, Rows: 5})
	if err := tty.WaitIdle(wait); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(tty.Output(), clear+"0123456789abcdefghij") || time.Since(start) > time.Second {
		t.Errorf("no screen of 20 columns at once after the resize: %q", tty.Output())
	}
	tty.Stop()
	if err := tty.WaitStopped(wait); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(tty.Output(), leave) {
		t.Errorf("watch did not leave the screen before the stop: %q", tty.Output())
	}
	n := len(tty.Output())
	tty.Continue()
	if err := tty.WaitIdle(wait); err != nil {
		t.Fatal(err)
	}
	if got, want := tty.Output()[n:], enter+clear+"0123456789abcdefghij"; got != want {
		t.Errorf("after the stop:\ngot  %q\nwant %q", got, want)
	}
	cancel()
	select {
	case res := <-done:
		done <- res
	case <-time.After(wait):
		t.Fatal("watch did not end at the end of its context")
	}
	if !strings.HasSuffix(tty.Output(), leave) {
		t.Errorf("watch did not leave the screen at its end: %q", tty.Output())
	}
	if tty.Opened() {
		t.Error("the session is still open after the end of watch")
	}
}

// TestNumeric checks the title in a locale with a comma as the decimal sign.
func TestNumeric(t *testing.T) {
	mem := vfs.NewMem()
	applettest.CommaLocale(t, mem)
	for _, seconds := range []string{"0,5", "0.5"} {
		r := newRunner("hi\n")
		var out bytes.Buffer
		inv := &applet.Invocation{
			Args: []string{"watch", "-q", "1", "-n", seconds, "x"}, Stdin: strings.NewReader("\n"), Stdout: &out, Stderr: &out,
			FS: mem, Dir: "/", Env: append(applet.Environ{"LC_ALL=C", "TZ=UTC"}, applettest.NumericEnv(mem)...),
			Host: applet.Host{Clock: r.clock}, Runner: r,
		}
		st := Watch.Run(context.Background(), inv).Status
		if !strings.HasPrefix(out.String(), "Every 0,5s: x") || st != 0 {
			t.Errorf("-n %s: got %q, %d", seconds, out.String(), st)
		}
	}
}
