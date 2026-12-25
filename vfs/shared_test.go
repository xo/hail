package vfs

import (
	"io"
	"os"
	"path/filepath"
	"testing"
)

// TestShareDelete checks that a file opened with O_SHARE_DELETE can be
// replaced and removed while it is open, and that the open file keeps its
// data. perl -i does this.
func TestShareDelete(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{"old": "old", "new": "new"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	fsys, n, err := OS().Resolve(filepath.ToSlash(filepath.Join(dir, "old")))
	if err != nil {
		t.Fatal(err)
	}
	_, from, err := OS().Resolve(filepath.ToSlash(filepath.Join(dir, "new")))
	if err != nil {
		t.Fatal(err)
	}
	file, err := OpenFile(fsys, n, os.O_RDONLY|O_SHARE_DELETE, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := Rename(fsys, from, n); err != nil {
		t.Fatalf("replace an open file: %v", err)
	}
	if b, err := io.ReadAll(file); string(b) != "old" {
		t.Errorf("the open file holds %q (%v), want %q", b, err, "old")
	}
	if b, err := os.ReadFile(filepath.Join(dir, "old")); string(b) != "new" {
		t.Errorf("the replaced file holds %q (%v), want %q", b, err, "new")
	}
	again, err := OpenFile(fsys, n, os.O_RDONLY|O_SHARE_DELETE, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if err := Remove(fsys, n); err != nil {
		t.Errorf("remove an open file: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "old")); !os.IsNotExist(err) {
		t.Errorf("the removed file is still there: %v", err)
	}
}
