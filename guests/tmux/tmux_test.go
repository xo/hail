//go:build !tinygo && !js && !wasip1

package tmux

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
)

// TestMain runs the guest in a copy of the test binary, as hail does: under
// the name tmux with every argument, or with the option --applet=tmux.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && filepath.Base(os.Args[0]) == "tmux" {
		applet.MainArgs(Tmux, os.Args, true)
	}
	if len(os.Args) > 1 && os.Args[1] == "--applet=tmux" {
		applet.MainArgs(Tmux, append([]string{"tmux"}, os.Args[2:]...), false)
	}
	os.Exit(m.Run())
}

func TestArguments(t *testing.T) {
	self := []string{"/bin/hail", "--applet=tmux"}
	for _, test := range []struct {
		name       string
		args, self []string
		want       []string
	}{
		{"user", []string{"tmux", "ls"}, self, []string{"tmux", "ls"}},
		{"no arguments", []string{"tmux"}, self, []string{"tmux"}},
		{"server on Unix", []string{"tmux", "--applet=tmux", "\x01server", "(s)"}, self, []string{"tmux", "\x01server", "(s)"}},
		{"option later", []string{"tmux", "new", "--applet=tmux"}, self, []string{"tmux", "new", "--applet=tmux"}},
		{"no self", []string{"tmux", "--applet=tmux"}, nil, []string{"tmux", "--applet=tmux"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			before := slices.Clone(test.args)
			if got := arguments(test.args, test.self); !slices.Equal(got, test.want) {
				t.Errorf("arguments(%q) = %q, want %q", test.args, got, test.want)
			}
			if !slices.Equal(test.args, before) {
				t.Errorf("arguments changed its argument to %q", test.args)
			}
		})
	}
}

func TestEnvironment(t *testing.T) {
	const hail = `C:\bin\hail.exe`
	for _, test := range []struct {
		name, goos, hail string
		env, want        []string
	}{
		{"Unix", "linux", "/bin/hail", []string{"A=1"}, []string{"A=1"}},
		{"Windows without SHELL", "windows", hail, []string{"A=1"}, []string{"A=1", "SHELL=" + hail}},
		{"Windows with a program", "windows", hail, []string{`SHELL=C:\Git\bash.exe`}, []string{`SHELL=C:\Git\bash.exe`}},
		{"Windows with a path of the shell", "windows", hail, []string{"Shell=/bin/bash", "A=1"}, []string{"A=1", "SHELL=" + hail}},
		{"Windows with an empty SHELL", "windows", hail, []string{"SHELL="}, []string{"SHELL=" + hail}},
		{"Windows without hail", "windows", "", []string{"A=1"}, []string{"A=1"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := environment(test.goos, test.env, test.hail); !slices.Equal(got, test.want) {
				t.Errorf("environment = %q, want %q", got, test.want)
			}
		})
	}
}

func TestOnlyAsProcess(t *testing.T) {
	var stderr bytes.Buffer
	res := run(context.Background(), &applet.Invocation{Args: []string{"tmux"}, Stderr: &stderr})
	if want := "tmux: runs only as a process of its own\n"; res.Status != 126 || stderr.String() != want {
		t.Errorf("status %d, message %q, want 126 and %q", res.Status, stderr.String(), want)
	}
}

// wait is how long the test waits for the server, and poll how often it looks.
const (
	wait = 15 * time.Second
	poll = 50 * time.Millisecond
)

// TestServer starts a server from the guest, and checks that it goes on after
// its client, runs a pane, and ends.
func TestServer(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// The path of a socket is short, and t.TempDir gives a long one.
	base := ""
	if runtime.GOOS != "windows" {
		base = "/tmp"
	}
	dir, err := os.MkdirTemp(base, "htm")
	if err != nil {
		t.Fatal(err)
	}
	env := slices.DeleteFunc(os.Environ(), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return name == "TMUX" || name == "TMUX_PANE" || name == "SHELL" || name == "HOME"
	})
	env = append(env, "TMUX_TMPDIR="+dir, "HOME="+dir, "LANG=C.UTF-8")
	if runtime.GOOS != "windows" {
		env = append(env, "SHELL=/bin/sh")
	}
	// A pane whose program ended stays, so that the server goes on.
	config := filepath.Join(dir, "tmux.conf")
	if err := os.WriteFile(config, []byte("set -g remain-on-exit on\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	tmux := func(args ...string) (string, error) {
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, exe, append([]string{"--applet=tmux", "-f", config}, args...)...)
		cmd.Env = env
		cmd.WaitDelay = time.Second
		out, err := cmd.CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	must := func(args ...string) string {
		t.Helper()
		out, err := tmux(args...)
		if err != nil {
			t.Fatalf("tmux %q: %v: %s", args, err, out)
		}
		return out
	}
	t.Cleanup(func() {
		_, _ = tmux("kill-server")
		_ = os.RemoveAll(dir)
	})

	// Each system has this program, and it needs no shell.
	must("new-session", "-d", "-s", "one", "-x", "80", "-y", "24", exe, "--applet=tmux", "-V")
	if runtime.GOOS == "windows" {
		if got := must("display-message", "-p", "#{default-shell}"); !strings.EqualFold(got, exe) {
			t.Errorf("default-shell is %q, want %q", got, exe)
		}
	}
	// The text can be in the history, because tmux adds a line to a pane whose
	// program ended.
	want, got := must("-V"), ""
	for end := time.Now().Add(wait); !strings.Contains(got, want) && time.Now().Before(end); time.Sleep(poll) {
		got = must("capture-pane", "-p", "-S", "-", "-t", "one")
	}
	if !strings.Contains(got, want) {
		t.Errorf("the pane shows %q, want %q", got, want)
	}
	if got := must("list-sessions", "-F", "#{session_name}"); got != "one" {
		t.Errorf("the sessions are %q, want one", got)
	}
	must("kill-server")
	for end := time.Now().Add(wait); time.Now().Before(end); time.Sleep(poll) {
		if _, err := tmux("list-sessions"); err != nil {
			return
		}
	}
	t.Error("the server goes on after kill-server")
}
