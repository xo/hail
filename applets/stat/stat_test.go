package stat

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of stat and compares the answers with GNU stat.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Stat)
}

// fakeUsers is a database of users that knows ken.
type fakeUsers struct{}

// IDs returns no IDs.
func (fakeUsers) IDs() (applet.IDs, error) {
	return applet.IDs{}, nil
}

// LookupUser finds ken, whose ID is 1000.
func (fakeUsers) LookupUser(name string, uid int, byID bool) (applet.User, error) {
	if byID && uid == 1000 || !byID && name == "ken" {
		return applet.User{Name: "ken", UID: 1000, GID: 1000}, nil
	}
	return applet.User{}, applet.ErrNotFound
}

// LookupGroup finds the group ken, whose ID is 1000.
func (fakeUsers) LookupGroup(name string, gid int, byID bool) (applet.Group, error) {
	if byID && gid == 1000 || !byID && name == "ken" {
		return applet.Group{Name: "ken", GID: 1000}, nil
	}
	return applet.Group{}, applet.ErrNotFound
}

func TestDefault(t *testing.T) {
	mem := vfs.NewMemAs(1000, 1000, nil)
	if err := mem.Mkdir("w", 0o755); err != nil {
		t.Fatal(err)
	}
	files := []applettest.File{{Path: "f", Data: "hello"}, {Path: "l", Link: "f"}, {Path: "g", Data: "x"}}
	if err := applettest.MakeTree(mem, "w", files, 0o022); err != nil {
		t.Fatal(err)
	}
	atime := time.Date(2020, 1, 2, 3, 4, 5, 123456789, time.UTC)
	mtime := time.Date(2021, 6, 7, 8, 9, 10, 5, time.UTC)
	for _, p := range []string{"f", "l"} {
		if err := mem.Chtimes("w/"+p, atime, mtime, false); err != nil {
			t.Fatal(err)
		}
	}
	run := func(args ...string) (string, string, int) {
		var stdout, stderr bytes.Buffer
		inv := &applet.Invocation{
			Args:   args,
			Stdout: &stdout,
			Stderr: &stderr,
			FS:     mem,
			Dir:    "/w",
			Env:    applet.Environ([]string{"TZ=UTC"}),
			Host:   applet.Host{Users: fakeUsers{}},
			Applet: "stat",
		}
		res := Stat.Run(context.Background(), inv)
		return stdout.String(), stderr.String(), res.Status
	}
	info, err := mem.Lstat("w/f")
	if err != nil {
		t.Fatal(err)
	}
	st, _ := vfs.StatOf(info)
	out, errText, status := run("stat", "f")
	if status != 0 || errText != "" {
		t.Fatalf("status %d: %s", status, errText)
	}
	want := fmt.Sprintf("  File: f\n"+
		"  Size: 5         \tBlocks: 8          IO Block: 4096   regular file\n"+
		"Device: %d,%d\tInode: %-11d Links: 1\n"+
		"Access: (0644/-rw-r--r--)  Uid: ( 1000/     ken)   Gid: ( 1000/     ken)\n"+
		"Access: 2020-01-02 03:04:05.123456789 +0000\n"+
		"Modify: 2021-06-07 08:09:10.000000005 +0000\n", major(st.Dev), minor(st.Dev), st.Ino)
	if !strings.HasPrefix(out, want) || !strings.HasSuffix(out, " Birth: -\n") {
		t.Errorf("stat f:\n%s\nwant a start of\n%s", out, want)
	}
	out, _, _ = run("stat", "-c", "%U %G %u %g|%X|%.3Y|%.Y|%.0X|%12Y|%-12Y|%012Y|%W|%w|%m", "f")
	if want := "ken ken 1000 1000|1577934245|1623053350.000|1623053350.000000005|1577934245|  1623053350|1623053350  |001623053350|0|-|/\n"; out != want {
		t.Errorf("stat -c: %q, want %q", out, want)
	}
	out, _, _ = run("stat", "-t", "l")
	if want := fmt.Sprintf("l 1 0 a1ff 1000 1000 %x %d 1 0 0 1577934245 1623053350 ", st.Dev, st.Ino+1); !strings.HasPrefix(out, want) || !strings.HasSuffix(out, " 0 4096\n") {
		t.Errorf("stat -t: %q, want a start of %q", out, want)
	}
	out, _, _ = run("stat", "-f", ".")
	if want := "  File: .\n    ID: "; !strings.HasPrefix(out, want) || !strings.Contains(out, "Namelen: 255     Type: tmpfs\nBlock size: 4096       Fundamental block size: 4096\n") {
		t.Errorf("stat -f:\n%s", out)
	}
}

func TestDevice(t *testing.T) {
	tests := []struct {
		dev          uint64
		major, minor uint64
	}{
		{0x0103, 1, 3},
		{0x0831, 8, 0x31},
		{0x31, 0, 0x31},
		{0xfff_fff00 | 0x12, 0xfff, 0xfff12},
	}
	for _, test := range tests {
		if major(test.dev) != test.major || minor(test.dev) != test.minor {
			t.Errorf("%#x: %d,%d, want %d,%d", test.dev, major(test.dev), minor(test.dev), test.major, test.minor)
		}
	}
}

// TestZone tests the times of stat in the zones of TZ, as GNU stat 9.12
// shows them: a name, a POSIX TZ string, an empty TZ and a missing zone.
func TestZone(t *testing.T) {
	mem := vfs.NewMem()
	if err := applettest.MakeTree(mem, ".", []applettest.File{{Path: "w", Dir: true}, {Path: "w/f", Data: ""}}, 0o022); err != nil {
		t.Fatal(err)
	}
	mtime := time.Date(2021, 6, 7, 8, 9, 10, 5, time.UTC)
	if err := mem.Chtimes("w/f", mtime, mtime, false); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		tz   string
		want string
	}{
		{"TZ=Asia/Tokyo", "2021-06-07 17:09:10.000000005 +0900\n"},
		{"TZ=:Asia/Kolkata", "2021-06-07 13:39:10.000000005 +0530\n"},
		{"TZ=EST5EDT,M3.2.0,M11.1.0", "2021-06-07 04:09:10.000000005 -0400\n"},
		{"TZ=EST5EDT", "2021-06-07 04:09:10.000000005 -0400\n"},
		{"TZ=<+0545>-5:45", "2021-06-07 13:54:10.000000005 +0545\n"},
		{"TZ=", "2021-06-07 08:09:10.000000005 +0000\n"},
		{"TZ=Foo/Bar", "2021-06-07 08:09:10.000000005 +0000\n"},
	}
	// The terse format quotes the name, in the style of QUOTING_STYLE.
	tests = append(tests, struct {
		tz   string
		want string
	}{"QUOTING_STYLE=c", "\"f\" "})
	for _, test := range tests {
		var stdout, stderr bytes.Buffer
		args := []string{"stat", "-c", "%y", "f"}
		if strings.HasPrefix(test.tz, "QUOTING_STYLE") {
			args = []string{"stat", "-t", "f"}
		}
		inv := &applet.Invocation{
			Args:   args,
			Stdout: &stdout,
			Stderr: &stderr,
			FS:     applettest.System(mem),
			Dir:    "/w",
			Env:    applet.Environ([]string{test.tz}),
			Applet: "stat",
		}
		res := Stat.Run(context.Background(), inv)
		if res.Status != 0 || !strings.HasPrefix(stdout.String(), test.want) || len(args) == 4 && stdout.String() != test.want {
			t.Errorf("%s: %d %q %q, want %q", test.tz, res.Status, stderr.String(), stdout.String(), test.want)
		}
	}
}

// TestSecondsBeforeEpoch checks the fraction of times before 1970 against
// what GNU stat 9.13 gave on 2026-12-25.
func TestSecondsBeforeEpoch(t *testing.T) {
	tests := []struct {
		flags     string
		sec, nsec int64
		want      string
	}{
		{".", -2, 876543211, "-1.123456789"},
		{".1", -2, 876543211, "-1.1"},
		{".3", -2, 876543211, "-1.123"},
		{".0", -2, 876543211, "-2"},
		{"", -2, 876543211, "-2"},
		{".1", -1, 500000000, "-0.5"},
		{".1", -1, 0, "-1.0"},
	}
	for _, test := range tests {
		var b strings.Builder
		seconds(&b, test.flags, time.Unix(test.sec, test.nsec))
		if got := b.String(); got != test.want {
			t.Errorf("seconds(%q, %d, %d) = %q, want %q", test.flags, test.sec, test.nsec, got, test.want)
		}
	}
}
