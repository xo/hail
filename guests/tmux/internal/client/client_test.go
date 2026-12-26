//go:build unix

package client

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xo/hail/guests/tmux/internal/flags"
	"github.com/xo/hail/guests/tmux/internal/imsg"
	"github.com/xo/hail/guests/tmux/internal/pty"
)

// These tests run the client against a server of C tmux (D103, D108). The test
// program runs as the client when childFlags is set.

const childFlags = "TMUX_TEST_CLIENT_FLAGS"

func TestMain(m *testing.M) {
	s := os.Getenv(childFlags)
	if s == "" {
		os.Exit(m.Run())
	}
	_ = os.Unsetenv(childFlags)
	f, err := strconv.ParseUint(s, 0, 64)
	if err != nil {
		os.Exit(99)
	}
	dir, _ := os.Getwd()
	cfg := Config{
		SocketPath: os.Args[1], Args: os.Args[2:], Flags: f,
		Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr, Dir: dir, Env: os.Environ(),
		StartServer: func(*os.File) (*imsg.Conn, error) { return nil, errors.New("the test starts no server") },
	}
	if len(cfg.Args) > 1 && cfg.Args[0] == "-c" {
		cfg.ShellCommand, cfg.Args = cfg.Args[1], nil
	}
	os.Exit(Run(cfg))
}

var testEnv = []string{"TERM=xterm-256color", "PATH=/usr/bin:/bin", "LC_ALL=C.UTF-8", "SHELL=/bin/sh", "PS1=$ ", "HOME=/"}

type server struct{ tmux, sock string }

func startServer(t *testing.T) server {
	t.Helper()
	tmux, err := filepath.Abs(filepath.Join("..", "..", "test", ".oracle", "current", "tmux"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(tmux); err != nil {
		t.Skipf("no C tmux in %s. Build it with test/oracle/build.sh", tmux)
	}
	dir, err := os.MkdirTemp("", "client") //nolint:usetesting // t.TempDir is too long for a socket on macOS
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	s := server{tmux, filepath.Join(dir, "s")}
	c := exec.Command(tmux, "-S", s.sock, "-f", os.DevNull, "new-session", "-d", "-s", "work", "-x", "80", "-y", "24", "cat")
	c.Env = testEnv
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("starting C tmux: %v: %s", err, out)
	}
	t.Cleanup(func() { _ = exec.Command(tmux, "-S", s.sock, "kill-server").Run() })
	return s
}

// client returns the command of a Go client.
func (s server) client(f uint64, args ...string) *exec.Cmd {
	c := exec.Command(os.Args[0], append([]string{s.sock}, args...)...)
	c.Env = append([]string{childFlags + "=" + strconv.FormatUint(f|flags.UTF8, 10)}, testEnv...)
	return c
}

func TestCommandsWithCTmux(t *testing.T) {
	t.Parallel()
	s := startServer(t)
	file := filepath.Join(t.TempDir(), "file")
	big := strings.Repeat("0123456789abcdef\n", 60000)
	for _, step := range []struct {
		name, stdin string
		args        []string
		out, stderr string
		status      int
	}{
		{name: "output", args: []string{"display-message", "-p", "#{session_name} #{client_termname}"}, out: "work \n"},
		{name: "an error", args: []string{"no-such-command"}, stderr: "unknown command: no-such-command\n", status: 1},
		{name: "a status", args: []string{"has-session", "-t", "none"}, stderr: "can't find session: none\n", status: 1},
		{name: "stdin", stdin: big, args: []string{"load-buffer", "-"}},
		{name: "a large output", args: []string{"save-buffer", "-"}, out: big},
		{name: "write a file", args: []string{"save-buffer", file}},
		{name: "append to a file", args: []string{"save-buffer", "-a", file}},
		{name: "read a file", args: []string{"load-buffer", file}},
		{name: "both", args: []string{"show-buffer"}, out: big + big},
		{name: "a missing file", args: []string{"load-buffer", "/no/such/file"}, stderr: "No such file or directory: /no/such/file\n", status: 1},
		{name: "two outputs", args: []string{"display-message", "-p", "a", ";", "display-message", "-p", "b"}, out: "a\nb\n"},
	} {
		c := s.client(0, step.args...)
		var out, stderr bytes.Buffer
		c.Stdin, c.Stdout, c.Stderr = strings.NewReader(step.stdin), &out, &stderr
		err := c.Run()
		if status := c.ProcessState.ExitCode(); status != step.status || out.String() != step.out || stderr.String() != step.stderr {
			t.Errorf("%s: expected status %d, %d bytes and %q, got: %d, %d bytes and %q (%v)", step.name,
				step.status, len(step.out), step.stderr, status, out.Len(), stderr.String(), err)
		}
	}
	// C tmux prints the same when the reader ends early.
	c := exec.Command("/bin/sh", "-c", `"$0" "$1" show-buffer | head -c 4; echo`, os.Args[0], s.sock)
	c.Env = append([]string{childFlags + "=65536"}, testEnv...)
	if out, err := c.CombinedOutput(); err != nil || string(out) != "0123Broken pipe: -\n\n" {
		t.Errorf("expected 4 bytes and the error of C tmux, got: %q, %v", out, err)
	}
	// The flag -c runs a shell in place of the client.
	c = s.client(0, "-c", "echo $0 $SHELL")
	if out, err := c.CombinedOutput(); err != nil || string(out) != "sh /bin/sh\n" {
		t.Errorf("expected the shell, got: %q, %v", out, err)
	}
}

func TestNoServer(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for path, want := range map[string]string{
		filepath.Join(dir, "none"):                   "error connecting to %s (No such file or directory)\n",
		filepath.Join(dir, strings.Repeat("x", 200)): "error connecting to %s (File name too long)\n",
	} {
		out, _ := server{sock: path}.client(0, "list-sessions").CombinedOutput()
		if got := strings.ReplaceAll(string(out), path, "%s"); got != want {
			t.Errorf("expected %q, got: %q", want, got)
		}
	}
}

func TestControlModeWithCTmux(t *testing.T) {
	t.Parallel()
	s := startServer(t)
	c := s.client(flags.Control, "attach-session")
	c.Stdin = strings.NewReader("display-message -p hello\ndetach-client\n")
	out, err := c.Output()
	if err != nil || !strings.Contains(string(out), "\nhello\n") || !strings.HasSuffix(string(out), "%exit\n") {
		t.Errorf("expected hello and an exit, got: %q, %v", out, err)
	}
}

// screen is a client in a terminal.
type screen struct {
	t    *testing.T
	term *pty.Terminal
	mu   sync.Mutex
	out  []byte
	end  chan struct{}
}

func (s server) attach(t *testing.T, f uint64, args ...string) *screen {
	t.Helper()
	c := s.client(f, args...)
	term, err := pty.Start(pty.Command{Path: c.Path, Args: c.Args, Env: c.Env, Size: pty.Size{Cols: 80, Rows: 24}})
	if err != nil {
		t.Fatal(err)
	}
	sc := &screen{t: t, term: term, end: make(chan struct{})}
	go func() {
		defer close(sc.end)
		b := make([]byte, 4096)
		for {
			n, err := term.Read(b)
			sc.mu.Lock()
			sc.out = append(sc.out, b[:n]...)
			sc.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	t.Cleanup(func() { _ = term.Close() })
	return sc
}

func (s *screen) expect(want string) {
	s.t.Helper()
	for range 200 {
		s.mu.Lock()
		found := bytes.Contains(s.out, []byte(want))
		s.mu.Unlock()
		if found {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.t.Fatalf("expected %q on the terminal, got: %q", want, s.out)
}

func (s *screen) write(keys string) {
	s.t.Helper()
	if _, err := s.term.Write([]byte(keys)); err != nil {
		s.t.Fatal(err)
	}
}

func (s *screen) wait(status uint32) {
	s.t.Helper()
	got, err := s.term.Wait()
	if err != nil || got != (pty.Status{Code: status}) {
		s.t.Errorf("expected status %d, got: %v, %v", status, got, err)
	}
	<-s.end
}

func TestAttachToCTmux(t *testing.T) {
	t.Parallel()
	s := startServer(t)
	show := func(format string) string {
		out, _ := s.client(0, "display-message", "-p", "-t", "work", format).Output()
		return strings.TrimSpace(string(out))
	}
	sc := s.attach(t, 0, "attach-session")
	sc.expect("[work]")
	sc.write("typed\r")
	sc.expect("typed")
	if err := sc.term.SetSize(pty.Size{Cols: 100, Rows: 30}); err != nil {
		t.Fatal(err)
	}
	for i := 0; show("#{window_width}x#{window_height}") != "100x29"; i++ {
		if i == 100 {
			t.Fatalf("expected the new size, got: %s", show("#{window_width}x#{window_height}"))
		}
		time.Sleep(20 * time.Millisecond)
	}
	sc.write("\x02d")
	sc.wait(0)
	sc.expect("[detached (from session work)]")

	// A lock command runs in the client, and then the server draws again.
	sc = s.attach(t, 0, "attach-session")
	sc.expect("[work]")
	if out, err := s.client(0, "set-option", "-g", "lock-command", "echo it is locked", ";", "lock-session", "-t", "work").CombinedOutput(); err != nil {
		t.Fatalf("locking: %v: %s", err, out)
	}
	sc.expect("it is locked")
	if out, err := s.client(0, "detach-client", "-s", "work", "-E", "echo in place").CombinedOutput(); err != nil {
		t.Fatalf("detaching: %v: %s", err, out)
	}
	sc.expect("in place")
	sc.wait(0)

	sc = s.attach(t, 0, "attach-session")
	sc.expect("[work]")
	if out, err := s.client(0, "kill-server").CombinedOutput(); err != nil {
		t.Fatalf("ending the server: %v: %s", err, out)
	}
	sc.wait(1)
	sc.expect("[server exited]")
}

// TestSuspendWithCTmux runs the client from a shell with job control, and
// stops and continues it.
func TestSuspendWithCTmux(t *testing.T) {
	t.Parallel()
	s := startServer(t)
	term, err := pty.Start(pty.Command{Path: "/bin/sh", Args: []string{"sh", "-i"}, Env: testEnv, Size: pty.Size{Cols: 80, Rows: 24}})
	if err != nil {
		t.Fatal(err)
	}
	sc := &screen{t: t, term: term, end: make(chan struct{})}
	go func() {
		defer close(sc.end)
		b := make([]byte, 4096)
		for {
			n, err := term.Read(b)
			sc.mu.Lock()
			sc.out = append(sc.out, b[:n]...)
			sc.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	t.Cleanup(func() { _ = term.Close() })
	sc.write(childFlags + "=65536 " + os.Args[0] + " " + s.sock + " attach-session\n")
	sc.expect("[work]")
	sc.write("\x02\x1a")
	// Until the server gives the terminal back, it reads the keys.
	sc.expect("Stopped")
	sc.write("echo sto''pped\n")
	sc.expect("stopped")
	sc.mu.Lock()
	sc.out = nil
	sc.mu.Unlock()
	sc.write("fg\n")
	sc.expect("[work]")
	sc.write("\x02d")
	sc.expect("[detached (from session work)]")
}
