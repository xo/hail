package less

import (
	"bytes"
	"context"
	"io"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of less and compares the answers with less
// 710.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Less)
}

// blockTTY is a terminal whose reads wait until it closes, as a terminal
// on which nobody types.
type blockTTY struct {
	mu     sync.Mutex
	out    bytes.Buffer
	closed chan struct{}
	once   sync.Once
}

func newBlockTTY() *blockTTY {
	return &blockTTY{closed: make(chan struct{})}
}

// Read waits until the terminal closes, and then gives EIO, as a terminal
// that hung up.
func (b *blockTTY) Read([]byte) (int, error) {
	<-b.closed
	return 0, syscall.EIO
}

func (b *blockTTY) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.out.Write(p)
}

func (b *blockTTY) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.out.String()
}

func (b *blockTTY) close() {
	b.once.Do(func() { close(b.closed) })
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

// startLess runs less with the arguments args on a terminal of 10 rows on
// which nobody types, with the standard input stdin. It returns the
// terminal, the cancel of the context, and the channel of the result.
func startLess(t *testing.T, args []string, stdin io.Reader) (*blockTTY, context.CancelFunc, chan applet.Result) {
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
	tty := newBlockTTY()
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
	inv.Host.Terms = applettest.NewTerms(applet.WinSize{Rows: 10, Cols: 40}, tty)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan applet.Result, 1)
	go func() { done <- Less.Run(ctx, inv) }()
	t.Cleanup(func() {
		cancel()
		tty.close()
	})
	return tty, cancel, done
}

// waitOutput waits until the terminal shows want, for at most five
// seconds.
func waitOutput(t *testing.T, tty *blockTTY, want string) {
	t.Helper()
	for range 500 {
		if strings.Contains(tty.String(), want) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("the terminal does not show %q: %q", want, tty.String())
}

// waitResult waits for the end of less, for at most five seconds.
func waitResult(t *testing.T, done chan applet.Result) applet.Result {
	t.Helper()
	select {
	case res := <-done:
		return res
	case <-time.After(5 * time.Second):
		t.Fatal("less did not end after the end of its context")
	}
	return applet.Result{}
}

// TestContextEndsWaitForKey checks that the end of the context ends a
// wait for a key, which the task of the keyboard does.
func TestContextEndsWaitForKey(t *testing.T) {
	tty, cancel, done := startLess(t, []string{"f"}, strings.NewReader(""))
	waitOutput(t, tty, "line i")
	cancel()
	if res := waitResult(t, done); res.Status != 1 {
		t.Errorf("status = %d, want 1", res.Status)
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
	tty.close()
	if res := waitResult(t, done); res.Status != statusHangup {
		t.Errorf("status = %d, want %d", res.Status, statusHangup)
	}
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
