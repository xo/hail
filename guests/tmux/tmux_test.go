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
	"github.com/xo/hail/vfs"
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

// TestWithShell gives the variable SHELL the program that the guest needs on
// Windows.
func TestWithShell(t *testing.T) {
	const hail = `C:\bin\hail.exe`
	for _, test := range []struct {
		name, hail string
		env, want  []string
	}{
		{"no SHELL", hail, []string{"A=1"}, []string{"A=1", "SHELL=" + hail}},
		{"a program", hail, []string{`SHELL=C:\Git\bash.exe`}, []string{`SHELL=C:\Git\bash.exe`}},
		{"a path of the shell", hail, []string{"Shell=/bin/bash", "A=1"}, []string{"A=1", "SHELL=" + hail}},
		{"an empty SHELL", hail, []string{"SHELL="}, []string{"SHELL=" + hail}},
		{"no hail", "", []string{"A=1"}, []string{"A=1"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := withShell(test.env, test.hail); !slices.Equal(got, test.want) {
				t.Errorf("withShell = %q, want %q", got, test.want)
			}
		})
	}
}

// TestNative turns the environment of the shell on Windows back into that of
// Windows.
func TestNative(t *testing.T) {
	const temp = `C:\Users\me\AppData\Local\Temp`
	m := vfs.MSYS{Root: `C:\hail`, Mounts: []vfs.Mount{{Path: "/tmp", Native: temp}}}
	dir, env := native(m, "/c/work", []string{
		"PATH=/c/bin:/d/Tools", "HOME=/c/Users/me", "TEMP=/tmp", "TMP=/tmp/x", "SHELL=/bin/bash",
		"LOCALAPPDATA=" + `C:\Users\me\AppData\Local`, "A=/c/x", "=C:=C:\\work", "EMPTY=",
	})
	if want := `C:\work`; dir != want {
		t.Errorf("the directory is %q, want %q", dir, want)
	}
	want := []string{
		`PATH=C:\bin;D:\Tools`, `HOME=C:\Users\me`, "TEMP=" + temp, "TMP=" + temp + `\x`, "SHELL=/bin/bash",
		"LOCALAPPDATA=" + `C:\Users\me\AppData\Local`, "A=/c/x", "=C:=C:\\work", "EMPTY=",
	}
	if !slices.Equal(env, want) {
		t.Errorf("the environment is\n%q, want\n%q", env, want)
	}
	if dir, _ := native(m, `//server/share`, nil); dir != `\\server\share` {
		t.Errorf("the directory is %q", dir)
	}
}

func TestOnlyAsProcess(t *testing.T) {
	var stderr bytes.Buffer
	res := run(context.Background(), &applet.Invocation{Args: []string{"tmux"}, Stderr: &stderr})
	if want := "tmux: runs only as a process of its own\n"; res.Status != 126 || stderr.String() != want {
		t.Errorf("status %d, message %q, want 126 and %q", res.Status, stderr.String(), want)
	}
}

// TestOnlyFiles checks that the guest refuses a stream that is not a file,
// because the client passes its streams to the server.
func TestOnlyFiles(t *testing.T) {
	var stderr bytes.Buffer
	inv := &applet.Invocation{Args: []string{"tmux"}, Whole: true, Stdin: os.Stdin, Stdout: os.Stdout, Stderr: &stderr}
	res := run(context.Background(), inv)
	if want := "tmux: descriptor 2 is not a file\n"; res.Status != 1 || stderr.String() != want {
		t.Errorf("status %d, message %q, want 1 and %q", res.Status, stderr.String(), want)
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
		// The path of the test can hold a short name, such as RUNNER~1.
		want := exe
		if long, err := filepath.EvalSymlinks(exe); err == nil {
			want = long
		}
		if got := must("display-message", "-p", "#{default-shell}"); !strings.EqualFold(got, want) {
			t.Errorf("default-shell is %q, want %q", got, want)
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
