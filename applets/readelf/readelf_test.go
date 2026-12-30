package readelf

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of readelf and compares the answers with readelf of GNU
// binutils.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Readelf)
}
