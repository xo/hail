package expand

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of expand and unexpand and compares the
// answers with GNU.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Expand)
	applettest.Golden(t, Unexpand)
}
