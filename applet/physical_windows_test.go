package applet_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// TestPhysicalPathDrive resolves the forms that a path has on Windows. Each
// one names the same folder, and gives the same path of the shell.
func TestPhysicalPathDrive(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "a", "b"), 0o755); err != nil {
		t.Fatal(err)
	}
	want := vfs.HostMSYS().Shell(dir) + "/a"
	inv := &applet.Invocation{FS: vfs.OS(), Dir: dir}
	for _, p := range []string{
		dir + `\a`, filepath.ToSlash(dir) + "/a", filepath.ToSlash(dir) + "/a/b/../../a", vfs.HostMSYS().Shell(dir) + "/a/b/..", "a", `a\b\..`,
	} {
		if got, err := inv.PhysicalPath(p, true); err != nil || got != want {
			t.Errorf("%q: got %q, %v, want %q", p, got, err, want)
		}
	}
}
