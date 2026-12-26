//go:build unix

package client

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xo/hail/guests/tmux/internal/flags"
	"github.com/xo/hail/guests/tmux/internal/proto"
	served "github.com/xo/hail/guests/tmux/internal/server"
	"github.com/xo/hail/guests/tmux/internal/term"
)

// testConsole is a console in memory.
type testConsole struct {
	input chan consoleRead
	stop  chan struct{}

	mu      sync.Mutex
	size    term.Size
	out     bytes.Buffer
	log     []string // the calls of Start, Stop and Close
	blocked sync.Mutex
}

func (c *testConsole) Size() (term.Size, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.size, nil
}

func (c *testConsole) note(s string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.log = append(c.log, s)
	return nil
}

func (c *testConsole) Start() error { c.stop = make(chan struct{}); return c.note("start") }
func (c *testConsole) Stop() error  { close(c.stop); return c.note("stop") }
func (c *testConsole) Close() error { return c.note("close") }

func (c *testConsole) Read() (data []byte, resized bool, err error) {
	select {
	case r := <-c.input:
		return r.data, r.resized, nil
	case <-c.stop:
		return nil, false, errors.New("stopped")
	}
}

func (c *testConsole) Write(b []byte) (int, error) {
	c.blocked.Lock()
	defer c.blocked.Unlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.out.Write(b) //nolint:wrapcheck // it never fails
}

// wait waits until the output since the last call has the text.
func (c *testConsole) wait(t *testing.T, text string) string {
	t.Helper()
	for range 500 {
		c.mu.Lock()
		s := c.out.String()
		if strings.Contains(s, text) {
			c.out.Reset()
			c.mu.Unlock()
			return s
		}
		c.mu.Unlock()
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("the console did not get %q", text)
	return ""
}

// TestConsole attaches a client that keeps its terminal to a server of this
// tmux. A client on Windows works like this (D103).
func TestConsole(t *testing.T) {
	dir, err := os.MkdirTemp("", "console") //nolint:usetesting // t.TempDir is too long for a socket on macOS
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s")
	ends := make(chan int, 1)
	go func() {
		ends <- served.Run(served.Config{
			SocketPath: sock, Dir: dir, Home: dir, Shell: "/bin/sh", Name: "tmux", Env: testEnv, RemoteTerminals: true, Stderr: os.Stderr,
		})
	}()
	for range 500 {
		if _, err := os.Stat(sock); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	other := func(args ...string) string {
		t.Helper()
		c := exec.Command(os.Args[0], append([]string{sock}, args...)...)
		c.Env = append([]string{childFlags + "=0"}, testEnv...)
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("%q: %v: %s", args, err, out)
		}
		return string(out)
	}
	attach := func(d *testConsole, args ...string) chan int {
		null, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		c := &client{
			Config: Config{SocketPath: sock, Args: args, Flags: flags.UTF8, Stdin: null, Stdout: null, Stderr: null, Dir: dir, Env: testEnv},
			events: make(chan any, 16), files: map[int32]*file{}, ownConsole: d,
		}
		ended := make(chan int, 1)
		go func() { ended <- c.run() }()
		return ended
	}

	d := &testConsole{input: make(chan consoleRead), size: term.Size{Cols: 70, Rows: 20}}
	ended := attach(d, "start-server", ";", "set", "-g", "status", "off", ";", "set", "-g", "prefix", "C-a", ";",
		"new-session", "-s", "work", "stty -echo; echo READY; exec cat")
	d.wait(t, "READY")
	if got := other("display-message", "-p", "-t", "work", "#{window_width}x#{window_height}"); got != "70x20\n" {
		t.Errorf("the window has the size %q", got)
	}
	d.input <- consoleRead{data: []byte("typed é\r")}
	d.wait(t, "typed é")

	d.mu.Lock()
	d.size = term.Size{Cols: 90, Rows: 30}
	d.mu.Unlock()
	d.input <- consoleRead{resized: true}
	d.wait(t, "\x1b[K")
	if got := other("display-message", "-p", "-t", "work", "#{window_width}x#{window_height}"); got != "90x30\n" {
		t.Errorf("the window has the size %q after the change", got)
	}

	// A console that takes nothing does not stop the server, and only a part of
	// the output waits for it.
	d.blocked.Lock()
	other("respawn-pane", "-k", "-t", "work", "i=0; while [ $i -lt 6000 ]; do echo \"$i some text for the console\"; i=$((i+1)); done; echo; echo END; exec cat")
	for range 500 {
		if strings.Contains(other("capture-pane", "-p", "-t", "work"), "END") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	d.mu.Lock()
	d.out.Reset()
	d.mu.Unlock()
	d.blocked.Unlock()
	if s := d.wait(t, "END"); len(s) > 4*proto.ConsoleWindow {
		t.Errorf("the slow console got %d bytes", len(s))
	}

	// The lock command and a suspended client.
	c := exec.Command(os.Args[0], sock, "suspend-client", "-t", strings.TrimSpace(other("list-clients", "-F", "#{client_name}")))
	c.Env = append([]string{childFlags + "=0"}, testEnv...)
	if out, err := c.CombinedOutput(); err == nil || string(out) != "cannot suspend a client on this system\n" {
		t.Errorf("suspend-client: %v, %q", err, out)
	}
	other("set", "-g", "lock-command", "echo locked >"+filepath.Join(dir, "lock"))
	other("lock-client", "-t", strings.TrimSpace(other("list-clients", "-F", "#{client_name}")))
	for range 500 {
		if _, err = os.Stat(filepath.Join(dir, "lock")); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err != nil {
		t.Error(err)
	}
	d.wait(t, "END")

	d.input <- consoleRead{data: []byte("\x01d")}
	select {
	case status := <-ended:
		if status != 0 {
			t.Errorf("the client ended with %d", status)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the client did not detach")
	}
	if got := strings.Join(d.log, " "); got != "start stop start stop close" {
		t.Errorf("the console was used in the order %q", got)
	}
	if s := d.out.String(); !strings.HasSuffix(s, "\x1b[?2031l") {
		t.Errorf("the last output is %q", s)
	}
	c = exec.Command(os.Args[0], sock, "kill-server")
	c.Env = append([]string{childFlags + "=0"}, testEnv...)
	_ = c.Run()
	select {
	case <-ends:
	case <-time.After(5 * time.Second):
		t.Fatal("the server did not end")
	}
}
