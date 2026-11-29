package main

import (
	"bytes"
	"io/fs"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xo/hail/console"
	"github.com/xo/hail/vfs"
)

// hostedScreen collects what a hosted shell shows.
type hostedScreen struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *hostedScreen) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

func (s *hostedScreen) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

// hosted is a shell that runs for a host page, as main_js.go starts one.
type hosted struct {
	t      *testing.T
	scr    *hostedScreen
	c      *console.Console
	files  *vfs.Mem
	status chan int
}

// skipHostedOnWindows skips a test of the hosted shell on Windows. A host
// page runs the browser build, whose files have the paths of Unix, such as
// /tmp. A build for Windows reads a path by the rules of Windows, where /tmp
// has no volume and is not absolute, and no host page runs it.
func skipHostedOnWindows(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("a hosted shell runs in the browser build, with the paths of Unix")
	}
}

// startHosted starts a hosted shell with the command line args.
func startHosted(t *testing.T, args ...string) *hosted {
	t.Helper()
	skipHostedOnWindows(t)
	h := &hosted{t: t, scr: new(hostedScreen), files: vfs.NewMem(), status: make(chan int, 1)}
	h.c = console.New(h.scr, 80, 24)
	cfg := hostConfig{
		Args:    args,
		Env:     []string{"HOME=/home/user", "PS1=$ ", "TERM=xterm-256color"},
		Files:   h.files,
		Console: h.c,
	}
	go func() { h.status <- runHosted(cfg) }()
	t.Cleanup(h.c.Close)
	return h
}

// waitFor waits until the screen holds want after the first from bytes,
// and returns the length of the screen then.
func (h *hosted) waitFor(from int, want string) int {
	h.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		s := h.scr.String()
		if i := strings.Index(s[min(from, len(s)):], want); i >= 0 {
			return from + i + len(want)
		}
		time.Sleep(5 * time.Millisecond)
	}
	h.t.Fatalf("the screen does not show %q after byte %d: %q", want, from, h.scr.String())
	return 0
}

// wait returns the exit status of the shell.
func (h *hosted) wait() int {
	h.t.Helper()
	select {
	case st := <-h.status:
		return st
	case <-time.After(20 * time.Second):
		h.t.Fatalf("the shell did not end: %q", h.scr.String())
		return 0
	}
}

func TestHostedInteractive(t *testing.T) {
	h := startHosted(t)
	at := h.waitFor(0, "$ ")
	h.c.Input([]byte("f() { echo \"f:$1\"; }; f hi | while read l; do echo \"<$l>\"; done\r"))
	at = h.waitFor(at, "<f:hi>\r\n")
	at = h.waitFor(at, "$ ")
	// A builtin reads a line from the terminal, which echoes it.
	h.c.Input([]byte("read x; echo \"got $x\"\r"))
	time.Sleep(50 * time.Millisecond)
	h.c.Input([]byte("abc\r"))
	at = h.waitFor(at, "abc\r\ngot abc\r\n")
	at = h.waitFor(at, "$ ")
	h.c.Input([]byte("exit 3\r"))
	if st := h.wait(); st != 3 {
		t.Errorf("status = %d, want 3", st)
	}
}

func TestHostedInterrupt(t *testing.T) {
	h := startHosted(t)
	at := h.waitFor(0, "$ ")
	h.c.Input([]byte("while :; do :; done; echo after\r"))
	time.Sleep(100 * time.Millisecond)
	h.c.Input([]byte{0x03})
	at = h.waitFor(at, "^C")
	at = h.waitFor(at, "$ ")
	h.c.Input([]byte("echo $?\r"))
	h.waitFor(at, "130\r\n")
	if strings.Contains(h.scr.String(), "after\r\n") {
		t.Errorf("the list went on after Ctrl-C: %q", h.scr.String())
	}
	h.c.Close()
	h.wait()
}

func TestHostedCommand(t *testing.T) {
	h := startHosted(t, "hail", "-c", `echo one > f; echo two >> f; while read l; do echo "[$l]"; done < f; cd /; pwd; nosuch; echo "st=$?"`)
	if st := h.wait(); st != 0 {
		t.Errorf("status = %d, want 0", st)
	}
	out := h.scr.String()
	for _, want := range []string{"[one]\r\n[two]\r\n/\r\n", "nosuch: command not found\r\n", "st=127\r\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("screen = %q, want it to hold %q", out, want)
		}
	}
	// The file is in the memory of the file system, in the directory of
	// $HOME.
	data, err := fs.ReadFile(h.files, "home/user/f")
	if err != nil || string(data) != "one\ntwo\n" {
		t.Errorf("home/user/f = %q, %v, want %q", data, err, "one\ntwo\n")
	}
}

func TestWriteFile(t *testing.T) {
	skipHostedOnWindows(t)
	m := vfs.NewMem()
	if err := writeFile(m, "/a/b/c.sh", []byte("echo hi\n")); err != nil {
		t.Fatal(err)
	}
	data, err := fs.ReadFile(m, "a/b/c.sh")
	if err != nil || string(data) != "echo hi\n" {
		t.Errorf("a/b/c.sh = %q, %v", data, err)
	}
	if err := mkdirAll(m, "/a/b/c.sh/d"); err == nil {
		t.Error("mkdirAll under a file did not fail")
	}
}
