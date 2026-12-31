package applet_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// TestSocketPath checks that a socket of Unix takes each form of a path.
func TestSocketPath(t *testing.T) {
	dir, err := os.MkdirTemp("", "s")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	native := filepath.Join(dir, "s")
	forms := []string{native, filepath.ToSlash(native), vfs.HostMSYS().Shell(native)}
	if temp := filepath.Clean(os.TempDir()); filepath.Dir(dir) == temp {
		forms = append(forms, "/tmp/"+filepath.Base(dir)+"/s")
	}
	sock := applet.SystemHost().Sockets
	for _, listen := range forms {
		l, err := sock.Listen(t.Context(), "unix", listen)
		if err != nil {
			t.Fatalf("listen on %s: %v", listen, err)
		}
		for _, dial := range forms {
			c, err := sock.Dial(t.Context(), "unix", "", dial, 5*time.Second)
			if err != nil {
				t.Errorf("dial %s for %s: %v", dial, listen, err)
				continue
			}
			_ = c.Close()
		}
		_ = l.Close()
		if err := os.Remove(native); err != nil {
			t.Fatal(err)
		}
	}
}
