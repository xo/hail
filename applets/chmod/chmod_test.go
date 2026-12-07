package chmod

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of chmod and compares the answers with GNU
// chmod.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Chmod)
}
