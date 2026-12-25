package applet_test

import (
	"errors"
	"syscall"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// TestGoneDir checks that a relative path has no file when the working
// directory is gone, and does not name a file of the root.
func TestGoneDir(t *testing.T) {
	mem := vfs.NewMem()
	if err := mem.Mkdir("x", 0o755); err != nil {
		t.Fatal(err)
	}
	inv := &applet.Invocation{FS: mem}
	if _, err := inv.Lstat("x"); !errors.Is(err, syscall.ENOENT) {
		t.Errorf("Lstat: error = %v, want ENOENT", err)
	}
	if p, err := inv.PhysicalPath("x", false); !errors.Is(err, syscall.ENOENT) {
		t.Errorf("PhysicalPath = %q, %v, want ENOENT", p, err)
	}
	if _, err := inv.Lstat("/x"); err != nil {
		t.Errorf("Lstat of an absolute path: %v", err)
	}
}

// TestDotAfterLink checks that "/." after a link names the directory that
// the link names, and that it does not name a file.
func TestDotAfterLink(t *testing.T) {
	mem := vfs.NewMem()
	if err := mem.Mkdir("d", 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := vfs.OpenFile(mem, "f", vfs.O_WRONLY|vfs.O_CREATE, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := mem.Symlink("d", "l"); err != nil {
		t.Fatal(err)
	}
	inv := &applet.Invocation{FS: mem, Dir: "/"}
	if info, err := inv.Lstat("l/."); err != nil || !info.IsDir() {
		t.Errorf("Lstat of l/. = %v, %v, want a directory", info, err)
	}
	if _, err := inv.Lstat("f/."); !errors.Is(err, syscall.ENOTDIR) {
		t.Errorf("Lstat of f/.: error = %v, want ENOTDIR", err)
	}
}
