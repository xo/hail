package cut

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of cut and compares the answers with GNU cut.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Cut)
}
