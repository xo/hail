package touch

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

// TestGolden runs the cases of touch and compares the answers with GNU
// touch.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Touch)
}

// clock is a clock that stands at one time.
type clock struct {
	now time.Time
}

// Now returns the time of c.
func (c clock) Now() time.Time {
	return c.now
}

// Sleep returns at once.
func (c clock) Sleep(context.Context, time.Duration) error {
	return nil
}

func TestStamp(t *testing.T) {
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	tests := []struct {
		s    string
		want string
	}{
		{"200102030405.06", "2001-02-03 04:05:06"},
		{"0102030405", "2001-02-03 04:05:00"},
		{"6902030405", "1969-02-03 04:05:00"},
		{"6802030405", "2068-02-03 04:05:00"},
		{"02030405", "2026-02-03 04:05:00"},
		{"200012312359.60", "2001-01-01 00:00:00"},
		{"2001", ""},
		{"200113030405", ""},
		{"200102300405", ""},
		{"200102032405", ""},
		{"200102030460", ""},
		{"200102030405.61", ""},
		{"200102030405.6", ""},
		{"20010203040x", ""},
		{"", ""},
	}
	for _, test := range tests {
		got, ok := Stamp(test.s, now, time.UTC)
		switch {
		case test.want == "" && ok:
			t.Errorf("Stamp(%q) = %v, want an error", test.s, got)
		case test.want != "" && (!ok || got.Format(time.DateTime) != test.want):
			t.Errorf("Stamp(%q) = %v, %t, want %s", test.s, got, ok, test.want)
		}
	}
}

func TestTimes(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	old := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	refA := time.Date(2010, 5, 5, 5, 5, 5, 0, time.UTC)
	refM := time.Date(2011, 6, 6, 6, 6, 6, 0, time.UTC)
	tests := []struct {
		name         string
		args         []string
		atime, mtime time.Time
		// path is the file whose times the test reads, f when empty.
		path string
		// lpath is a link whose own times the test reads.
		lpath string
	}{
		{name: "now", args: []string{"touch", "f"}, atime: now, mtime: now},
		{name: "a new file", args: []string{"touch", "new"}, path: "new", atime: now, mtime: now},
		{name: "access only", args: []string{"touch", "-a", "f"}, atime: now, mtime: old},
		{name: "modification only", args: []string{"touch", "--time=modify", "f"}, atime: old, mtime: now},
		{name: "a stamp", args: []string{"touch", "-t", "200102030405.06", "f"}, atime: time.Date(2001, 2, 3, 4, 5, 6, 0, time.UTC), mtime: time.Date(2001, 2, 3, 4, 5, 6, 0, time.UTC)},
		{name: "a date", args: []string{"touch", "-d", "2001-02-03 04:05:06.5", "f"}, atime: time.Date(2001, 2, 3, 4, 5, 6, 5e8, time.UTC), mtime: time.Date(2001, 2, 3, 4, 5, 6, 5e8, time.UTC)},
		{name: "a relative date", args: []string{"touch", "-m", "-d", "1 day ago", "f"}, atime: old, mtime: now.AddDate(0, 0, -1)},
		{name: "a reference", args: []string{"touch", "-r", "g", "f"}, atime: refA, mtime: refM},
		{name: "a reference and a date", args: []string{"touch", "-r", "g", "-d", "+1 hour", "f"}, atime: refA.Add(time.Hour), mtime: refM.Add(time.Hour)},
		{name: "a link", args: []string{"touch", "-t", "200001020000", "l"}, atime: time.Date(2000, 1, 2, 0, 0, 0, 0, time.UTC), mtime: time.Date(2000, 1, 2, 0, 0, 0, 0, time.UTC), lpath: "l"},
		{name: "a link itself", args: []string{"touch", "-h", "-t", "200001020000", "l"}, atime: old, mtime: old, lpath: "l"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			mem := vfs.NewMem()
			if err := mem.Mkdir("w", 0o755); err != nil {
				t.Fatal(err)
			}
			files := []applettest.File{{Path: "f", Data: "x"}, {Path: "g", Data: "y"}, {Path: "l", Link: "f"}}
			if err := applettest.MakeTree(mem, "w", files, 0o022); err != nil {
				t.Fatal(err)
			}
			for _, p := range []string{"f", "l"} {
				if err := mem.Chtimes("w/"+p, old, old, false); err != nil {
					t.Fatal(err)
				}
			}
			if err := mem.Chtimes("w/g", refA, refM, true); err != nil {
				t.Fatal(err)
			}
			var stderr bytes.Buffer
			inv := &applet.Invocation{
				Args:   test.args,
				Stdout: &bytes.Buffer{},
				Stderr: &stderr,
				FS:     mem,
				Dir:    "/w",
				Env:    applet.Environ([]string{"TZ=UTC"}),
				Umask:  0o022,
				Host:   applet.Host{Clock: clock{now}},
				Applet: "touch",
			}
			if res := Touch.Run(context.Background(), inv); res.Status != 0 {
				t.Fatalf("status %d: %s", res.Status, stderr.String())
			}
			p := test.path
			if p == "" {
				p = "f"
			}
			if test.lpath != "" && test.atime.Equal(old) {
				// -h changes the link, and the file keeps its times.
				p = test.lpath
				test.atime, test.mtime = time.Date(2000, 1, 2, 0, 0, 0, 0, time.UTC), time.Date(2000, 1, 2, 0, 0, 0, 0, time.UTC)
				defer check(t, mem, "f", old, old)
			}
			check(t, mem, p, test.atime, test.mtime)
		})
	}
}

// check compares the times of the file p of mem, without following a link,
// with atime and mtime.
func check(t *testing.T, mem *vfs.Mem, p string, atime, mtime time.Time) {
	t.Helper()
	info, err := mem.Lstat("w/" + p)
	if err != nil {
		t.Fatal(err)
	}
	st, ok := vfs.StatOf(info)
	if !ok {
		t.Fatal("no times")
	}
	if !st.Atime.Equal(atime) || !info.ModTime().Equal(mtime) {
		t.Errorf("%s: times %v, %v, want %v, %v", p, st.Atime, info.ModTime(), atime, mtime)
	}
}

// TestOtherOwner runs touch as a user who can write the file f and does not
// own it. The answers are those of GNU touch on /dev/null.
func TestOtherOwner(t *testing.T) {
	const refused = "touch: setting times of 'f': Operation not permitted\n"
	for args, want := range map[string]string{
		"f":                 "",
		"-c f":              "",
		"-a -m f":           "",
		"-h f":              "",
		"-d now f":          "",
		"-d today f":        "",
		"-c -d 0days f":     "",
		"-a f":              refused,
		"-m f":              refused,
		"-a -d now f":       refused,
		"-d 1sec f":         refused,
		"-d @5 f":           refused,
		"-r f f":            refused,
		"-r f -d now f":     refused,
		"-t 200001010000 f": refused,
	} {
		t.Run(args, func(t *testing.T) {
			root := vfs.NewMemAs(0, 0, nil)
			if err := applettest.MakeTree(root, ".", []applettest.File{{Path: "f", Data: "x"}}, 0); err != nil {
				t.Fatal(err)
			}
			if err := root.Chmod("f", 0o666); err != nil {
				t.Fatal(err)
			}
			var stderr bytes.Buffer
			inv := &applet.Invocation{
				Args:   append([]string{"touch"}, strings.Fields(args)...),
				Stdout: &bytes.Buffer{},
				Stderr: &stderr,
				FS:     root.As(1000, 1000, nil),
				Dir:    "/",
				Env:    applet.Environ([]string{"TZ=UTC", "LC_ALL=C"}),
				Applet: "touch",
			}
			Touch.Run(context.Background(), inv)
			if got := stderr.String(); got != want {
				t.Errorf("the message is %q, want %q", got, want)
			}
		})
	}
}
