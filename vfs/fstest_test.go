package vfs

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"testing/fstest"
)

// TestFSTest runs testing/fstest against each backend, so that each stays an
// fs.FS that any reader of io/fs can use.
//
// The os backend runs through fs.Sub of the file system of the whole system,
// at a temporary directory. That checks the backend as hail uses it, and
// fs.Sub as a reader of io/fs uses it. The memory backend runs as it is, and
// through fs.Sub.
func TestFSTest(t *testing.T) {
	forEach(t, func(t *testing.T, e env) {
		for _, d := range []string{"a", "a/b", "e"} {
			if err := Mkdir(e.fsys, e.name(d), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		writeFile(t, e.fsys, e.name("a/b/c.txt"), "c", O_CREATE)
		writeFile(t, e.fsys, e.name("d.txt"), "d", O_CREATE)
		want := []string{"a", "a/b", "a/b/c.txt", "d.txt", "e"}
		if err := Symlink(e.fsys, "d.txt", e.name("lnk")); err == nil {
			want = append(want, "lnk")
		}
		if _, onOS := e.ns.(*OSNamespace); onOS && runtime.GOOS == "windows" {
			syncTimes(t, e.dir, want)
		}
		sub, err := fs.Sub(e.fsys, e.base)
		if err != nil {
			t.Fatal(err)
		}
		if err := fstest.TestFS(sub, want...); err != nil {
			t.Error(err)
		}
	})
	m := NewMem()
	writeFile(t, m, "x", "x", O_CREATE)
	if err := fstest.TestFS(m, "x"); err != nil {
		t.Error(err)
	}
}

// syncTimes sets the time of each file of names under dir to the time that
// it has. Windows keeps a copy of the times of a file in the entry of its
// directory, and does not always update the copy when a file is made in a
// directory, so a listing and a stat can give two times. Setting the times
// updates both, as TestDirFS of the os package does (golang.org/issue/42637).
func syncTimes(t *testing.T, dir string, names []string) {
	t.Helper()
	for _, name := range names {
		p := filepath.Join(dir, filepath.FromSlash(name))
		info, err := os.Lstat(p)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			continue
		}
		if err := os.Chtimes(p, info.ModTime(), info.ModTime()); err != nil {
			t.Fatal(err)
		}
	}
}
