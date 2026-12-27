// pty starts a program with os/exec, which starts none under TinyGo.

//go:build (unix || windows) && !tinygo

package manual

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/less"
	"github.com/xo/hail/guests/tmux/internal/pty"
)

// asPager is the variable that makes this test binary run less on the manual.
const asPager = "HAIL_TEST_MANUAL_PAGER"

func TestMain(m *testing.M) {
	if os.Getenv(asPager) == "1" {
		text, err := Text()
		if err != nil {
			panic(err)
		}
		applet.MainArgs(&applet.Command{Name: "less", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
			inv.Stdin = strings.NewReader(text)
			return less.Less.Run(ctx, inv)
		}}, []string{"less", "-R"}, false)
	}
	os.Exit(m.Run())
}

// TestPager shows the manual in less on a terminal of each system, without a
// database of terminals and with a standard input that is no terminal. less must
// read its keys from the terminal, which is a console on Windows.
func TestPager(t *testing.T) {
	t.Parallel()
	self, err := os.Executable()
	if err != nil {
		t.Skip(err)
	}
	env := []string{asPager + "=1", "TERM=xterm-hail-test", "HOME=" + t.TempDir()}
	for _, name := range []string{"SystemRoot", "TEMP"} {
		if v := os.Getenv(name); v != "" {
			env = append(env, name+"="+v)
		}
	}
	tty, err := pty.Start(pty.Command{Path: self, Args: []string{self}, Env: env, Size: pty.Size{Cols: 80, Rows: 24}})
	if err != nil {
		t.Fatal(err)
	}
	defer tty.Close()
	// The channel holds more than less writes in this test.
	output := make(chan string, 1<<12)
	go func() {
		defer close(output)
		b := make([]byte, 4096)
		for range cap(output) {
			n, err := tty.Read(b)
			output <- string(b[:n])
			if err != nil {
				return
			}
		}
	}()
	limit := time.After(30 * time.Second)
	var all string
	for _, step := range []struct{ want, send string }{
		{"SYNOPSIS", "/^DIFFERENCES\r"}, {"wrote", "q"},
	} {
		for !strings.Contains(all, step.want) {
			select {
			case s, ok := <-output:
				if !ok {
					t.Fatalf("less ended before it showed %q: %q", step.want, all)
				}
				all += s
			case <-limit:
				t.Fatalf("less did not show %q: %q", step.want, all)
			}
		}
		if _, err := tty.Write([]byte(step.send)); err != nil {
			t.Fatal(err)
		}
	}
	ended := make(chan pty.Status, 1)
	go func() {
		st, err := tty.Wait()
		if err != nil {
			t.Error(err)
		}
		ended <- st
	}()
	select {
	case st := <-ended:
		if !st.Success() {
			t.Errorf("less ended with %v", st)
		}
	case <-limit:
		t.Fatal("less did not end after the key q")
	}
}
