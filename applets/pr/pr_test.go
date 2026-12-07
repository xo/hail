package pr

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of pr and compares the answers with GNU pr.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Pr)
}

// fakeClock stops at one time.
type fakeClock struct {
	now time.Time
}

// Now returns the time of c.
func (c fakeClock) Now() time.Time {
	return c.now
}

// Sleep returns at once.
func (fakeClock) Sleep(context.Context, time.Duration) error {
	return nil
}

// TestHeader checks the date in the header of a page: the time of the
// clock for the standard input and for a merge, and the time of the last
// change of a file.
func TestHeader(t *testing.T) {
	mem := vfs.NewMem()
	if err := mem.Mkdir("w", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := applettest.MakeTree(mem, "w", []applettest.File{{Path: "f", Data: "a\n"}}, 0o022); err != nil {
		t.Fatal(err)
	}
	mtime := time.Date(2026, 5, 1, 10, 20, 30, 0, time.UTC)
	if err := mem.Chtimes("w/f", mtime, mtime, false); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 6, 21, 5, 0, 0, time.UTC)
	pad := func(n int) string { return strings.Repeat(" ", n) }
	for _, tt := range []struct {
		args []string
		env  string
		want string
	}{
		{[]string{"-l", "11"}, "TZ=UTC", "2026-12-06 21:05" + pad(50) + "Page 1"},
		{[]string{"-l", "11", "f"}, "TZ=UTC", "2026-05-01 10:20" + pad(24) + "f" + pad(25) + "Page 1"},
		{[]string{"-l", "11", "-m", "-D", "%d/%m %Y", "f", "f"}, "TZ=UTC", "06/12 2026" + pad(56) + "Page 1"},
		{[]string{"-l", "11", "-h", "T"}, "TZ=UTC0", "2026-12-06 21:05" + pad(24) + "T" + pad(25) + "Page 1"},
	} {
		var stdout, stderr bytes.Buffer
		inv := &applet.Invocation{
			Args:   append([]string{"pr"}, tt.args...),
			Stdin:  strings.NewReader("a\n"),
			Stdout: &stdout,
			Stderr: &stderr,
			FS:     mem,
			Dir:    "/w",
			Env:    applet.Environ([]string{tt.env}),
			Host:   applet.Host{Clock: fakeClock{now}},
			Applet: "pr",
		}
		res := Pr.Run(context.Background(), inv)
		if res.Status != 0 || stderr.Len() != 0 {
			t.Fatalf("%q: status %d, stderr %q", tt.args, res.Status, stderr.String())
		}
		lines := strings.Split(stdout.String(), "\n")
		if len(lines) < 3 || lines[2] != tt.want {
			t.Errorf("%q: header\n %q, want\n %q", tt.args, lines[2], tt.want)
		}
	}
}
