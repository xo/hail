//go:build unix && !tinygo

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// tmuxWait is how long a test waits for a pane or for the end of a server, and
// tmuxPoll how often it looks.
const (
	tmuxWait = 30 * time.Second
	tmuxPoll = 20 * time.Millisecond
)

// tmuxPane is the program of the pane. It ends by itself, and the server ends
// with its last pane, so nothing stays when the test binary stops too early.
const tmuxPane = `PATH=/usr/bin:/bin; echo "pane $((6 * 7))"; exec sleep 120`

// tmuxEnv returns the environment of a tmux in the directory dir, with more
// variables. It names no tmux of the user.
func tmuxEnv(dir string, more ...string) []string {
	return append([]string{"HOME=" + dir, "TERM=xterm", "LC_ALL=C.UTF-8", "SHELL=/bin/sh"}, more...)
}

// checkTmux starts a server on a socket of its own, reads the pane of its
// session and ends the server. tmux runs one command line of tmux. The server
// must live longer than each of these processes.
func checkTmux(t *testing.T, tmux func(args ...string) run) {
	t.Helper()
	if r := tmux("-V"); r.stdout != "tmux next-3.9\n" || r.stderr != "" || r.code() != 0 {
		t.Fatalf("tmux -V = %q, %d, stderr %q", r.stdout, r.code(), r.stderr)
	}
	// The path of a socket is short, and t.TempDir gives a long one.
	dir, err := os.MkdirTemp("/tmp", "hail")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Error(err)
		}
	})
	socket := filepath.Join(dir, "s")
	server := func(args ...string) run {
		return tmux(append([]string{"-S", socket, "-f", "/dev/null"}, args...)...)
	}
	must := func(args ...string) string {
		t.Helper()
		r := server(args...)
		if r.code() != 0 || r.stderr != "" {
			t.Fatalf("tmux %q = %q, %d, stderr %q", args, r.stdout, r.code(), r.stderr)
		}
		return r.stdout
	}
	// This runs before the folder of the socket goes away, also after a failure.
	t.Cleanup(func() { server("kill-server") })

	must("new-session", "-d", "-s", "one", "-x", "80", "-y", "24", tmuxPane)
	if got := must("list-sessions", "-F", "#{session_name} #{socket_path}"); got != "one "+socket+"\n" {
		t.Errorf("the sessions are %q", got)
	}
	const want = "pane 42\n"
	got := ""
	for end := time.Now().Add(tmuxWait); time.Now().Before(end); time.Sleep(tmuxPoll) {
		if got = must("capture-pane", "-p", "-t", "one"); strings.HasPrefix(got, want) {
			break
		}
	}
	if !strings.HasPrefix(got, want) {
		t.Errorf("the pane shows %q, want %q", got, want)
	}
	must("kill-server")
	// The client can end before the server does, and a new one can still reach it.
	gone := "no server running on " + socket + "\n"
	var r run
	for end := time.Now().Add(tmuxWait); time.Now().Before(end); time.Sleep(tmuxPoll) {
		if r = server("list-sessions"); r.stderr == gone {
			break
		}
	}
	if r.code() != 1 || r.stderr != gone {
		t.Errorf("after kill-server: status %d, stderr %q, want 1 and %q", r.code(), r.stderr, gone)
	}
}
