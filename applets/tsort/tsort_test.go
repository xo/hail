package tsort

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of tsort and compares the answers with GNU tsort.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Tsort)
}
