package vfs

import (
	"io/fs"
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
