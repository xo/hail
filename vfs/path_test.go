package vfs

import (
	"errors"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// unixRules and windowsRules are the rules of the paths of each kind of
// platform. The tests use both on every platform.
var (
	unixRules    = pathRules{}
	windowsRules = pathRules{windows: true}
)

// TestIsAbs checks which paths are absolute under each set of rules.
func TestIsAbs(t *testing.T) {
	tests := []struct {
		p             string
		unix, windows bool
	}{
		{"", false, false},
		{"/", true, true},
		{"/a/b", true, true},
		{"/c/x", true, true},
		{"a/b", false, false},
		{".", false, false},
		{`\a`, false, false},
		{`C:\a`, false, true},
		{`c:/a`, false, true},
		{`C:`, false, false},
		{`C:a`, false, false},
		{`\\server\share`, false, true},
		{`\\server\share\a`, false, true},
		{`//server/share/a`, true, true},
		{`\\?\C:\a`, false, true},
		{`\\.\pipe\x`, false, true},
		{`1:\a`, false, true},
		{`\??\C:\a`, false, true},
	}
	for _, tt := range tests {
		if got := unixRules.isAbs(tt.p); got != tt.unix {
			t.Errorf("unix isAbs(%q) = %v, want %v", tt.p, got, tt.unix)
		}
		if got := windowsRules.isAbs(tt.p); got != tt.windows {
			t.Errorf("windows isAbs(%q) = %v, want %v", tt.p, got, tt.windows)
		}
	}
}

// TestHostRules checks the rules of this platform against path/filepath.
func TestHostRules(t *testing.T) {
	paths := []string{
		"", "/", "/a", "a", `\a`, `C:\a`, `c:/a`, `C:`, `C:a`, `\\server\share`,
		`\\server\share\a`, `//server/share/a`, `\\?\C:\a`, `\\.\pipe\x`,
		`\\?\UNC\server\share\a`, `\??\C:\a`, `\\.`, `1:\a`,
	}
	for _, p := range paths {
		if got, want := IsAbs(p), filepath.IsAbs(p); got != want && !(hostRules.windows && strings.HasPrefix(p, "/")) {
			// On Windows, a path of the shell such as /a is absolute
			// (D36), and filepath.IsAbs says no.
			t.Errorf("IsAbs(%q) = %v, want %v as filepath.IsAbs", p, got, want)
		}
		// filepath.VolumeName of Go 1.27 on Windows gives a volume with "\"
		// where the path has "/", as in \\server\share for //server/share.
		got, want := p[:hostRules.volumeLen(p)], filepath.VolumeName(p)
		if strings.ReplaceAll(got, "/", `\`) != strings.ReplaceAll(want, "/", `\`) {
			t.Errorf("volume of %q = %q, want %q as filepath.VolumeName", p, got, want)
		}
	}
}

// TestAbs checks that Abs joins without cleaning.
func TestAbs(t *testing.T) {
	tests := []struct {
		rules   pathRules
		cwd, p  string
		want    string
		comment string
	}{
		{unixRules, "/home/u", "x", "/home/u/x", ""},
		{unixRules, "/home/u", "../x", "/home/u/../x", "no cleaning"},
		{unixRules, "/home/u", "./a//b/..", "/home/u/./a//b/..", "no cleaning"},
		{unixRules, "/", "x", "/x", "no second separator"},
		{unixRules, "/home/u/", "x", "/home/u/x", "no second separator"},
		{unixRules, "/home/u", "/etc", "/etc", "absolute"},
		{unixRules, "/home/u", "", "", "empty"},
		{windowsRules, `C:\u`, `x`, `C:\u\x`, ""},
		{windowsRules, `C:\u`, `..\x`, `C:\u\..\x`, "no cleaning"},
		{windowsRules, `C:\`, `x`, `C:\x`, "no second separator"},
		{windowsRules, `C:\u`, `D:\x`, `D:\x`, "absolute"},
		{windowsRules, `C:\u`, `\x`, `C:\x`, "rooted takes the volume of cwd"},
		{windowsRules, `\\srv\sh\u`, `\x`, `\\srv\sh\x`, "rooted takes a UNC volume"},
		{windowsRules, `C:\u`, `C:x`, `C:\u\x`, "drive of cwd"},
		{windowsRules, `C:\u`, `c:x`, `C:\u\x`, "drive of cwd in lower case"},
		{windowsRules, `C:\u`, `C:`, `C:\u`, "drive of cwd alone"},
		{windowsRules, `C:\u`, `D:x`, `D:\x`, "another drive"},
		{windowsRules, `C:\u`, `D:`, `D:\`, "another drive alone"},
		{windowsRules, `C:\u`, `\\srv\sh\x`, `\\srv\sh\x`, "UNC"},
		{windowsRules, `C:\u`, `a/b`, `C:\u\a/b`, "slashes stay"},
		{windowsRules, `/c/u`, `x`, `/c/u/x`, "a path of the shell joins with /"},
		{windowsRules, `/c/u`, `/tmp`, `/tmp`, "a path of the shell is absolute"},
		{windowsRules, `/c/u`, `\x`, `/c\x`, "rooted takes the drive of the shell"},
		{windowsRules, `/tmp`, `\x`, `/x`, "rooted under the root"},
		{windowsRules, `/c/u`, `C:x`, `/c/u/x`, "drive of a shell cwd"},
		{windowsRules, `/c/u`, `c:`, `/c/u`, "drive of a shell cwd alone"},
		{windowsRules, `/c/u`, `D:x`, `D:\x`, "another drive than the shell cwd"},
		{windowsRules, `/c/u`, `C:\x`, `C:\x`, "a path of Windows is absolute"},
	}
	for _, tt := range tests {
		if got := tt.rules.abs(tt.cwd, tt.p); got != tt.want {
			t.Errorf("abs(%q, %q) = %q, want %q (%s)", tt.cwd, tt.p, got, tt.want, tt.comment)
		}
	}
}

// TestSplitAbs checks the volume and the elements of absolute paths.
func TestSplitAbs(t *testing.T) {
	tests := []struct {
		rules pathRules
		p     string
		vol   string
		elems []string
		err   error
	}{
		{unixRules, "/a//b/../c/", "", []string{"a", "b", "..", "c"}, nil},
		{unixRules, "/", "", nil, nil},
		{unixRules, "a", "", nil, ErrNotAbs},
		{unixRules, "", "", nil, fs.ErrNotExist},
		{windowsRules, `C:\a/b\..`, "C:", []string{"a", "b", ".."}, nil},
		{windowsRules, `\\srv\sh\a`, `\\srv\sh`, []string{"a"}, nil},
		{windowsRules, `\\srv\sh`, `\\srv\sh`, nil, nil},
		{windowsRules, `\\?\UNC\srv\sh\a`, `\\?\UNC\srv\sh`, []string{"a"}, nil},
		{windowsRules, `C:a`, "", nil, ErrNotAbs},
		{windowsRules, `/tmp/x`, "", []string{"tmp", "x"}, nil},
	}
	for _, tt := range tests {
		vol, elems, err := tt.rules.splitAbs(tt.p)
		if !errors.Is(err, tt.err) {
			t.Errorf("splitAbs(%q): error = %v, want %v", tt.p, err, tt.err)
			continue
		}
		if vol != tt.vol || !slices.Equal(elems, tt.elems) {
			t.Errorf("splitAbs(%q) = %q, %q, want %q, %q", tt.p, vol, elems, tt.vol, tt.elems)
		}
	}
}

// TestResolve checks how each backend resolves "..", with symbolic links.
func TestResolve(t *testing.T) {
	forEach(t, func(t *testing.T, e env) {
		needSymlink(t, e)
		for _, d := range [][]string{{"a"}, {"a", "b"}} {
			if err := Mkdir(e.fsys, e.name(d...), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		writeFile(t, e.fsys, e.name("f"), "x", O_CREATE)
		links := []struct{ target, name string }{
			{e.path("a", "b"), "l"}, // an absolute text
			{"l", "l2"},             // a chain
			{"a/b", "l3"},           // a relative text
			{"a/b/..", "l4"},        // a relative text with ".."
			{"loop2", "loop1"},      // a loop
			{"loop1", "loop2"},
		}
		for _, l := range links {
			if err := Symlink(e.fsys, l.target, e.name(l.name)); err != nil {
				t.Fatal(err)
			}
		}
		tests := []struct {
			elems []string
			want  string
			err   error
		}{
			{[]string{"l", "..", "x"}, "a/x", nil},
			{[]string{"l2", "..", "x"}, "a/x", nil},
			{[]string{"l3", "..", "y"}, "a/y", nil},
			{[]string{"l4", "..", "z"}, "z", nil},
			{[]string{"l", "..", "..", "x"}, "x", nil},
			{[]string{"l", "x"}, "l/x", nil},
			{[]string{".", "a", "", ".", "b"}, "a/b", nil},
			{[]string{"a", "b", "..", "..", "w"}, "w", nil},
			{[]string{"loop1", "..", "x"}, "", syscall.ELOOP},
			{[]string{"f", "..", "x"}, "", syscall.ENOTDIR},
			{[]string{"missing", "..", "x"}, "", fs.ErrNotExist},
		}
		for _, tt := range tests {
			p := e.path(tt.elems...)
			fsys, name, err := e.ns.Resolve(p)
			if !errors.Is(err, tt.err) {
				t.Errorf("resolve %s: error = %v, want %v", p, err, tt.err)
				continue
			}
			if tt.err != nil {
				continue
			}
			if want := e.name(tt.want); name != want {
				t.Errorf("resolve %s = %q, want %q", p, name, want)
			}
			if fsys == nil {
				t.Errorf("resolve %s: no file system", p)
			}
		}
		// Without fs.ReadLinkFS, ".." removes the last element as it is.
		_, elems, err := hostRules.splitAbs(e.path("l", "..", "x"))
		if err != nil {
			t.Fatal(err)
		}
		if name, err := Clean(readOnly{e.fsys}, elems); err != nil || name != e.name("x") {
			t.Errorf("lexical clean = %q, %v, want %q", name, err, e.name("x"))
		}
	})
}

// TestResolveRoot checks ".." at the root, and paths that are not absolute.
func TestResolveRoot(t *testing.T) {
	forEach(t, func(t *testing.T, e env) {
		root := e.dir[:hostRules.volumeLen(e.dir)] + hostRules.sep()
		sep := hostRules.sep()
		for p, want := range map[string]string{
			root:                                 ".",
			root + ".." + sep + "..":             ".",
			root + ".." + sep + ".." + sep + "x": "x",
		} {
			if _, name, err := e.ns.Resolve(p); err != nil || name != want {
				t.Errorf("resolve %s = %q, %v, want %q", p, name, err, want)
			}
		}
		if _, _, err := e.ns.Resolve("x"); !errors.Is(err, ErrNotAbs) {
			t.Errorf("resolve x: error = %v, want ErrNotAbs", err)
		}
		if _, _, err := e.ns.Resolve(""); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("resolve the empty path: error = %v", err)
		}
	})
}

// counter counts the calls of Lstat and ReadLink.
type counter struct {
	fs.ReadLinkFS
	calls int
}

// Lstat counts the call and calls Lstat of the file system under c.
func (c *counter) Lstat(name string) (fs.FileInfo, error) {
	c.calls++
	return c.ReadLinkFS.Lstat(name)
}

// ReadLink counts the call and calls ReadLink of the file system under c.
func (c *counter) ReadLink(name string) (string, error) {
	c.calls++
	return c.ReadLinkFS.ReadLink(name)
}

// TestCleanCost checks that Clean makes no call for a path without "..", and
// that it walks each element only once for many "..".
func TestCleanCost(t *testing.T) {
	m := NewMem()
	for _, d := range []string{"a", "a/b", "a/b/c"} {
		if err := m.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	c := &counter{ReadLinkFS: m}
	name, err := Clean(c, []string{"a", "b", "c", "d"})
	if err != nil || name != "a/b/c/d" || c.calls != 0 {
		t.Errorf("clean = %q, %v with %d calls, want a/b/c/d with none", name, err, c.calls)
	}
	name, err = Clean(c, []string{"a", "b", "c", "..", "..", "x"})
	if err != nil || name != "a/x" || c.calls != 3 {
		t.Errorf("clean = %q, %v with %d calls, want a/x with 3", name, err, c.calls)
	}
}

// TestCleanLinkLimit checks that a chain of MaxLinks links resolves, and one
// more fails.
func TestCleanLinkLimit(t *testing.T) {
	m := NewMem()
	if err := m.Mkdir("d", 0o755); err != nil {
		t.Fatal(err)
	}
	prev := "d"
	for i := range MaxLinks + 1 {
		name := path.Join("l", strconv.Itoa(i))
		if i == 0 {
			if err := m.Mkdir("l", 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if err := m.Symlink("/"+prev, name); err != nil {
			t.Fatal(err)
		}
		prev = name
	}
	// prev names the last link. It takes MaxLinks+1 links to reach d.
	if _, err := Clean(m, []string{"l", strconv.Itoa(MaxLinks - 1), "..", "x"}); err != nil {
		t.Errorf("clean through %d links: %v", MaxLinks, err)
	}
	if _, err := Clean(m, []string{"l", strconv.Itoa(MaxLinks), "..", "x"}); !errors.Is(err, syscall.ELOOP) {
		t.Errorf("clean through %d links: error = %v, want ELOOP", MaxLinks+1, err)
	}
}

// TestValidPath checks that ValidPath follows fs.ValidPath, but takes a
// name that is not UTF-8.
func TestValidPath(t *testing.T) {
	for _, name := range []string{".", "a", "a/b", "a/.b", "5\xa7@", "d/\xff"} {
		if !ValidPath(name) {
			t.Errorf("ValidPath(%q) = false, want true", name)
		}
	}
	for _, name := range []string{"", "/", "/a", "a/", "a//b", "..", "a/../b", "./a", "a/."} {
		if ValidPath(name) {
			t.Errorf("ValidPath(%q) = true, want false", name)
		}
		if fs.ValidPath(name) {
			t.Errorf("fs.ValidPath(%q) = true, which the test does not expect", name)
		}
	}
}
