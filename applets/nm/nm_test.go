package nm

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of nm and compares the answers with nm of GNU
// binutils.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Nm)
}
