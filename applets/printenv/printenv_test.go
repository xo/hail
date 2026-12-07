package printenv

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of printenv and compares the answers with GNU
// printenv.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Printenv)
}
