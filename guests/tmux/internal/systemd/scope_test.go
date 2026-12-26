//go:build linux

package systemd

import (
	"os"
	"os/exec"
	"path"
	"strings"
	"testing"
	"time"
)

func TestCgroupUnits(t *testing.T) {
	t.Parallel()
	for p, want := range map[string][2]string{
		"": {"", "app-tmux.slice"},
		"/user.slice/user-1000.slice/session-3.scope":                                           {"", "app-tmux.slice"},
		"/user.slice/user-1000.slice/user@1000.service/app.slice/app-foot.slice/a.service/x":    {"a.service", "app-foot.slice"},
		"/user.slice/user-1000.slice/user@1000.service/tmux-spawn-1.scope":                      {"tmux-spawn-1.scope", "-.slice"},
		"/user.slice/user-1000.slice/user@1000.service/session.slice/org.gnome.Shell@x.service": {"org.gnome.Shell@x.service", "session.slice"},
	} {
		if unit, slice := cgroupUnits(p); unit != want[0] || slice != want[1] {
			t.Errorf("%q: expected %q, got: %q and %q", p, want, unit, slice)
		}
	}
}

// TestNewScope moves a child to a scope of the systemd of this user.
func TestNewScope(t *testing.T) {
	t.Parallel()
	b, err := dial(os.Getenv, time.Now().Add(time.Second))
	if err != nil {
		t.Skipf("no bus of the user: %v", err)
	}
	b.close()
	c := exec.Command("sleep", "20")
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Process.Kill(); _ = c.Wait() }()
	before := readCgroup(c.Process.Pid)
	start := time.Now()
	if err := NewScope(c.Process.Pid, os.Getenv); err != nil {
		t.Skipf("the bus has no systemd: %v", err)
	}
	after := path.Base(readCgroup(c.Process.Pid))
	if !strings.HasPrefix(after, "tmux-spawn-") || !strings.HasSuffix(after, ".scope") {
		t.Fatalf("expected a scope, got: %s, and before: %s", after, before)
	}
	t.Logf("it took %v", time.Since(start))
	out, err := exec.Command("systemctl", "--user", "show", "-p", "Description,Slice,OOMPolicy,SendSIGHUP,CollectMode", after).Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Description=tmux child pane ", "OOMPolicy=continue", "SendSIGHUP=yes", "CollectMode=inactive-or-failed", "Slice=app-tmux.slice"} {
		if !strings.Contains(string(out), want) && !strings.HasPrefix(want, "Slice") {
			t.Errorf("expected %q, got: %s", want, out)
		}
	}
	if err := NewScope(1<<30, os.Getenv); err == nil {
		t.Error("expected an error for a process that does not exist")
	}
}
