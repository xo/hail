package pstree

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
	"github.com/xo/terminfo"
)

// TestGolden runs the cases of pstree and compares the answers with
// psmisc.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Pstree)
}

// memProc returns a file system in memory with the files of testdata/proc
// in /proc, the users of the tests in /etc/passwd, and the terminfo
// database of the tests.
func memProc(t *testing.T) *vfs.Mem {
	t.Helper()
	mem := vfs.NewMem()
	if err := mem.Mkdir("etc", 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, mem, "etc/passwd", "root:x:0:0::/root:/bin/sh\nhttp:x:33:33::/srv/http:/bin/sh\n"+
		"dbus:x:81:81::/:/bin/sh\nken:x:1000:1000::/home/ken:/bin/sh\nnobody:x:65534:65534::/:/bin/sh\n")
	err := filepath.WalkDir(filepath.Join("testdata", "proc"), func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := filepath.ToSlash(strings.TrimPrefix(p, "testdata"+string(filepath.Separator)))
		if d.IsDir() {
			return mem.Mkdir(name, 0o755)
		}
		buf, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		writeFile(t, mem, name, string(buf))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"usr", "usr/share", "usr/share/terminfo", "usr/share/terminfo/d", "usr/share/terminfo/v", "usr/share/terminfo/x"} {
		if err := mem.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// The strings of the entries are those of ncurses, for the highlight.
	sgr := "%?%p9%t\x1b(0%e\x1b(B%;\x1b[0%?%p6%t;1%;%?%p5%t;2%;%?%p2%t;4%;%?%p1%p3%|%t;7%;%?%p4%t;5%;%?%p7%t;8%;m"
	writeFile(t, mem, "usr/share/terminfo/x/xterm", entry("xterm", map[int]string{
		terminfo.EnterBoldMode: "\x1b[1m", terminfo.ExitAttributeMode: "\x1b(B\x1b[m",
		terminfo.ExitAltCharsetMode: "\x1b(B", terminfo.SetAttributes: sgr,
	}))
	writeFile(t, mem, "usr/share/terminfo/v/vt100", entry("vt100", map[int]string{
		terminfo.EnterBoldMode: "\x1b[1m$<2>", terminfo.ExitAttributeMode: "\x1b[m\x0f$<2>",
		terminfo.ExitAltCharsetMode: "\x0f",
		terminfo.SetAttributes:      "\x1b[0%?%p1%p6%|%t;1%;%?%p2%t;4%;%?%p1%p3%|%t;7%;%?%p4%t;5%;m%?%p9%t\x0e%e\x0f%;$<2>",
	}))
	writeFile(t, mem, "usr/share/terminfo/d/dumb", entry("dumb", nil))
	return mem
}

// entry returns a compiled terminfo entry in the legacy format of ncurses,
// with the name name and the string capabilities caps.
func entry(name string, caps map[int]string) string {
	n := 0
	for i := range caps {
		n = max(n, i+1)
	}
	names := name + "\x00"
	var table []byte
	offsets := make([]int, n)
	for i := range offsets {
		offsets[i] = -1
		if s, ok := caps[i]; ok {
			offsets[i] = len(table)
			table = append(append(table, s...), 0)
		}
	}
	var b []byte
	for _, v := range []int{0o432, len(names), 0, 0, n, len(table)} {
		b = binary.LittleEndian.AppendUint16(b, uint16(int16(v)))
	}
	b = append(b, names...)
	if len(b)%2 != 0 {
		b = append(b, 0)
	}
	for _, v := range offsets {
		b = binary.LittleEndian.AppendUint16(b, uint16(int16(v)))
	}
	return string(append(b, table...))
}

// writeFile writes the file name of mem.
func writeFile(t *testing.T, mem *vfs.Mem, name, data string) {
	t.Helper()
	f, err := vfs.OpenFile(mem, name, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte(data)); err != nil {
		t.Fatal(err)
	}
	f.Close()
}

// runPstree runs pstree on the file system mem with the variables env. With
// cols above 0, the standard output is a terminal of cols columns.
func runPstree(mem *vfs.Mem, env []string, cols int, args ...string) (string, string, int) {
	var stdout, stderr bytes.Buffer
	var terms applet.Terminals
	if cols > 0 {
		terms = applettest.NewTerms(applet.WinSize{Cols: uint16(cols), Rows: 30}, &stdout)
	}
	inv := &applet.Invocation{
		Args: append([]string{"pstree"}, args...), Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr,
		FS: mem, Dir: "/", Env: append(applet.Environ{"LC_ALL=C"}, env...),
		Host: applet.Host{
			Procs: &applet.FileProcs{FS: mem}, Terms: terms,
			Users: &applet.FileUsers{FS: mem, Process: &applet.IDs{}},
		},
	}
	st := Pstree.Run(context.Background(), inv).Status
	return stdout.String(), stderr.String(), st
}

// TestListings compares the trees of a /proc in memory with what pstree of
// psmisc 23.7 printed for the same files. Line N of testdata/cases.txt
// holds the variables and the arguments of a case, and testdata/caseNNN.out
// its standard output, a line with its status, and its standard error. A
// script ran pstree in a new user and mount namespace, with testdata/proc
// mounted on /proc, the folder of each process owned by its effective user,
// and the users of memProc in /etc/passwd. "<usage>" stands for the help of
// psmisc, which is under the GPL. hail writes its own line there.
func TestListings(t *testing.T) {
	mem := memProc(t)
	buf, err := os.ReadFile(filepath.Join("testdata", "cases.txt"))
	if err != nil {
		t.Fatal(err)
	}
	for i, line := range strings.Split(strings.TrimSpace(string(buf)), "\n") {
		want, err := os.ReadFile(filepath.Join("testdata", "case"+pad(i+1)+".out"))
		if err != nil {
			t.Fatal(err)
		}
		var env, args []string
		for _, f := range strings.Fields(line) {
			if len(args) == 0 && strings.Contains(f, "=") {
				env = append(env, f)
				continue
			}
			args = append(args, f)
		}
		stdout, stderr, st := runPstree(mem, env, 0, args[1:]...)
		got := stdout + "--- status " + strconv.Itoa(st) + "\n" + stderr
		if strings.HasSuffix(string(want), "<usage>\n") {
			got = stdout + "--- status " + strconv.Itoa(st) + "\n"
			if strings.HasSuffix(stderr, "Try 'pstree --help' for more information.\n") {
				got += "<usage>\n"
			} else {
				got += stderr
			}
		}
		if got != string(want) {
			t.Errorf("%s:\ngot:\n%s\nwant:\n%s", line, got, want)
		}
	}
}

// pad returns n with three digits.
func pad(n int) string {
	s := strconv.Itoa(n)
	for len(s) < 3 {
		s = "0" + s
	}
	return s
}

// TestTerminal checks the drawing on a terminal: UTF-8 in a UTF-8 locale,
// ASCII in the C locale, and the width of the terminal.
func TestTerminal(t *testing.T) {
	mem := memProc(t)
	for _, tt := range []struct {
		env  []string
		cols int
		args []string
		want string
	}{
		{[]string{"LC_ALL=C.UTF-8"}, 80, []string{"212"}, "bash\u2500\u252c\u25003*[sleep]\n     \u251c\u2500sudo\u2500\u2500\u2500bash\u2500\u2500\u2500top\n     \u2514\u2500vim\n"},
		{nil, 80, []string{"212"}, "bash-+-3*[sleep]\n     |-sudo---bash---top\n     `-vim\n"},
		{[]string{"LC_ALL=C.UTF-8"}, 80, []string{"-A", "212"}, "bash-+-3*[sleep]\n     |-sudo---bash---top\n     `-vim\n"},
		{nil, 12, []string{"212"}, "bash-+-3*[s+\n     |-sudo+\n     `-vim\n"},
		{[]string{"COLUMNS=14"}, 12, []string{"212"}, "bash-+-3*[sle+\n     |-sudo--+\n     `-vim\n"},
	} {
		got, stderr, st := runPstree(mem, tt.env, tt.cols, tt.args...)
		if got != tt.want || stderr != "" || st != 0 {
			t.Errorf("%v %v on %d columns: got %q, %q, %d, want %q", tt.env, tt.args, tt.cols, got, stderr, st, tt.want)
		}
	}
}

// TestUnsupported checks the flags that hail does not have.
func TestUnsupported(t *testing.T) {
	mem := memProc(t)
	for _, flag := range []string{"-S", "-Z", "-N", "-C"} {
		args := []string{flag}
		switch flag {
		case "-N":
			args = append(args, "pid")
		case "-C":
			args = append(args, "age")
		}
		got, stderr, st := runPstree(mem, nil, 0, args...)
		want := "pstree: " + flag + " is not supported by this pstree\n"
		if got != "" || stderr != want || st != 1 {
			t.Errorf("%v: got %q, %q, %d", args, got, stderr, st)
		}
	}
}

// TestNoProc checks a host with no /proc, as on macOS and the BSD systems.
func TestNoProc(t *testing.T) {
	var stdout, stderr bytes.Buffer
	inv := &applet.Invocation{
		Args: []string{"pstree"}, Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr,
		FS: vfs.NewMem(), Dir: "/", Env: applet.Environ{"LC_ALL=C"},
	}
	st := Pstree.Run(context.Background(), inv).Status
	if st != 1 || stdout.Len() != 0 || !strings.HasPrefix(stderr.String(), "/proc: ") {
		t.Errorf("got %q, %q, %d", stdout.String(), stderr.String(), st)
	}
}

// TestArgs checks how the arguments of a process are split.
func TestArgs(t *testing.T) {
	for _, tt := range []struct {
		cmdline string
		argc    int
		argv    []string
	}{
		{"", -1, nil},
		{"a", 0, nil},
		{"a\x00", 1, []string{""}},
		{"a\x00b\x00", 2, []string{"b", ""}},
		{"a\x00\x00b\x00c\x00", 3, []string{"", "b", "c"}},
		{"a\x00b\x00c", 2, []string{"b", "c"}},
		{"\x00\x00\x00", 1, []string{""}},
	} {
		var n node
		n.setArgs([]byte(tt.cmdline))
		if n.argc != tt.argc || strings.Join(n.argv, "|") != strings.Join(tt.argv, "|") {
			t.Errorf("%q: got %d %q, want %d %q", tt.cmdline, n.argc, n.argv, tt.argc, tt.argv)
		}
	}
}

// TestNoDatabase highlights a process on a terminal that the system does not
// know.
func TestNoDatabase(t *testing.T) {
	inv := &applet.Invocation{Stdout: io.Discard, FS: vfs.NewMem(), Dir: "/", Env: applet.Environ{"TERM=linux"}}
	if p := newPrinter(inv, &options{highlight: 1}); p.bold != "\x1b[1m" || p.normal == "" {
		t.Errorf("got %q and %q", p.bold, p.normal)
	}
}
