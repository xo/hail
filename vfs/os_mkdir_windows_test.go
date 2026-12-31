package vfs

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// TestMkdirDrive checks that the root of a drive exists for Mkdir, so that
// mkdir -p /c/x goes on after it.
func TestMkdirDrive(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	vol := filepath.VolumeName(dir)
	for _, p := range []string{vol + `\`, HostMSYS().Shell(vol + `\`), filepath.Join(dir, "sub")} {
		fsys, name, err := OS().Resolve(p)
		if err != nil {
			t.Fatal(err)
		}
		if err := Mkdir(fsys, name, 0o755); !errors.Is(err, fs.ErrExist) {
			t.Errorf("%s: got %v, want an error that says that it exists", p, err)
		}
	}
}
