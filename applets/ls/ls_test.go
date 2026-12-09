package ls

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of ls and compares the answers with GNU ls.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Ls)
}

// TestGoldenDir runs the cases of dir and compares the answers with GNU
// dir.
func TestGoldenDir(t *testing.T) {
	applettest.Golden(t, Dir)
}

// TestGoldenVdir runs the cases of vdir and compares the answers with GNU
// vdir.
func TestGoldenVdir(t *testing.T) {
	applettest.Golden(t, Vdir)
}

// fakeUsers is a database of users that knows ken, whose user and group
// IDs are 1000.
type fakeUsers struct{}

// IDs returns no IDs.
func (fakeUsers) IDs() (applet.IDs, error) {
	return applet.IDs{}, nil
}

// LookupUser finds ken.
func (fakeUsers) LookupUser(name string, uid int, byID bool) (applet.User, error) {
	if byID && uid == 1000 || !byID && name == "ken" {
		return applet.User{Name: "ken", UID: 1000, GID: 1000}, nil
	}
	return applet.User{}, applet.ErrNotFound
}

// LookupGroup finds the group staff.
func (fakeUsers) LookupGroup(name string, gid int, byID bool) (applet.Group, error) {
	if byID && gid == 1000 || !byID && name == "staff" {
		return applet.Group{Name: "staff", GID: 1000}, nil
	}
	return applet.Group{}, applet.ErrNotFound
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

// fakeSystem names the host box.
type fakeSystem struct {
	applet.System
}

// Uname returns the name box.
func (fakeSystem) Uname() (applet.Uname, error) {
	return applet.Uname{Nodename: "box"}, nil
}

// fakeTerms is a terminal of 20 columns.
type fakeTerms struct {
	applet.Terminals
}

// Attr reports a terminal.
func (fakeTerms) Attr(any) (applet.Termios, error) {
	return applet.Termios{}, nil
}

// Size reports 20 columns.
func (fakeTerms) Size(any) (applet.WinSize, error) {
	return applet.WinSize{Rows: 24, Cols: 20}, nil
}

// now is the time of the clock of the tests.
var now = time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

// newTree returns a tree in memory under /w, with files of known times and
// owners. Its user is root, which can give a file to another user.
func newTree(t *testing.T) *vfs.Mem {
	t.Helper()
	mem := vfs.NewMemAs(0, 0, nil)
	if err := mem.Mkdir("w", 0o755); err != nil {
		t.Fatal(err)
	}
	files := []applettest.File{
		{Path: "new", Data: "hello"},
		{Path: "old", Data: "x"},
		{Path: "future", Data: ""},
		{Path: "other", Data: "abcdefghijklmnopqrstuvwxyz"},
	}
	if err := applettest.MakeTree(mem, "w", files, 0o022); err != nil {
		t.Fatal(err)
	}
	times := []struct {
		name         string
		atime, mtime time.Time
	}{
		{"new", time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 5, 1, 10, 20, 30, 123456789, time.UTC)},
		{"old", time.Date(2026, 5, 31, 0, 0, 0, 0, time.UTC), time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)},
		{"future", time.Date(2019, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)},
		{"other", time.Date(2026, 5, 30, 0, 0, 0, 0, time.UTC), time.Date(2025, 12, 31, 23, 59, 0, 0, time.UTC)},
	}
	for _, tm := range times {
		if err := mem.Chtimes("w/"+tm.name, tm.atime, tm.mtime, false); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range files {
		uid, gid := 1000, 1000
		if f.Path == "other" {
			uid, gid = 2000, 3000
		}
		if err := mem.Chown("w/"+f.Path, uid, gid); err != nil {
			t.Fatal(err)
		}
	}
	return mem
}

// runLs runs the command c with the arguments args in the folder /w of
// mem, and returns what it wrote and its status.
func runLs(c *applet.Command, mem *vfs.Mem, host applet.Host, env []string, args ...string) (string, string, int) {
	var stdout, stderr bytes.Buffer
	if host.Clock == nil {
		host.Clock = fakeClock{now}
	}
	if host.Users == nil {
		host.Users = fakeUsers{}
	}
	inv := &applet.Invocation{
		Args:   args,
		Stdout: &stdout,
		Stderr: &stderr,
		FS:     applettest.System(mem),
		Dir:    "/w",
		Env:    applet.Environ(append([]string{"TZ=UTC"}, env...)),
		Host:   host,
		Applet: c.Name,
	}
	res := c.Run(context.Background(), inv)
	return stdout.String(), stderr.String(), res.Status
}

func TestLong(t *testing.T) {
	mem := newTree(t)
	tests := []struct {
		args []string
		env  []string
		want string
	}{
		{
			[]string{"ls", "-l"}, nil,
			"total 12\n" +
				"-rw-r--r-- 1 ken  staff  0 Jan  1  2027 future\n" +
				"-rw-r--r-- 1 ken  staff  5 May  1 10:20 new\n" +
				"-rw-r--r-- 1 ken  staff  1 Jan  2  2020 old\n" +
				"-rw-r--r-- 1 2000 3000  26 Dec 31 23:59 other\n",
		},
		{
			[]string{"ls", "-ln", "new", "other"}, nil,
			"-rw-r--r-- 1 1000 1000  5 May  1 10:20 new\n" +
				"-rw-r--r-- 1 2000 3000 26 Dec 31 23:59 other\n",
		},
		{
			[]string{"ls", "-o", "new"}, nil,
			"-rw-r--r-- 1 ken 5 May  1 10:20 new\n",
		},
		{
			[]string{"ls", "-g", "new"}, nil,
			"-rw-r--r-- 1 staff 5 May  1 10:20 new\n",
		},
		{
			[]string{"ls", "-lG", "new"}, nil,
			"-rw-r--r-- 1 ken 5 May  1 10:20 new\n",
		},
		{
			[]string{"ls", "-o", "-G", "new"}, nil,
			"-rw-r--r-- 1 ken 5 May  1 10:20 new\n",
		},
		{
			[]string{"ls", "-l", "--author", "new"}, nil,
			"-rw-r--r-- 1 ken staff ken 5 May  1 10:20 new\n",
		},
		{
			[]string{"ls", "-o", "--time-style=full-iso", "new"}, nil,
			"-rw-r--r-- 1 ken 5 2026-05-01 10:20:30.123456789 +0000 new\n",
		},
		{
			[]string{"ls", "-o", "--time-style=long-iso", "new", "old"}, nil,
			"-rw-r--r-- 1 ken 5 2026-05-01 10:20 new\n" +
				"-rw-r--r-- 1 ken 1 2020-01-02 03:04 old\n",
		},
		{
			[]string{"ls", "-o", "--time-style=iso", "new", "old"}, nil,
			"-rw-r--r-- 1 ken 5 05-01 10:20 new\n" +
				"-rw-r--r-- 1 ken 1 2020-01-02  old\n",
		},
		{
			[]string{"ls", "-o", "--time-style=+%s|%Y", "new"}, nil,
			"-rw-r--r-- 1 ken 5 1777630830|2026 new\n",
		},
		{
			[]string{"ls", "-o", "--time-style=+OLD %Y\nNEW %H", "new", "old", "future"}, nil,
			"-rw-r--r-- 1 ken 0 OLD 2027 future\n" +
				"-rw-r--r-- 1 ken 5 NEW 10 new\n" +
				"-rw-r--r-- 1 ken 1 OLD 2020 old\n",
		},
		{
			[]string{"ls", "-o", "new"}, []string{"TIME_STYLE=long-iso"},
			"-rw-r--r-- 1 ken 5 2026-05-01 10:20 new\n",
		},
		{
			[]string{"ls", "-o", "new"}, []string{"TZ=America/New_York"},
			"-rw-r--r-- 1 ken 5 May  1 06:20 new\n",
		},
		{
			[]string{"ls", "-lu", "--time-style=long-iso", "new", "old"}, nil,
			"-rw-r--r-- 1 ken staff 5 2020-01-01 00:00 new\n" +
				"-rw-r--r-- 1 ken staff 1 2026-05-31 00:00 old\n",
		},
		{
			[]string{"vdir", "new"}, nil,
			"-rw-r--r-- 1 ken staff 5 May  1 10:20 new\n",
		},
	}
	for _, test := range tests {
		c := Ls
		if test.args[0] == "vdir" {
			c = Vdir
		}
		out, errText, status := runLs(c, mem, applet.Host{}, test.env, test.args...)
		if status != 0 || errText != "" {
			t.Errorf("%q: status %d: %s", test.args, status, errText)
		}
		if out != test.want {
			t.Errorf("%q:\n%s\nwant:\n%s", test.args, out, test.want)
		}
	}
}

func TestSortTime(t *testing.T) {
	mem := newTree(t)
	tests := []struct {
		args []string
		want string
	}{
		{[]string{"ls", "-t"}, "future\nnew\nother\nold\n"},
		{[]string{"ls", "-tr"}, "old\nother\nnew\nfuture\n"},
		{[]string{"ls", "-u"}, "old\nother\nnew\nfuture\n"},
		{[]string{"ls", "--time=atime", "-r"}, "future\nnew\nother\nold\n"},
		{[]string{"ls", "-lu", "--sort=name", "-o", "--time-style=+"}, "total 12\n" +
			"-rw-r--r-- 1 ken   0  future\n" +
			"-rw-r--r-- 1 ken   5  new\n" +
			"-rw-r--r-- 1 ken   1  old\n" +
			"-rw-r--r-- 1 2000 26  other\n"},
		{[]string{"ls", "-ltu", "-g", "-G", "--time-style=+"}, "total 12\n" +
			"-rw-r--r-- 1  1  old\n" +
			"-rw-r--r-- 1 26  other\n" +
			"-rw-r--r-- 1  5  new\n" +
			"-rw-r--r-- 1  0  future\n"},
	}
	for _, test := range tests {
		out, errText, status := runLs(Ls, mem, applet.Host{}, nil, test.args...)
		if status != 0 || errText != "" {
			t.Errorf("%q: status %d: %s", test.args, status, errText)
		}
		if out != test.want {
			t.Errorf("%q:\n%s\nwant:\n%s", test.args, out, test.want)
		}
	}
}

func TestInodeAndLinks(t *testing.T) {
	mem := newTree(t)
	if err := mem.Link("w/new", "w/hard"); err != nil {
		t.Fatal(err)
	}
	info, err := mem.Lstat("w/new")
	if err != nil {
		t.Fatal(err)
	}
	st, _ := vfs.StatOf(info)
	out, errText, _ := runLs(Ls, mem, applet.Host{}, nil, "ls", "-ig", "--time-style=+", "hard", "new")
	want := fmt.Sprintf("%d -rw-r--r-- 2 staff 5  hard\n%d -rw-r--r-- 2 staff 5  new\n", st.Ino, st.Ino)
	if out != want || errText != "" {
		t.Errorf("ls -ig:\n%s%s\nwant:\n%s", out, errText, want)
	}
	out, _, _ = runLs(Ls, mem, applet.Host{}, nil, "ls", "-i", "new")
	if want := fmt.Sprintf("%d new\n", st.Ino); out != want {
		t.Errorf("ls -i: %q, want %q", out, want)
	}
	out, _, _ = runLs(Ls, mem, applet.Host{}, []string{"LS_COLORS=mh=44"}, "ls", "--color=always", "new")
	if want := "\x1b[0m\x1b[44mnew\x1b[0m\n"; out != want {
		t.Errorf("ls --color=always: %q, want %q", out, want)
	}
}

func TestDevice(t *testing.T) {
	mem := newTree(t)
	if err := mem.Mknod("w/null", fs.ModeDevice|fs.ModeCharDevice|0o666, 1<<8|3); err != nil {
		t.Skip("the memory tree makes no device:", err)
	}
	out, errText, _ := runLs(Ls, mem, applet.Host{}, nil, "ls", "-gG", "--time-style=+", "null", "new")
	want := "-rw-r--r-- 1    5  new\ncrw-rw-rw- 1 1, 3  null\n"
	if out != want || errText != "" {
		t.Errorf("ls -gG:\n%s%s\nwant:\n%s", out, errText, want)
	}
}

func TestUnknown(t *testing.T) {
	mem := vfs.NewMemAs(1000, 1000, nil)
	if err := mem.Mkdir("w", 0o755); err != nil {
		t.Fatal(err)
	}
	files := []applettest.File{{Path: "d", Dir: true}, {Path: "d/f", Data: ""}}
	if err := applettest.MakeTree(mem, "w", files, 0o022); err != nil {
		t.Fatal(err)
	}
	if err := mem.Chmod("w/d", 0o644); err != nil {
		t.Fatal(err)
	}
	out, errText, status := runLs(Ls, mem, applet.Host{}, nil, "ls", "-l", "d")
	// The time ? takes the width of the time 0.
	want := "total 0\n-????????? ? ? ? ?            ? f\n"
	if out != want || status != 1 || errText != "ls: cannot access 'd/f': Permission denied\n" {
		t.Errorf("ls -l d: status %d\n%s%s\nwant:\n%s", status, out, errText, want)
	}
}

func TestHyperlink(t *testing.T) {
	mem := newTree(t)
	host := applet.Host{System: fakeSystem{}}
	out, _, _ := runLs(Ls, mem, host, nil, "ls", "--hyperlink=always", "new")
	if want := "\x1b]8;;file://box/w/new\x1b\\new\x1b]8;;\x1b\\\n"; out != want {
		t.Errorf("ls --hyperlink: %q, want %q", out, want)
	}
}

func TestTerminal(t *testing.T) {
	mem := newTree(t)
	files := []applettest.File{{Path: "a b"}, {Path: "c\x01"}, {Path: "dddd"}, {Path: "eeee"}}
	if err := applettest.MakeTree(mem, "w", files, 0o022); err != nil {
		t.Fatal(err)
	}
	host := applet.Host{Terms: fakeTerms{}}
	out, errText, _ := runLs(Ls, mem, host, nil, "ls")
	// The style shell-escape escapes the byte 1, and -q does not change
	// it. The names without quotes move one column right.
	want := "'a b'\t     future\n" +
		"'c'$'\\001'   new\n" +
		" dddd\t     old\n" +
		" eeee\t     other\n"
	if out != want || errText != "" {
		t.Errorf("ls on a terminal:\n%s%s\nwant:\n%s", out, errText, want)
	}
	// The size of the terminal wins over COLUMNS.
	out, _, _ = runLs(Ls, mem, host, []string{"COLUMNS=5"}, "ls", "-N", "c\x01", "dddd")
	if want := "c?  dddd\n"; out != want {
		t.Errorf("ls -N on a terminal: %q, want %q", out, want)
	}
	out, _, _ = runLs(Ls, mem, host, nil, "ls", "--show-control-chars", "c\x01")
	if want := "'c'$'\\001'\n"; out != want {
		t.Errorf("ls --show-control-chars on a terminal: %q, want %q", out, want)
	}
}

// TestModeColors checks su, sg, st, ow and tw against what GNU ls 9.12
// gave on the host. A golden case cannot set these bits.
func TestModeColors(t *testing.T) {
	mem := vfs.NewMemAs(0, 0, nil)
	if err := mem.Mkdir("w", 0o755); err != nil {
		t.Fatal(err)
	}
	files := []applettest.File{
		{Path: "both"}, {Path: "ow", Dir: true}, {Path: "sgid"},
		{Path: "st", Dir: true}, {Path: "sticky", Dir: true}, {Path: "suid"},
	}
	if err := applettest.MakeTree(mem, "w", files, 0o022); err != nil {
		t.Fatal(err)
	}
	for name, mode := range map[string]fs.FileMode{
		"both":   0o644 | fs.ModeSetuid | fs.ModeSetgid,
		"ow":     fs.ModeDir | 0o777,
		"sgid":   0o755 | fs.ModeSetgid,
		"st":     fs.ModeDir | 0o755 | fs.ModeSticky,
		"sticky": fs.ModeDir | 0o777 | fs.ModeSticky,
		"suid":   0o755 | fs.ModeSetuid,
	} {
		if err := mem.Chmod("w/"+name, mode); err != nil {
			t.Fatal(err)
		}
	}
	tests := []struct {
		colors, want string
	}{
		{"", "both\now\nsgid\nst\nsticky\nsuid\n"},
		{"su=41:sg=42:st=43:ow=44:tw=45:ex=32:di=35", "\x1b[0m\x1b[41mboth\x1b[0m\n\x1b[44mow\x1b[0m\n\x1b[42msgid\x1b[0m\n\x1b[43mst\x1b[0m\n\x1b[45msticky\x1b[0m\n\x1b[41msuid\x1b[0m\n"},
		{"su=00:sg=0:tw=:ex=32", "both\n\x1b[0m\x1b[34;42mow\x1b[0m\n\x1b[32msgid\x1b[0m\n\x1b[37;44mst\x1b[0m\n\x1b[34;42msticky\x1b[0m\n\x1b[32msuid\x1b[0m\n"},
		{"ow=44:di=35:ex=32", "\x1b[0m\x1b[37;41mboth\x1b[0m\n\x1b[44mow\x1b[0m\n\x1b[30;43msgid\x1b[0m\n\x1b[37;44mst\x1b[0m\n\x1b[30;42msticky\x1b[0m\n\x1b[37;41msuid\x1b[0m\n"},
		{"st=43:di=35", "\x1b[0m\x1b[37;41mboth\x1b[0m\n\x1b[34;42mow\x1b[0m\n\x1b[30;43msgid\x1b[0m\n\x1b[43mst\x1b[0m\n\x1b[30;42msticky\x1b[0m\n\x1b[37;41msuid\x1b[0m\n"},
		{"tw=45:di=35", "\x1b[0m\x1b[37;41mboth\x1b[0m\n\x1b[34;42mow\x1b[0m\n\x1b[30;43msgid\x1b[0m\n\x1b[37;44mst\x1b[0m\n\x1b[45msticky\x1b[0m\n\x1b[37;41msuid\x1b[0m\n"},
		{"su=:sg=:ex=32", "both\n\x1b[0m\x1b[34;42mow\x1b[0m\n\x1b[32msgid\x1b[0m\n\x1b[37;44mst\x1b[0m\n\x1b[30;42msticky\x1b[0m\n\x1b[32msuid\x1b[0m\n"},
		{"ow=:di=35", "\x1b[0m\x1b[37;41mboth\x1b[0m\n\x1b[35mow\x1b[0m\n\x1b[30;43msgid\x1b[0m\n\x1b[37;44mst\x1b[0m\n\x1b[30;42msticky\x1b[0m\n\x1b[37;41msuid\x1b[0m\n"},
	}
	for _, tt := range tests {
		out, errText, status := runLs(Ls, mem, applet.Host{}, []string{"LS_COLORS=" + tt.colors}, "ls", "--color=always", "-1")
		if out != tt.want || errText != "" || status != 0 {
			t.Errorf("LS_COLORS=%s:\nstdout %q\nwant   %q\nstderr %q, status %d", tt.colors, out, tt.want, errText, status)
		}
	}
}

func TestCanceled(t *testing.T) {
	mem := newTree(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var stdout, stderr bytes.Buffer
	inv := &applet.Invocation{
		Args:   []string{"ls", "-R"},
		Stdout: &stdout,
		Stderr: &stderr,
		FS:     mem,
		Dir:    "/w",
		Host:   applet.Host{Clock: fakeClock{now}, Users: fakeUsers{}},
		Applet: "ls",
	}
	if res := Ls.Run(ctx, inv); res.Status == 0 {
		t.Errorf("ls -R after a cancel: status 0, out %q", stdout.String())
	}
}
