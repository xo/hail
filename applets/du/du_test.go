package du

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of du and compares the answers with GNU du.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Du)
}

func TestTime(t *testing.T) {
	mem := vfs.NewMem()
	if err := mem.Mkdir("w", 0o755); err != nil {
		t.Fatal(err)
	}
	files := []applettest.File{{Path: "a", Dir: true}, {Path: "a/f", Data: "x"}, {Path: "a/b", Dir: true}, {Path: "a/b/g", Data: "y"}}
	if err := applettest.MakeTree(mem, "w", files, 0o022); err != nil {
		t.Fatal(err)
	}
	times := map[string]time.Time{
		"a":     time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC),
		"a/b":   time.Date(2000, 1, 2, 0, 0, 0, 0, time.UTC),
		"a/f":   time.Date(2001, 2, 3, 4, 5, 6, 7, time.UTC),
		"a/b/g": time.Date(1999, 1, 1, 0, 0, 0, 0, time.UTC),
	}
	for p, tm := range times {
		if err := mem.Chtimes("w/"+p, tm, tm, false); err != nil {
			t.Fatal(err)
		}
	}
	tests := []struct {
		args []string
		want string
	}{
		{[]string{"du", "--time", "a"}, "4\t2000-01-02 00:00\ta/b\n8\t2001-02-03 04:05\ta\n"},
		{[]string{"du", "--time=atime", "--time-style=full-iso", "-s", "a"}, "8\t2001-02-03 04:05:06.000000007 +0000\ta\n"},
		{[]string{"du", "--time", "--time-style=+%Y", "-a", "a/b"}, "4\t1999\ta/b/g\n4\t2000\ta/b\n"},
		{[]string{"du", "--time", "-S", "a"}, "4\t2000-01-02\ta/b\n4\t2001-02-03\ta\n"},
	}
	for _, test := range tests {
		var stdout, stderr bytes.Buffer
		inv := &applet.Invocation{
			Args:   test.args,
			Stdout: &stdout,
			Stderr: &stderr,
			FS:     mem,
			Dir:    "/w",
			Env:    applet.Environ([]string{"TZ=UTC", "TIME_STYLE=iso"}),
			Applet: "du",
		}
		if test.args[1] == "--time" && len(test.args) == 3 {
			inv.Env = applet.Environ([]string{"TZ=UTC"})
		}
		res := Du.Run(context.Background(), inv)
		if res.Status != 0 || stdout.String() != test.want {
			t.Errorf("%q: %d %q %q, want %q", test.args, res.Status, stdout.String(), stderr.String(), test.want)
		}
	}
}
