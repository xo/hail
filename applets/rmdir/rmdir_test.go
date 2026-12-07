package rmdir

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of rmdir and compares the answers with GNU
// rmdir.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Rmdir)
}
