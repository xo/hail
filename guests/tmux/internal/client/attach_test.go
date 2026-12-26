package client_test

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xo/hail/guests/tmux/internal/char"
	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/input"
	"github.com/xo/hail/guests/tmux/internal/options"
	"github.com/xo/hail/guests/tmux/internal/pty"
	"github.com/xo/hail/guests/tmux/internal/screen"
)

var tmuxPath = flag.String("client.tmux", "", "the `file` of the tmux for TestAttach, which builds one without it")

// testTerminal is the terminal of a user: a pseudo-terminal, and the screen that
// the output makes.
type testTerminal struct {
	*pty.Terminal
	ended chan pty.Status

	mu     sync.Mutex
	screen *screen.Screen
	parser *input.Parser
	raw    []byte
}

// noTimers is for a parser that waits for nothing.
type noTimers struct{}

func (noTimers) Now() time.Time                        { return time.Now() }
func (noTimers) StartTimer(input.Timer, time.Duration) {}
func (noTimers) StopTimer(input.Timer)                 {}

func startTerminal(t *testing.T, c pty.Command) *testTerminal {
	t.Helper()
	p, err := pty.Start(c)
	if err != nil {
		t.Fatal(err)
	}
	g := options.NewGlobals(&options.Host{})
	shared := &screen.Shared{Pool: grid.NewPool(char.NewTable(), time.Now()), Links: grid.NewLinkPool()}
	tt := &testTerminal{
		Terminal: p, ended: make(chan pty.Status, 1), screen: shared.New(int(c.Size.Cols), int(c.Size.Rows), 0),
		parser: input.New(input.Config{Server: g.Server, Pane: g.Window, Timers: noTimers{}}),
	}
	go func() {
		b := make([]byte, 4096)
		for {
			n, err := p.Read(b)
			if err != nil {
				return
			}
			tt.mu.Lock()
			tt.raw = append(tt.raw, b[:n]...)
			tt.parser.ParseScreen(tt.screen, b[:n])
			tt.mu.Unlock()
			// The console of Windows waits for this answer at its start.
			if bytes.Contains(b[:n], []byte("\x1b[c")) {
				_, _ = p.Write([]byte("\x1b[?62;22c"))
			}
		}
	}()
	go func() {
		st, err := p.Wait()
		if err != nil {
			t.Error(err)
		}
		tt.ended <- st
	}()
	t.Cleanup(func() { _ = p.Close() })
	return tt
}

func (tt *testTerminal) lines() []string {
	tt.mu.Lock()
	defer tt.mu.Unlock()
	l := make([]string, 0, tt.screen.SY())
	for y := range tt.screen.SY() {
		l = append(l, strings.TrimRight(tt.screen.Grid.StringCells(0, tt.screen.Grid.HSize+y, tt.screen.SX(), nil, 0, nil), " "))
	}
	return l
}

// wait waits until ok accepts a line of the screen.
func (tt *testTerminal) wait(t *testing.T, what string, ok func(y int, line string) bool) {
	t.Helper()
	for range 1000 {
		for y, line := range tt.lines() {
			if ok(y, line) {
				t.Logf("found %s", what)
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	tt.mu.Lock()
	raw := tt.raw[max(0, len(tt.raw)-2000):]
	tt.mu.Unlock()
	t.Fatalf("the screen has no %s:\n%s\nthe last output is %q", what, strings.Join(tt.lines(), "\n"), raw)
}

func (tt *testTerminal) keys(t *testing.T, s string) {
	t.Helper()
	if _, err := tt.Write([]byte(s)); err != nil {
		t.Fatal(err)
	}
}

func (tt *testTerminal) end(t *testing.T) {
	t.Helper()
	select {
	case st := <-tt.ended:
		if st != (pty.Status{}) {
			t.Errorf("the client ended with %+v", st)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the client did not end")
	}
}

// TestAttach uses this tmux as a user does: it attaches in a pseudo-terminal,
// types, changes the size, detaches and attaches again. On Windows, it is the
// test of the client that keeps its console.
func TestAttach(t *testing.T) {
	t.Parallel()
	dir, err := os.MkdirTemp("", "attach") //nolint:usetesting // t.TempDir is too long for a socket on macOS
	if err != nil {
		t.Fatal(err)
	}
	path := *tmuxPath
	if path != "" {
		if path, err = filepath.Abs(path); err != nil {
			t.Fatal(err)
		}
	} else {
		path = filepath.Join(dir, "tmux.exe")
		if out, err := exec.Command("go", "build", "-o", path, "../../../../cmd/tmux").CombinedOutput(); err != nil {
			t.Fatalf("building tmux: %v: %s", err, out)
		}
	}
	env := []string{"LC_ALL=C.UTF-8"}
	if runtime.GOOS != "windows" { // which has a default (D115)
		env = append(env, "TERM=xterm-256color")
	}
	for _, v := range os.Environ() {
		switch name, _, _ := strings.Cut(v, "="); strings.ToUpper(name) {
		case "TERM", "LC_ALL", "TMUX", "TMUX_PANE", "TMUX_TMPDIR":
		default:
			env = append(env, v)
		}
	}
	flags := []string{"-S", filepath.Join(dir, "s"), "-f", os.DevNull}
	run := func(args ...string) string {
		c := exec.Command(path, append(flags, args...)...)
		c.Env, c.Dir = env, dir
		out, err := c.CombinedOutput()
		if err != nil {
			return fmt.Sprintf("%v: %s", err, out)
		}
		return strings.TrimSpace(string(out))
	}
	t.Cleanup(func() {
		run("kill-server")
		// Windows deletes no program that runs.
		for range 100 {
			if err = os.RemoveAll(dir); err == nil {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Log(err)
	})
	attach := func(args ...string) *testTerminal {
		return startTerminal(t, pty.Command{
			// OpenBSD finds a program only by the name that started it, and has a
			// tmux of its own, so the name is the whole path.
			Path: path, Args: append(append([]string{path}, flags...), args...), Dir: dir, Env: env, Size: pty.Size{Cols: 80, Rows: 24},
		})
	}
	is := func(want string) func(int, string) bool {
		return func(_ int, line string) bool { return line == want }
	}
	has := func(want string) func(int, string) bool {
		return func(_ int, line string) bool { return strings.Contains(line, want) }
	}

	shell := []string{"/bin/sh"}
	if runtime.GOOS == "windows" {
		shell = []string{filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe"), "/q", "/k"}
	}
	tt := attach(append([]string{"new-session", "-s", "work"}, shell...)...)
	tt.wait(t, "status line", func(y int, line string) bool { return y == 23 && strings.HasPrefix(line, "[work] 0:") })
	tt.keys(t, "echo m4rk\r")
	tt.wait(t, "output of the command", is("m4rk"))
	if got := run("list-clients", "-F", "#{client_width}x#{client_height} #{client_termname}"); got != "80x24 xterm-256color" {
		t.Errorf("list-clients prints %q", got)
	}

	if err := tt.SetSize(pty.Size{Cols: 100, Rows: 30}); err != nil {
		t.Fatal(err)
	}
	tt.mu.Lock()
	tt.screen.Resize(100, 30, false)
	tt.mu.Unlock()
	tt.wait(t, "status line after the change of the size", func(y int, line string) bool { return y == 29 && strings.HasPrefix(line, "[work] 0:") })
	if got := run("display-message", "-p", "-t", "work", "#{window_width}x#{window_height}"); got != "100x29" {
		t.Errorf("the window has the size %q", got)
	}

	tt.keys(t, "\x02")
	tt.keys(t, "d")
	tt.wait(t, "message of the client", has("[detached (from session work)]"))
	tt.end(t)
	if got := run("list-sessions", "-F", "#{session_name} #{session_attached}"); got != "work 0" {
		t.Errorf("list-sessions prints %q", got)
	}

	tt = attach("attach-session", "-t", "work")
	tt.wait(t, "output from before", is("m4rk"))
	tt.keys(t, "exit\r")
	tt.wait(t, "last message of the client", has("[exited]"))
	tt.end(t)
}
