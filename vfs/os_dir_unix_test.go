//go:build unix && !wasip2

package vfs

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
)

// TestOSReadDirNotSearchable reads a directory that can be read but not
// searched. lstat fails on each entry, and ReadDir still gives each name,
// with the kind that readdir gives, as ls needs to list it.
func TestOSReadDirNotSearchable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can search every directory")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	d := filepath.Join(dir, "d")
	if err := os.Mkdir(d, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, "f"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(d, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("f", filepath.Join(d, "l")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(d, 0o644); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(d, 0o755)
	fsys, name, err := OS().Resolve(d)
	if err != nil {
		t.Fatal(err)
	}
	dd, err := OpenDir(fsys, name)
	if err != nil {
		t.Fatal(err)
	}
	defer dd.Close()
	entries, err := dd.ReadDir()
	if err != nil {
		t.Fatal(err)
	}
	slices.SortFunc(entries, func(a, b fs.DirEntry) int {
		switch {
		case a.Name() < b.Name():
			return -1
		case a.Name() > b.Name():
			return 1
		}
		return 0
	})
	want := []struct {
		name string
		typ  fs.FileMode
	}{{"f", 0}, {"l", fs.ModeSymlink}, {"sub", fs.ModeDir}}
	if len(entries) != len(want) {
		t.Fatalf("ReadDir gives %d entries, want %d", len(entries), len(want))
	}
	for i, e := range entries {
		if e.Name() != want[i].name || e.Type() != want[i].typ || e.IsDir() != want[i].typ.IsDir() {
			t.Errorf("entry %d: %s %v, want %s %v", i, e.Name(), e.Type(), want[i].name, want[i].typ)
		}
		if _, err := e.Info(); !errors.Is(err, syscall.EACCES) {
			t.Errorf("entry %s: Info error = %v, want EACCES", e.Name(), err)
		}
	}
}

// TestOSReadDirTypes reads a directory of each kind of file. Each entry
// has the kind that readdir gives, Info gives the information of lstat
// while the directory is open, and Info fails after Close.
func TestOSReadDirTypes(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "f"), []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("f", filepath.Join(dir, "l")); err != nil {
		t.Fatal(err)
	}
	fsys, name, err := OS().Resolve(dir)
	if err != nil {
		t.Fatal(err)
	}
	d, err := OpenDir(fsys, name)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := d.ReadDir()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]fs.FileMode{"f": 0, "l": fs.ModeSymlink, "sub": fs.ModeDir}
	if len(entries) != len(want) {
		t.Fatalf("ReadDir gives %d entries, want %d", len(entries), len(want))
	}
	for _, e := range entries {
		typ, ok := want[e.Name()]
		if !ok || e.Type() != typ || e.IsDir() != typ.IsDir() {
			t.Errorf("entry %s: kind %v, want %v", e.Name(), e.Type(), typ)
		}
		info, err := e.Info()
		if err != nil {
			t.Fatalf("entry %s: Info: %v", e.Name(), err)
		}
		if info.Mode().Type() != typ {
			t.Errorf("entry %s: Info gives the kind %v, want %v", e.Name(), info.Mode().Type(), typ)
		}
		if e.Name() == "f" && info.Size() != 3 {
			t.Errorf("entry f: Info gives the size %d, want 3", info.Size())
		}
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if _, err := e.Info(); !errors.Is(err, fs.ErrClosed) {
			t.Errorf("entry %s: Info after Close gives %v, want fs.ErrClosed", e.Name(), err)
		}
	}
}
