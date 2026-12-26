//go:build linux

package utempter

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// TestAddAndRemove puts a new terminal in the list for a moment.
func TestAddAndRemove(t *testing.T) {
	t.Parallel()
	fd, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		t.Skipf("no terminals: %v", err)
	}
	f := os.NewFile(uintptr(fd), "leader")
	defer func() { _ = f.Close() }()
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}
	n, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}
	line := fmt.Sprintf("pts/%d", n)
	listed := func() bool {
		b, err := os.ReadFile("/run/utmp")
		if err != nil {
			t.Skipf("the system keeps no list: %v", err)
		}
		return bytes.Contains(b, []byte(line+"\x00")) && bytes.Contains(b, []byte("tmux-port-test"))
	}
	if err := Add(f, "tmux-port-test"); errors.Is(err, ErrMissing) {
		t.Skip(err)
	} else if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	found := listed()
	if err := Remove(f); err != nil {
		t.Errorf("expected no error, got: %v", err)
	}
	if !found {
		out, _ := exec.Command("who").Output()
		t.Errorf("expected %s in the list, got: %s", line, strings.TrimSpace(string(out)))
	}
	if flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0); err != nil || flags&unix.O_NONBLOCK == 0 {
		t.Errorf("expected a terminal that does not block, got: %#x, %v", flags, err)
	}
}
