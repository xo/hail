//go:build ((linux && !wasip2) || darwin || freebsd || netbsd || openbsd || windows) && !tinygo

package applet

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xo/hail/guests/tmux/ptytest"
	"github.com/xo/hail/vfs"
)

// asSession is the variable that makes the test binary run sessionProgram.
const asSession = "HAIL_TEST_SESSION"

// sessionWait is the time that a test of a session waits for the other side.
const sessionWait = 30 * time.Second

// sessionProgram asks for lines on /dev/tty, as a prompt for a password does,
// and then for a key through the standard error, as more does.
func sessionProgram() error {
	ctx := context.Background()
	fsys, name, err := vfs.OS().Resolve("/dev/tty")
	if err != nil {
		return err
	}
	f, err := vfs.OpenFile(fsys, name, vfs.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	inv := &Invocation{Host: Host{Terms: systemTerminals{}}}
	for _, step := range []struct {
		name  string
		in    any
		mode  Mode
		count int
	}{
		{"lines", f, Mode{Echo: true, Lines: true, Signals: true, Newline: true, Flow: true}, 1},
		{"rest", f, Mode{Lines: true, Signals: true, Newline: true, Flow: true}, 2},
		{"stderr", os.Stderr, Mode{Signals: true, Newline: true, Flow: true}, 1},
	} {
		s, err := inv.OpenSession(step.in, f)
		if err != nil {
			return fmt.Errorf("%s: %w", step.name, err)
		}
		if err := s.SetMode(step.mode); err != nil {
			return fmt.Errorf("%s: %w", step.name, err)
		}
		if ws, err := s.Size(); err != nil || ws.Cols != 80 || ws.Rows != 24 {
			return fmt.Errorf("%s: the size is %v, %w", step.name, ws, err)
		}
		fmt.Fprintf(f, "%s:\n", step.name)
		for n := 0; n < step.count; {
			ev, err := s.Next(ctx, sessionWait)
			if err != nil {
				return fmt.Errorf("%s: %w", step.name, err)
			}
			if ev.Kind == EventResize {
				continue
			}
			n++
			fmt.Fprintf(f, "%s=%v%q\n", step.name, ev.Kind, ev.Input)
		}
		if err := s.Close(); err != nil {
			return fmt.Errorf("%s: %w", step.name, err)
		}
	}
	return nil
}

// TestSessionTerminal reads lines and keys through sessions in a terminal: a
// line with its echo and a character that the user removes, a line that the
// user typed before the program asked for it, the end of the input, and a key
// through the standard error.
func TestSessionTerminal(t *testing.T) {
	if os.Getenv(asSession) == "1" {
		if err := sessionProgram(); err != nil {
			fmt.Println("failed:", err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	self, err := os.Executable()
	if err != nil {
		t.Skip(err)
	}
	p, err := ptytest.Start(ptytest.Command{
		Path: self, Args: []string{self, "-test.run=^TestSessionTerminal$"},
		Env: append(os.Environ(), asSession+"=1"), Size: ptytest.Size{Cols: 80, Rows: 24},
	})
	if err != nil {
		t.Skipf("the system gives no terminal: %v", err)
	}
	t.Cleanup(func() { _ = p.Close() })
	var mu sync.Mutex
	var text strings.Builder
	go func() {
		b := make([]byte, 4096)
		for {
			n, err := p.Read(b)
			mu.Lock()
			text.Write(b[:n])
			mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	shown := func() string {
		mu.Lock()
		defer mu.Unlock()
		return text.String()
	}
	for _, step := range []struct{ show, keys string }{
		{"lines:", "abX\x7fc\rsecret\r"},
		{`lines=input"abc\n"`, ""},
		{`rest=input"secret\n"`, "\x04"},
		{"stderr:", "k"},
		{`stderr=input"k"`, ""},
	} {
		end := time.Now().Add(sessionWait)
		for !strings.Contains(shown(), step.show) {
			if time.Now().After(end) || strings.Contains(shown(), "failed:") {
				t.Fatalf("the terminal does not show %q: %q", step.show, shown())
			}
			time.Sleep(10 * time.Millisecond)
		}
		if step.keys == "" {
			// The program can have ended, and its terminal then takes no key.
			continue
		}
		if _, err := p.Write([]byte(step.keys)); err != nil {
			t.Fatal(err)
		}
	}
	if st, err := p.Wait(); err != nil || !st.Success() {
		t.Errorf("the program ended with %v, %v: %q", st, err, shown())
	}
	if !strings.Contains(shown(), "rest=hangup") {
		t.Errorf("the input did not end: %q", shown())
	}
	// The first line comes with its echo. A console of Windows can show only the
	// text that is left after the user removed a character.
	if strings.Count(shown(), "ab") < 2 {
		t.Errorf("the terminal shows no echo: %q", shown())
	}
	// The kernel of Unix echoes the second line at once, because the user typed
	// it before the program turned the echo off. Windows echoes it never.
	if runtime.GOOS == "windows" && strings.Count(shown(), "secret") != 1 {
		t.Errorf("the terminal shows the line without an echo: %q", shown())
	}
}
