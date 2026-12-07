package pathchk

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of pathchk and compares the answers with GNU
// pathchk.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Pathchk)
}
