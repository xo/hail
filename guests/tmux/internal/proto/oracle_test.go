//go:build unix

package proto

import (
	"bytes"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/xo/hail/guests/tmux/internal/imsg"
	"github.com/xo/hail/guests/tmux/internal/pty"
)

// These tests talk to C tmux, which is the reference (D103, D108). Each one uses
// a socket of its own, so that it cannot reach a tmux of the user.

// oracle returns the path of C tmux.
func oracle(t *testing.T) string {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("..", "..", "test", ".oracle", "current", "tmux"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Skipf("no C tmux in %s. Build it with test/oracle/build.sh", path)
	}
	return path
}

var env = []string{"TERM=xterm-256color", "PATH=/usr/bin:/bin", "LC_ALL=C.UTF-8", "SHELL=/bin/sh"}

func receive(t *testing.T, p *Peer) Message {
	t.Helper()
	m, err := p.Receive()
	if err != nil {
		t.Fatalf("expected a message, got: %v", err)
	}
	return m
}

// TestAGoClientRunsACommandInCTmux runs display-message in a server of C tmux
// and reads its output, as the client of tmux does.
func TestAGoClientRunsACommandInCTmux(t *testing.T) {
	t.Parallel()
	tmux := oracle(t)
	dir, err := os.MkdirTemp("", "oracle") //nolint:usetesting // t.TempDir is too long for a socket on macOS
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s")
	c := exec.Command(tmux, "-S", sock, "-f", os.DevNull, "new-session", "-d", "-s", "work", "sleep 30")
	c.Env = env
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("starting C tmux: %v: %s", err, out)
	}
	t.Cleanup(func() { _ = exec.Command(tmux, "-S", sock, "kill-server").Run() })

	conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: sock, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	p := NewPeer(imsg.NewConn(conn))
	defer func() { _ = p.Close() }()

	null, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = null.Close() }()
	args, err := Command([]string{"display-message", "-p", "#{session_name} #{session_windows}"})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []Message{
		{Type: TypeIdentifyLongFlags, Data: Flags(0)},
		{Type: TypeIdentifyTerm, Data: String("xterm")},
		{Type: TypeIdentifyFeatures, Data: Int(0)},
		{Type: TypeIdentifyTTYName, Data: String("")},
		{Type: TypeIdentifyCwd, Data: String("/")},
		{Type: TypeIdentifyStdin, File: null},
		{Type: TypeIdentifyStdout, File: null},
		{Type: TypeIdentifyClientPID, Data: Int(int32(os.Getpid()))},
		{Type: TypeIdentifyEnviron, Data: String("PATH=/bin")},
		{Type: TypeIdentifyDone},
		{Type: TypeCommand, Data: args},
	} {
		if err := p.Send(m.Type, m.Data, m.File); err != nil {
			t.Fatalf("expected no error, got: %v", err)
		}
	}
	var out bytes.Buffer
	for {
		m := receive(t, p)
		switch m.Type {
		case TypeHello, TypeFlags, TypeWriteClose:
		case TypeWriteOpen:
			o, err := ParseWriteOpen(m.Data)
			if err != nil || o.FD != 1 {
				t.Fatalf("expected descriptor 1, got: %v, %v", o, err)
			}
			if err := p.Send(TypeWriteReady, StreamError(o.Stream, 0), nil); err != nil {
				t.Fatal(err)
			}
		case TypeWrite:
			_, b, err := ParseStream(m.Data)
			if err != nil {
				t.Fatal(err)
			}
			out.Write(b)
		case TypeExit:
			if e, err := ParseExit(m.Data); err != nil || e.Status != 0 {
				t.Errorf("expected status 0, got: %v, %v", e, err)
			}
			if err := p.Send(TypeExiting, nil, nil); err != nil {
				t.Fatal(err)
			}
		case TypeExited:
			if out.String() != "work 1\n" {
				t.Errorf("expected %q, got: %q", "work 1\n", out.String())
			}
			return
		default:
			t.Fatalf("expected no %v", m.Type)
		}
	}
}

// TestACClientAttachesToAGoServer lets a client of C tmux attach to a server
// in Go, which draws on the terminal of the client.
func TestACClientAttachesToAGoServer(t *testing.T) {
	t.Parallel()
	tmux := oracle(t)
	l, addr := listen(t)
	term, err := pty.Start(pty.Command{
		Path: tmux, Args: []string{"tmux", "-S", addr.Name, "attach-session", "-t", "x"},
		Env: env, Size: pty.Size{Cols: 80, Rows: 24},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = term.Close() }()
	var mu sync.Mutex
	var screen strings.Builder
	go func() {
		b := make([]byte, 4096)
		for {
			n, err := term.Read(b)
			mu.Lock()
			screen.Write(b[:n])
			mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	shows := func(want string) {
		t.Helper()
		for range 250 {
			mu.Lock()
			ok := strings.Contains(screen.String(), want)
			mu.Unlock()
			if ok {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Errorf("expected %q on the terminal, got: %q", want, screen.String())
	}

	conn, err := l.AcceptUnix()
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	p := NewPeer(imsg.NewConn(conn))
	defer func() { _ = p.Close() }()
	if err := p.Send(TypeHello, nil, nil); err != nil {
		t.Fatal(err)
	}
	var tty *os.File
	name := ""
	for m := receive(t, p); m.Type != TypeCommand; m = receive(t, p) {
		switch m.Type {
		case TypeIdentifyStdin:
			tty = m.File
		case TypeIdentifyTTYName:
			if name, err = ParseString(m.Data); err != nil {
				t.Error(err)
			}
		default:
			if m.File != nil {
				_ = m.File.Close()
			}
		}
	}
	if tty == nil || name != term.Name() {
		t.Fatalf("expected the terminal %s, got: %v, %q", term.Name(), tty, name)
	}
	if err := p.Send(TypeReady, nil, nil); err != nil {
		t.Fatal(err)
	}
	if m := receive(t, p); m.Type != TypeResize {
		t.Errorf("expected RESIZE, got: %v", m.Type)
	}
	if _, err := tty.WriteString("drawn by Go\r\n"); err != nil {
		t.Errorf("expected no error, got: %v", err)
	}
	shows("drawn by Go")
	if err := term.SetSize(pty.Size{Cols: 100, Rows: 30}); err != nil {
		t.Fatal(err)
	}
	if m := receive(t, p); m.Type != TypeResize {
		t.Errorf("expected RESIZE, got: %v", m.Type)
	}
	if ws, err := unix.IoctlGetWinsize(int(tty.Fd()), unix.TIOCGWINSZ); err != nil || ws.Col != 100 {
		t.Errorf("expected 100 columns, got: %v, %v", ws, err)
	}
	_ = tty.Close()
	if err := p.Send(TypeDetach, String("x"), nil); err != nil {
		t.Fatal(err)
	}
	if m := receive(t, p); m.Type != TypeExiting {
		t.Errorf("expected EXITING, got: %v", m.Type)
	}
	if err := p.Send(TypeExited, nil, nil); err != nil {
		t.Fatal(err)
	}
	if s, err := term.Wait(); err != nil || s != (pty.Status{}) {
		t.Errorf("expected exit status 0, got: %v, %v", s, err)
	}
	shows("[detached (from session x)]")
	if _, err := p.Receive(); !errors.Is(err, io.EOF) {
		t.Errorf("expected %v, got: %v", io.EOF, err)
	}
}
