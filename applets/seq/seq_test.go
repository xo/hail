package seq

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of seq and compares the answers with GNU seq.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Seq)
}
