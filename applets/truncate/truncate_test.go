package truncate

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of truncate and compares the answers with GNU
// truncate.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Truncate)
}
