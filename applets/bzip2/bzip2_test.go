package bzip2

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of bunzip2 and bzcat and compares the answers
// with bzip2 1.0.8.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Bunzip2)
	applettest.Golden(t, Bzcat)
}
