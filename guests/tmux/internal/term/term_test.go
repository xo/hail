//go:build unix

package term

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/xo/hail/guests/tmux/internal/pty"
)

// TestMain runs the test program again as the program in a terminal.
func TestMain(m *testing.M) {
	if os.Getenv("TERM_TEST_CHILD") == "" {
		os.Exit(m.Run())
	}
	os.Exit(child())
}

func child() int {
	name := Name(os.Stdin)
	if out, err := exec.Command("tty").Output(); err == nil && strings.TrimSpace(string(out)) != name {
		return 10
	}
	m, err := Get(os.Stdin)
	if err != nil {
		return 11
	}
	c := m.Characters()
	if c[unix.VINTR] != 7 || c[unix.VERASE] != 127 {
		return 12
	}
	if !InForeground(os.Stdin) {
		return 13
	}
	if err := m.ForControlMode().Set(os.Stdin); err != nil {
		return 14
	}
	if n, err := Get(os.Stdin); err != nil || n.termios.Lflag&(unix.ICANON|unix.ECHO) != 0 || n.termios.Oflag&unix.ONLCR == 0 {
		return 15
	}
	if err := m.SetAfterFlush(os.Stdin); err != nil {
		return 16
	}
	if n, err := Get(os.Stdin); err != nil || n.termios.Lflag&unix.ICANON == 0 {
		return 17
	}
	return 0
}

func TestInATerminal(t *testing.T) {
	t.Parallel()
	characters := make([]byte, unix.VINTR+1)
	characters[unix.VINTR] = 7
	p, err := pty.Start(pty.Command{
		Path: os.Args[0], Args: []string{"term"}, Env: []string{"TERM_TEST_CHILD=1", "PATH=/usr/bin:/bin"},
		Size: pty.Size{Cols: 80, Rows: 24}, Characters: characters, Erase: 127,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = p.Close() }()
	go func() {
		b := make([]byte, 100)
		for {
			if _, err := p.Read(b); err != nil {
				return
			}
		}
	}()
	if s, err := p.Wait(); err != nil || s != (pty.Status{}) {
		t.Errorf("expected exit status 0, got: %v, %v. The function child says what the number means", s, err)
	}
}

func TestAFileIsNoTerminal(t *testing.T) {
	t.Parallel()
	f, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if IsTerminal(f) || Name(f) != "" {
		t.Errorf("expected no terminal, got: %q", Name(f))
	}
}
