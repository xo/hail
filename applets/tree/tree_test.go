package tree

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of tree and compares the answers with tree
// 2.3.2.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Tree)
}

// fakeTerms is a part Terms of the host whose terminal is the writer
// term.
type fakeTerms struct {
	term any
}

func (f fakeTerms) IsTerminal(file any) bool {
	return file == f.term
}

func (f fakeTerms) Name(any) (string, error) {
	return "/dev/pts/1", nil
}

func (f fakeTerms) Attr(file any) (applet.Termios, error) {
	if file != f.term {
		return applet.Termios{}, syscall.ENOTTY
	}
	return applet.Termios{}, nil
}

func (f fakeTerms) SetAttr(any, int, applet.Termios) error {
	return nil
}

func (f fakeTerms) Size(any) (applet.WinSize, error) {
	return applet.WinSize{Rows: 24, Cols: 80}, nil
}

func (f fakeTerms) SetSize(any, applet.WinSize) error {
	return nil
}

// fakeUsers knows the user 1000 and the group 1001.
type fakeUsers struct{}

func (fakeUsers) IDs() (applet.IDs, error) {
	return applet.IDs{UID: 1000, EUID: 1000, GID: 1000, EGID: 1000}, nil
}

func (fakeUsers) LookupUser(name string, uid int, byID bool) (applet.User, error) {
	if byID && uid == 1000 {
		return applet.User{Name: "alice", UID: 1000}, nil
	}
	return applet.User{}, applet.ErrNotFound
}

func (fakeUsers) LookupGroup(name string, gid int, byID bool) (applet.Group, error) {
	if byID && gid == 1001 {
		return applet.Group{Name: "staff", GID: 1001}, nil
	}
	return applet.Group{}, applet.ErrNotFound
}

// fakeClock stops at one time.
type fakeClock struct {
	now time.Time
}

func (c fakeClock) Now() time.Time {
	return c.now
}

func (c fakeClock) Sleep(ctx context.Context, d time.Duration) error {
	return nil
}

// file is one file of a test tree. A data of "/" makes a folder.
type file struct {
	name, data string
	mtime      time.Time
}

// newMem returns a file system in memory as root, with the folder w and
// the files files in it.
func newMem(t *testing.T, files []file) *vfs.Mem {
	t.Helper()
	mem := vfs.NewMemAs(0, 0, nil)
	if err := mem.Mkdir("w", 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		p := "w/" + f.name
		if f.data == "/" {
			if err := mem.Mkdir(p, 0o755); err != nil {
				t.Fatal(err)
			}
		} else {
			w, err := vfs.OpenFile(mem, p, vfs.O_WRONLY|vfs.O_CREATE, 0o644)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := w.Write([]byte(f.data)); err != nil {
				t.Fatal(err)
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
		}
		if !f.mtime.IsZero() {
			if err := vfs.Chtimes(mem, p, f.mtime, f.mtime, true); err != nil {
				t.Fatal(err)
			}
		}
	}
	return mem
}

// runTree runs tree in /w of mem with the environment env and the
// arguments args. When term is true, the standard output is a terminal.
func runTree(t *testing.T, mem *vfs.Mem, env []string, term bool, args ...string) (string, string, applet.Result) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	host := applet.Host{
		Users: fakeUsers{},
		Clock: fakeClock{time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)},
	}
	if term {
		host.Terms = fakeTerms{term: &stdout}
	}
	inv := &applet.Invocation{
		Args:   append([]string{"tree"}, args...),
		Stdin:  strings.NewReader(""),
		Stdout: &stdout,
		Stderr: &stderr,
		FS:     mem,
		Dir:    "/w",
		Env:    applet.Environ(append([]string{"LC_ALL=C", "TZ=UTC"}, env...)),
		Umask:  0o022,
		Host:   host,
		Applet: "tree",
		Direct: true,
	}
	res := Tree.Run(context.Background(), inv)
	return stdout.String(), stderr.String(), res
}

// TestHTMLColors checks that -H writes no colors on a terminal. The cases
// in testdata/applets/tree.yaml hold the other colors on a terminal. The
// head of a page of tree is not a golden case, because hail writes its
// own.
func TestHTMLColors(t *testing.T) {
	mem := newMem(t, []file{{name: "d", data: "/"}, {name: "f", data: "x"}})
	out, errText, res := runTree(t, mem, []string{"TERM=xterm", "LS_COLORS=di=35", "CLICOLOR_FORCE=1"}, true, "-H", ".")
	if strings.Contains(out, "\x1b") || errText != "" || res.Status != 0 {
		t.Errorf("stdout %q, stderr %q, status %d", out, errText, res.Status)
	}
}

// TestModeColors checks su, sg, st, tw and ow against what tree 2.3.2 gave
// on the host. The golden cases hold fewer of the keys.
func TestModeColors(t *testing.T) {
	mem := newMem(t, []file{
		{name: "both", data: ""}, {name: "ow", data: "/"}, {name: "sgid", data: ""},
		{name: "st", data: "/"}, {name: "sticky", data: "/"}, {name: "suid", data: ""},
	})
	for name, mode := range map[string]fs.FileMode{
		"both":   0o644 | fs.ModeSetuid | fs.ModeSetgid,
		"ow":     0o777,
		"sgid":   0o755 | fs.ModeSetgid,
		"st":     0o755 | fs.ModeSticky,
		"sticky": 0o777 | fs.ModeSticky,
		"suid":   0o755 | fs.ModeSetuid,
	} {
		if err := mem.Chmod("w/"+name, mode); err != nil {
			t.Fatal(err)
		}
	}
	for _, tt := range []struct {
		colors, want string
	}{
		{"su=41:sg=42:st=43:ow=44:tw=45:ex=32:di=35", "\x1b[35m.\x1b[0m\n|-- \x1b[41mboth\x1b[0m\n|-- \x1b[44mow\x1b[0m\n|-- \x1b[42msgid\x1b[0m\n" +
			"|-- \x1b[43mst\x1b[0m\n|-- \x1b[45msticky\x1b[0m\n`-- \x1b[41msuid\x1b[0m\n"},
		{"ow=44:di=35:ex=32", "\x1b[35m.\x1b[0m\n|-- both\n|-- \x1b[44mow\x1b[0m\n|-- \x1b[32msgid\x1b[0m\n" +
			"|-- \x1b[35mst\x1b[0m\n|-- \x1b[44msticky\x1b[0m\n`-- \x1b[32msuid\x1b[0m\n"},
		{"st=43:di=35", "\x1b[35m.\x1b[0m\n|-- both\n|-- \x1b[35mow\x1b[0m\n|-- sgid\n" +
			"|-- \x1b[43mst\x1b[0m\n|-- \x1b[35msticky\x1b[0m\n`-- suid\n"},
		{"tw=45:di=35", "\x1b[35m.\x1b[0m\n|-- both\n|-- \x1b[35mow\x1b[0m\n|-- sgid\n" +
			"|-- \x1b[35mst\x1b[0m\n|-- \x1b[45msticky\x1b[0m\n`-- suid\n"},
	} {
		out, errText, res := runTree(t, mem, []string{"TERM=xterm", "LS_COLORS=" + tt.colors}, false, "-C", "--noreport")
		if out != tt.want || errText != "" || res.Status != 0 {
			t.Errorf("%s:\nstdout %q\nwant   %q\nstderr %q, status %d", tt.colors, out, tt.want, errText, res.Status)
		}
	}
}

// TestSizes checks -s, -h, --si and --du on files of known sizes. The
// sizes of the folders depend on the file system.
func TestSizes(t *testing.T) {
	mem := newMem(t, []file{
		{name: "s1", data: strings.Repeat("x", 1023)},
		{name: "s2", data: strings.Repeat("x", 1024)},
		{name: "s3", data: strings.Repeat("x", 10240)},
		{name: "s4", data: strings.Repeat("x", 1536000)},
		{name: "s5", data: strings.Repeat("x", 999)},
	})
	for _, tt := range []struct {
		args []string
		want []string
	}{
		{[]string{"-s"}, []string{"|-- [       1023]  s1\n", "`-- [        999]  s5\n"}},
		{[]string{"-h"}, []string{"[1023]  s1\n", "[1.0K]  s2\n", "[ 10K]  s3\n", "[1.5M]  s4\n", "[ 999]  s5\n"}},
		{[]string{"--si"}, []string{"[1.0k]  s1\n", "[1.0k]  s2\n", "[ 10k]  s3\n", "[1.5M]  s4\n", "[ 999]  s5\n"}},
		{[]string{"--sort=size", "-s"}, []string{"[    1536000]  s4\n|-- [      10240]  s3\n"}},
		{[]string{"-s", "--du"}, []string{" bytes used in 1 directory, 5 files\n"}},
		{[]string{"-h", "--du"}, []string{" used in 1 directory, 5 files\n"}},
		// -J writes a size with a unit as a string, and -X the number.
		{[]string{"-J", "-h"}, []string{`{"type":"file","name":"s3","size":"10K"}`, `{"type":"file","name":"s1","size":"1023"}`}},
		{[]string{"-J", "-s"}, []string{`{"type":"file","name":"s3","size":10240}`}},
		{[]string{"-X", "--si"}, []string{`<file name="s3" size="10240"></file>`}},
	} {
		out, errText, res := runTree(t, mem, nil, false, tt.args...)
		for _, w := range tt.want {
			if !strings.Contains(out, w) || errText != "" || res.Status != 0 {
				t.Errorf("%v: stdout %q lacks %q (stderr %q, status %d)", tt.args, out, w, errText, res.Status)
			}
		}
	}
}

// TestOwnersAndTimes checks -u, -g, -D, --timefmt, -t and -r with a clock
// and users of the test.
func TestOwnersAndTimes(t *testing.T) {
	old := time.Date(2000, 1, 2, 3, 4, 0, 0, time.UTC)
	recent := time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)
	mem := newMem(t, []file{
		{name: "a", data: "", mtime: recent},
		{name: "b", data: "", mtime: old},
	})
	if err := mem.Chown("w/a", 1000, 1001); err != nil {
		t.Fatal(err)
	}
	if err := mem.Chown("w/b", 7, 8); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"-ug", "--noreport"}, ""},
		{[]string{"-D", "-t", "--noreport", "."}, ""},
		{[]string{"-t", "-r", "-i", "--noreport"}, ".\na\nb\n"},
		{[]string{"--timefmt", "%Y-%m-%d", "-t", "--noreport"}, ""},
	} {
		out, errText, res := runTree(t, mem, nil, false, tt.args...)
		if errText != "" || res.Status != 0 || tt.want != "" && out != tt.want {
			t.Errorf("%v: stdout %q, stderr %q, status %d", tt.args, out, errText, res.Status)
		}
		switch tt.args[0] {
		case "-ug":
			if !strings.Contains(out, "|-- [alice    staff   ]  a\n") || !strings.Contains(out, "`-- [7        8       ]  b\n") {
				t.Errorf("-ug: stdout %q", out)
			}
		case "-D":
			if !strings.Contains(out, "|-- [Jan  2  2000]  b\n`-- [Dec  1 09:30]  a\n") {
				t.Errorf("-D: stdout %q", out)
			}
		case "--timefmt":
			if !strings.Contains(out, "|-- [2000-01-02]  b\n`-- [2026-12-01]  a\n") {
				t.Errorf("--timefmt: stdout %q", out)
			}
		}
	}
}

// TestFromFileStat checks the owners, the times, the inodes and the
// devices that --fromfile shows: those of the list for the top, and 0 for
// the other nodes, as tree 2.3.2 shows them. They depend on the host, so
// that a golden case cannot hold them.
func TestFromFileStat(t *testing.T) {
	recent := time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)
	mem := newMem(t, []file{{name: "list", data: "a/b\nc\n", mtime: recent}})
	if err := mem.Chown("w/list", 1000, 1001); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		args []string
		want []string
	}{
		{[]string{"-ugD"}, []string{"[alice    staff    Dec  1 09:30]  list\n", "-- [0        0        Jan  1  1970]  a\n"}},
		{[]string{"--inodes", "--device"}, []string{"-- [      0   0]  c\n"}},
		{[]string{"-J", "-ug"}, []string{`{"type":"directory","name":"a","user":"0","group":"0","contents":[`}},
	} {
		out, errText, res := runTree(t, mem, nil, false, append([]string{"--fromfile"}, append(tt.args, "list")...)...)
		for _, w := range tt.want {
			if !strings.Contains(out, w) || errText != "" || res.Status != 0 {
				t.Errorf("%v: stdout %q lacks %q (stderr %q, status %d)", tt.args, out, w, errText, res.Status)
			}
		}
	}
}

// TestNames checks names with a tab or a CR, which a golden file cannot
// hold.
func TestNames(t *testing.T) {
	mem := newMem(t, []file{{name: "t\tb", data: ""}, {name: "c\rr", data: ""}})
	for _, tt := range []struct {
		env  []string
		args []string
		want string
	}{
		{nil, nil, ".\n|-- c\\rr\n`-- t\\tb\n"},
		{nil, []string{"-q"}, ".\n|-- c\\rr\n`-- t\\tb\n"},
		{[]string{"LC_ALL=C.UTF-8"}, nil, ".\n\u251c\u2500\u2500 c\\015r\n\u2514\u2500\u2500 t\\011b\n"},
		{[]string{"LC_ALL=C.UTF-8"}, []string{"-q"}, ".\n\u251c\u2500\u2500 c?r\n\u2514\u2500\u2500 t?b\n"},
		{nil, []string{"-N"}, ".\n|-- c\rr\n`-- t\tb\n"},
	} {
		out, _, _ := runTree(t, mem, tt.env, false, append([]string{"--noreport"}, tt.args...)...)
		if out != tt.want {
			t.Errorf("%v %v: stdout %q, want %q", tt.env, tt.args, out, tt.want)
		}
	}
}

// TestUsage holds what tree 2.3.2 does with an option that it does not
// know: a message and its usage on the standard error, and the status 1.
// The usage of hail is in its own words, so it is not a golden case.
func TestUsage(t *testing.T) {
	mem := newMem(t, nil)
	for _, tt := range []struct {
		args  []string
		first string
	}{
		{[]string{"-z"}, "tree: Invalid argument -`z'.\n"},
		{[]string{"-V"}, "tree: Invalid argument -`V'.\n"},
		{[]string{"--zz"}, "tree: Invalid argument `--zz'.\n"},
		{[]string{"--level=1"}, "tree: Invalid argument `--level=1'.\n"},
		{[]string{"--charset"}, "tree: Missing argument to --charset\n"},
	} {
		out, errText, res := runTree(t, mem, nil, false, tt.args...)
		if out != "" || res.Status != 1 || !strings.HasPrefix(errText, tt.first) {
			t.Errorf("%v: stdout %q, stderr %q, status %d", tt.args, out, errText, res.Status)
		}
	}
	out, errText, res := runTree(t, mem, nil, false, "--help")
	if res.Status != 0 || errText != "" || !strings.HasPrefix(out, "usage: tree ") {
		t.Errorf("--help: stdout %q, stderr %q, status %d", out, errText, res.Status)
	}
}

// TestUnreadable checks a folder np and a file uf that tree cannot open,
// as a user who is not root, against what tree 2.3.2 gave on the host. The
// golden cases cannot hold them. tree counts np as an error only below a
// top folder, and only when it does not read the whole tree first, as for
// --du. After such an error, each node of -J that tree does not enter
// takes an empty list of contents.
func TestUnreadable(t *testing.T) {
	mem := vfs.NewMemAs(1000, 1000, nil)
	for _, d := range []string{"w", "w/np", "w/z"} {
		if err := mem.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"w/uf", "w/z/f"} {
		w, err := vfs.OpenFile(mem, f, vfs.O_WRONLY|vfs.O_CREATE, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte("x\n")); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{"w/np", "w/uf"} {
		if err := mem.Chmod(p, 0); err != nil {
			t.Fatal(err)
		}
	}
	jsonReport := ",    {\"type\":\"report\",\"directories\":%d,\"files\":%d}\n]\n"
	for _, tt := range []struct {
		args   []string
		want   string
		stderr string
		status int
	}{
		{[]string{}, ".\n|-- np  [error opening dir]\n|-- uf\n`-- z\n    `-- f\n\n3 directories, 2 files\n", "", 2},
		{[]string{"np"}, "np  [error opening dir]\n\n0 directories, 1 file\n", "", 0},
		{[]string{"-J", "np"}, "[\n    {\"type\":\"directory\",\"name\":\"np\",\"contents\":[{\"error\": \"error opening dir\"}\n    ]}\n" +
			fmt.Sprintf(jsonReport, 0, 1), "", 0},
		{[]string{"-X", "np"}, "<?xml version=\"1.0\"?>\n<tree>\n    <directory name=\"np\"><error>error opening dir</error>\n    </directory>\n" +
			"    <report>\n        <directories>0</directories>\n        <files>1</files>\n    </report>\n</tree>\n", "", 0},
		{[]string{"-J", "."}, "[\n    {\"type\":\"directory\",\"name\":\".\",\"contents\":[\n" +
			"        {\"type\":\"directory\",\"name\":\"np\",\"contents\":[{\"error\": \"error opening dir\"}    ]},\n" +
			"        {\"type\":\"file\",\"name\":\"uf\",\"contents\":[    ]},\n" +
			"        {\"type\":\"directory\",\"name\":\"z\",\"contents\":[\n" +
			"            {\"type\":\"file\",\"name\":\"f\",\"contents\":[    ]}\n        ]}\n    ]}\n" + fmt.Sprintf(jsonReport, 3, 2), "", 2},
		{[]string{"-X", "."}, "<?xml version=\"1.0\"?>\n<tree>\n    <directory name=\".\">\n" +
			"        <directory name=\"np\"><error>error opening dir</error></directory>\n        <file name=\"uf\"></file>\n" +
			"        <directory name=\"z\">\n            <file name=\"f\"></file>\n        </directory>\n    </directory>\n" +
			"    <report>\n        <directories>3</directories>\n        <files>2</files>\n    </report>\n</tree>\n", "", 2},
		{[]string{"-J", "--du", "."}, "[\n    {\"type\":\"directory\",\"name\":\".\",\"size\":204,\"contents\":[\n" +
			"        {\"type\":\"directory\",\"name\":\"np\",\"size\":40,\"contents\":[{\"error\": \"error opening dir\"}    ]},\n" +
			"        {\"type\":\"file\",\"name\":\"uf\",\"size\":2},\n" +
			"        {\"type\":\"directory\",\"name\":\"z\",\"size\":62,\"contents\":[\n" +
			"            {\"type\":\"file\",\"name\":\"f\",\"size\":2}\n        ]}\n    ]}\n" +
			",    {\"type\":\"report\",\"size\":204,\"directories\":3,\"files\":2}\n]\n", "", 0},
		{[]string{"-J", "np", "z"}, "[\n    {\"type\":\"directory\",\"name\":\"np\",\"contents\":[{\"error\": \"error opening dir\"},\n    ]},\n" +
			"    {\"type\":\"directory\",\"name\":\"z\",\"contents\":[\n        {\"type\":\"file\",\"name\":\"f\"}\n    ]}\n" +
			fmt.Sprintf(jsonReport, 1, 2), "", 0},
		{[]string{"--fromfile", "uf"}, "uf  [error opening dir]\n\n0 directories, 1 file\n", "tree: Error opening uf for reading.\n", 0},
		{[]string{"--fromfile", "-J", "np", "z"}, "[\n    {\"type\":\"directory\",\"name\":\"np\",\"contents\":[{\"error\": \"error opening dir\"},\n    ]},\n" +
			"    {\"type\":\"directory\",\"name\":\"z\",\"contents\":[{\"error\": \"error opening dir\"}\n    ]}\n" +
			fmt.Sprintf(jsonReport, 0, 2), "tree: Error opening np for reading.\n", 0},
	} {
		out, errText, res := runTree(t, mem, nil, false, tt.args...)
		if out != tt.want || errText != tt.stderr || res.Status != tt.status {
			t.Errorf("tree %q: stdout\n%s\nwant\n%s\nstderr %q, want %q, status %d, want %d",
				tt.args, out, tt.want, errText, tt.stderr, res.Status, tt.status)
		}
	}
}

// TestHTML checks the lines of -H. The head and the foot of the page are
// those of hail.
func TestHTML(t *testing.T) {
	mem := newMem(t, []file{{name: "d", data: "/"}, {name: "d/b.c", data: ""}, {name: "d/sub", data: "/"}, {name: "d/sub/z", data: ""}})
	out, _, res := runTree(t, mem, nil, false, "-H", "http://x", "-T", "A & B", "d")
	for _, w := range []string{
		"<title>A &amp; B</title>",
		"\t<a href=\"http://xd/\">d</a><br>\n",
		"\t|--&nbsp;<a href=\"http://xd/b.c\">b.c</a><br>\n",
		"\t`--&nbsp;<a href=\"http://xd/sub/\">sub</a><br>\n",
		"\t&nbsp;&nbsp;&nbsp;&nbsp;`--&nbsp;<a href=\"http://xd/sub/z\">z</a><br>\n",
		"2 directories, 2 files\n",
	} {
		if !strings.Contains(out, w) || res.Status != 0 {
			t.Errorf("stdout %q lacks %q", out, w)
		}
	}
	out, _, _ = runTree(t, mem, nil, false, "-H", ".", "--nolinks", "d/sub")
	if !strings.Contains(out, "\t<a>d/sub</a><br>\n\t`--&nbsp;<a>z</a><br>\n") {
		t.Errorf("--nolinks: stdout %q", out)
	}
}

// TestHTMLClass checks the classes of -C -H for the kinds of file that a
// golden case cannot make, against what tree 2.3.2 gave on the host.
func TestHTMLClass(t *testing.T) {
	for _, tt := range []struct {
		mode fs.FileMode
		want string
	}{
		{fs.ModeDir | 0o700, "DIR"},
		{fs.ModeDir, "DIR"},
		{0o644, "NORM"},
		{0o100, "EXEC"},
		{fs.ModeNamedPipe | 0o644, "FIFO"},
		{fs.ModeNamedPipe | 0o755, "EXEC"},
		{fs.ModeSocket | 0o644, "SOCK"},
		{fs.ModeSocket | 0o755, "EXEC"},
		{fs.ModeDevice | fs.ModeCharDevice | 0o666, "NORM"},
		{fs.ModeDevice | 0o660, "NORM"},
		{fs.ModeSymlink | 0o777, "EXEC"},
	} {
		if got := htmlClass(tt.mode); got != tt.want {
			t.Errorf("htmlClass(%v) = %s, want %s", tt.mode, got, tt.want)
		}
	}
	mem := newMem(t, []file{{name: "d", data: "/"}})
	if err := mem.Mkfifo("w/d/fifo", 0o644); err != nil {
		t.Fatal(err)
	}
	if err := mem.Mkfifo("w/d/xfifo", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := mem.Symlink("fifo", "w/d/tofifo"); err != nil {
		t.Fatal(err)
	}
	out, _, _ := runTree(t, mem, nil, false, "-C", "-H", ".", "--hintro=none", "--houtro=none", "d")
	want := "\t<a class=\"DIR\" href=\".d/\">d</a><br>\n" +
		"\t|--&nbsp;<a class=\"FIFO\" href=\".d/fifo\">fifo</a><br>\n" +
		"\t|--&nbsp;<a class=\"FIFO\" href=\".d/tofifo\">tofifo</a><br>\n" +
		"\t`--&nbsp;<a class=\"EXEC\" href=\".d/xfifo\">xfifo</a><br>\n" +
		"<br><br><p>\n\n1 directory, 3 files\n\n</p>\n"
	if out != want {
		t.Errorf("stdout %q, want %q", out, want)
	}
}

// TestURLEncode checks the paths of the links of -H.
func TestURLEncode(t *testing.T) {
	for in, want := range map[string]string{
		"a/b.c":        "a/b.c",
		"-_.~/":        "-_.~/",
		"a b":          "a%20b",
		"%#?&\"'<>":    "%25%23%3F%26%22%27%3C%3E",
		"\x01\n\t\x7f": "%01%0A%09%7F",
		"\xc3\xa9":     "%FFFFFFC3%FFFFFFA9",
	} {
		if got := urlEncode(in); got != want {
			t.Errorf("urlEncode(%q) = %q, want %q", in, got, want)
		}
	}
}
