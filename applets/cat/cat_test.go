package cat

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of cat and compares the answers with GNU cat.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Cat)
}
