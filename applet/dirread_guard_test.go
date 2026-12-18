//go:build netbsd || windows

package applet

import (
	"errors"
	"io"
	"os"
	"syscall"
	"testing"

	"github.com/xo/hail/vfs"
)

// TestGuardDir checks that a read of a directory fails with EISDIR, as on
// Linux, where NetBSD gives the raw entries and Windows another error.
func TestGuardDir(t *testing.T) {
	f, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	g := guardDir(f, "d", vfs.O_RDONLY)
	if _, err := g.Read(make([]byte, 64)); !errors.Is(err, syscall.EISDIR) {
		t.Errorf("read: error = %v, want EISDIR", err)
	}
	if _, err := io.Copy(io.Discard, g); !errors.Is(err, syscall.EISDIR) {
		t.Errorf("copy: error = %v, want EISDIR", err)
	}
	if _, ok := g.(interface {
		ReadDir(int) ([]os.DirEntry, error)
	}); !ok {
		t.Error("the guarded directory has no ReadDir")
	}
}
