//go:build unix

package vfs

import (
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// TestOSFilesAreCloseOnExec opens a file through the os backend, to read and
// to write, and checks that each descriptor has close-on-exec. Under TinyGo
// the os package does not set it, and a file without it reaches every child.
func TestOSFilesAreCloseOnExec(t *testing.T) {
	t.Parallel()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	fsys, name, err := OS().Resolve(filepath.Join(dir, "f"))
	if err != nil {
		t.Fatal(err)
	}
	w, err := OpenFile(fsys, name, O_WRONLY|O_CREATE, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	r, err := fsys.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	for which, f := range map[string]any{"OpenFile": w, "Open": r} {
		fd, ok := f.(interface{ Fd() uintptr })
		if !ok {
			t.Fatalf("%s gives a file with no descriptor", which)
		}
		flags, err := unix.FcntlInt(fd.Fd(), unix.F_GETFD, 0)
		if err != nil {
			t.Fatal(err)
		}
		if flags&unix.FD_CLOEXEC == 0 {
			t.Errorf("%s gives a descriptor without close-on-exec", which)
		}
	}
}
