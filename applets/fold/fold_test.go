package fold

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of fold and compares the answers with GNU fold.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Fold)
}
