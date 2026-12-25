package realpath

import (
	"errors"
	"syscall"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// TestGoneDir checks that a relative name has no canonical form when the
// working directory is gone.
func TestGoneDir(t *testing.T) {
	inv := &applet.Invocation{FS: vfs.NewMem()}
	for _, m := range []Missing{AllButLast, Existing, Any} {
		if p, err := Canonicalize(inv, "x", Options{Missing: m}); !errors.Is(err, syscall.ENOENT) {
			t.Errorf("Canonicalize = %q, %v, want ENOENT", p, err)
		}
	}
}
