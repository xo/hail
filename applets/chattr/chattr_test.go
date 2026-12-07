package chattr

import (
	"bytes"
	"context"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of chattr and compares the answers with chattr
// of e2fsprogs.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Chattr)
}

// TestGoldenLsattr runs the cases of lsattr and compares the answers with
// lsattr of e2fsprogs.
func TestGoldenLsattr(t *testing.T) {
	applettest.Golden(t, Lsattr)
}

func TestShort(t *testing.T) {
	if got := Short(0x80); got != "-------A--------------" {
		t.Errorf("Short(A) = %q", got)
	}
	if got := Long(0x80 | 0x40); got != "No_Dump, No_Atime" {
		t.Errorf("Long(dA) = %q", got)
	}
}

// TestRoundTrip sets flags with chattr and reads them with lsattr.
func TestRoundTrip(t *testing.T) {
	mem := vfs.NewMemAs(0, 0, nil)
	if err := mem.Mkdir("w", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := applettest.MakeTree(mem, "w", []applettest.File{{Path: "f", Data: "x"}}, 0o022); err != nil {
		t.Fatal(err)
	}
	run := func(cmd *applet.Command, args ...string) (string, string, int) {
		var stdout, stderr bytes.Buffer
		inv := &applet.Invocation{Args: args, Stdout: &stdout, Stderr: &stderr, FS: mem, Dir: "/w", Env: applet.Environ(nil), Applet: cmd.Name}
		res := cmd.Run(context.Background(), inv)
		return stdout.String(), stderr.String(), res.Status
	}
	steps := []struct {
		cmd    *applet.Command
		args   []string
		stdout string
		status int
	}{
		{Chattr, []string{"chattr", "-V", "+iA", "f"}, "Flags of f set as ----i--A--------------\n", 0},
		{Lsattr, []string{"lsattr", "f"}, "----i--A-------------- f\n", 0},
		{Chattr, []string{"chattr", "-i", "+d", "f"}, "", 0},
		{Lsattr, []string{"lsattr", "-l", "f"}, "f                            No_Dump, No_Atime\n", 0},
		{Chattr, []string{"chattr", "=a", "f"}, "", 0},
		{Lsattr, []string{"lsattr", "f"}, "-----a---------------- f\n", 0},
		{Chattr, []string{"chattr", "+c", "f"}, "", 1},
	}
	for _, s := range steps {
		stdout, stderr, status := run(s.cmd, s.args...)
		if stdout != s.stdout || status != s.status {
			t.Errorf("%q: %q %q %d, want %q %d", s.args, stdout, stderr, status, s.stdout, s.status)
		}
	}
}
