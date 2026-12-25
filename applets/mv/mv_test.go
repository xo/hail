package mv

import (
	"bytes"
	"context"
	"io/fs"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of mv and compares the answers with GNU mv.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Mv)
}

// env is a Mem with a tree in /w, for a test that a golden case cannot
// make.
type env struct {
	mem *vfs.Mem
}

// newEnv makes the tree files in /w of a new Mem.
func newEnv(t *testing.T, files []applettest.File) *env {
	t.Helper()
	mem := vfs.NewMem()
	if err := mem.Mkdir("w", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := applettest.MakeTree(mem, "w", files, 0o022); err != nil {
		t.Fatal(err)
	}
	return &env{mem: mem}
}

// run runs mv with the arguments args, and returns its output and status.
func (e *env) run(t *testing.T, args ...string) (string, string, int) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	inv := &applet.Invocation{
		Args:   append([]string{"mv"}, args...),
		Stdin:  strings.NewReader(""),
		Stdout: &stdout,
		Stderr: &stderr,
		FS:     e.mem,
		Dir:    "/w",
		Env:    applet.Environ(nil),
		Umask:  0o022,
		Host:   applet.SystemHost(),
		Applet: "mv",
	}
	res := Mv.Run(context.Background(), inv)
	return stdout.String(), stderr.String(), res.Status
}

// tree returns the files of /w, sorted, with the data of each regular file.
func (e *env) tree(t *testing.T) string {
	t.Helper()
	var list []string
	err := fs.WalkDir(e.mem, "w", func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == "w" {
			return err
		}
		name := strings.TrimPrefix(p, "w/")
		switch {
		case d.IsDir():
			name += "/"
		case d.Type()&fs.ModeSymlink != 0:
			text, _ := fs.ReadLink(e.mem, p)
			name += "->" + text
		default:
			b, _ := fs.ReadFile(e.mem, p)
			name += "=" + string(b)
		}
		list = append(list, name)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(list, " ")
}

// TestHardLinks moves a file onto a hard link of itself, which the YAML
// cases cannot make.
func TestHardLinks(t *testing.T) {
	e := newEnv(t, []applettest.File{{Path: "a", Data: "a"}})
	if err := e.mem.Link("w/a", "w/h"); err != nil {
		t.Fatal(err)
	}
	_, stderr, status := e.run(t, "a", "h")
	if stderr != "mv: 'a' and 'h' are the same file\n" || status != 1 {
		t.Errorf("without a backup: %q, %d", stderr, status)
	}
	stdout, stderr, status := e.run(t, "-bv", "a", "h")
	if stdout != "renamed 'a' -> 'h' (backup: 'h~')\n" || stderr != "" || status != 0 {
		t.Errorf("with a backup: %q, %q, %d", stdout, stderr, status)
	}
	if got, want := e.tree(t), "h=a h~=a"; got != want {
		t.Errorf("tree = %q, want %q", got, want)
	}
}

// TestUpdateOlder checks -u against the times of the files.
func TestUpdateOlder(t *testing.T) {
	e := newEnv(t, []applettest.File{{Path: "a", Data: "a"}, {Path: "b", Data: "b"}, {Path: "c", Data: "c"}})
	old := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := e.mem.Chtimes("w/a", old, old, true); err != nil {
		t.Fatal(err)
	}
	stdout, _, status := e.run(t, "-uv", "a", "b")
	if stdout != "" || status != 0 {
		t.Errorf("an older file: %q, %d", stdout, status)
	}
	if err := e.mem.Chtimes("w/c", old, old, true); err != nil {
		t.Fatal(err)
	}
	stdout, _, status = e.run(t, "-uv", "b", "c")
	if stdout != "renamed 'b' -> 'c'\n" || status != 0 {
		t.Errorf("a newer file: %q, %d", stdout, status)
	}
	if got, want := e.tree(t), "a=a c=b"; got != want {
		t.Errorf("tree = %q, want %q", got, want)
	}
}

// TestAcross moves a tree to another file system, as a Mem has one file
// system: the test makes rename fail as it fails across file systems. The
// lines are those of GNU mv from /tmp to /dev/shm, both tmpfs, for this
// tree.
func TestAcross(t *testing.T) {
	saved := rename
	rename = func(fs.FS, string, string) error { return syscall.EXDEV }
	defer func() { rename = saved }()
	e := newEnv(t, []applettest.File{
		{Path: "t", Dir: true},
		{Path: "t/b", Data: "b"},
		{Path: "t/a", Data: "a", Mode: "0640"},
		{Path: "t/u", Dir: true},
		{Path: "t/u/f", Data: "f"},
		{Path: "t/l", Link: "a"},
		{Path: "d", Dir: true},
	})
	if err := e.mem.Link("w/t/b", "w/t/c"); err != nil {
		t.Fatal(err)
	}
	old := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := e.mem.Chtimes("w/t/a", old, old, true); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, status := e.run(t, "-v", "t", "d")
	want := `created directory 'd/t'
copied 't/c' -> 'd/t/c'
copied 't/a' -> 'd/t/a'
created directory 'd/t/u'
copied 't/u/f' -> 'd/t/u/f'
copied 't/l' -> 'd/t/l'
removed 't/c'
removed 't/l'
removed 't/u/f'
removed directory 't/u'
removed 't/a'
removed 't/b'
removed directory 't'
`
	if stdout != want || stderr != "" || status != 0 {
		t.Errorf("got %q, %q, %d, want %q", stdout, stderr, status, want)
	}
	if got, want := e.tree(t), "d/ d/t/ d/t/a=a d/t/b=b d/t/c=b d/t/l->a d/t/u/ d/t/u/f=f"; got != want {
		t.Errorf("tree = %q, want %q", got, want)
	}
	info, err := fs.Stat(e.mem, "w/d/t/a")
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o640 || !info.ModTime().Equal(old) {
		t.Errorf("d/t/a: mode %v, time %v", info.Mode(), info.ModTime())
	}
	b, _ := fs.Stat(e.mem, "w/d/t/b")
	c, _ := fs.Stat(e.mem, "w/d/t/c")
	if !sameFile(b, c) {
		t.Error("d/t/b and d/t/c are not one file")
	}
	_, stderr, status = e.run(t, "--no-copy", "d", "e")
	if stderr != "mv: cannot move 'd' to 'e': Invalid cross-device link\n" || status != 1 {
		t.Errorf("--no-copy: %q, %d", stderr, status)
	}
}

// TestAcrossLinkedDir moves a file out of a directory whose name is a link to
// another file system.
func TestAcrossLinkedDir(t *testing.T) {
	saved := rename
	rename = func(fs.FS, string, string) error { return syscall.EXDEV }
	defer func() { rename = saved }()
	e := newEnv(t, []applettest.File{{Path: "d", Dir: true}, {Path: "d/f", Data: "f"}, {Path: "l", Link: "d"}})
	if stdout, stderr, status := e.run(t, "l/f", "g"); stdout != "" || stderr != "" || status != 0 {
		t.Errorf("mv = %q, %q, %d", stdout, stderr, status)
	}
	if got, want := e.tree(t), "d/ g=f l"; !strings.HasPrefix(got, want) {
		t.Errorf("tree = %q, want %q", got, want)
	}
}

// TestAcrossOperands moves two names of one file to another file system. The
// copies stay two names of one file, and a file that goes away has a backup
// with -b.
func TestAcrossOperands(t *testing.T) {
	saved := rename
	rename = func(fs.FS, string, string) error { return syscall.EXDEV }
	defer func() { rename = saved }()
	e := newEnv(t, []applettest.File{{Path: "f", Data: "f"}, {Path: "d", Dir: true}, {Path: "d/f", Data: "old"}})
	if err := e.mem.Link("w/f", "w/g"); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, status := e.run(t, "-bv", "f", "g", "d")
	if want := "copied 'f' -> 'd/f' (backup: 'd/f~')\nremoved 'f'\nremoved 'g'\n"; stdout != want || stderr != "" || status != 0 {
		t.Errorf("mv = %q, %q, %d, want %q", stdout, stderr, status, want)
	}
	if got, want := e.tree(t), "d/ d/f=f d/f~=old d/g=f"; got != want {
		t.Errorf("tree = %q, want %q", got, want)
	}
	f, err := e.mem.Lstat("w/d/f")
	if err != nil {
		t.Fatal(err)
	}
	if g, err := e.mem.Lstat("w/d/g"); err != nil || !vfs.SameFile(f, g) {
		t.Errorf("d/f and d/g are two files, %v", err)
	}
}
