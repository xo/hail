package paste

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of paste and compares the answers with GNU paste.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Paste)
}
