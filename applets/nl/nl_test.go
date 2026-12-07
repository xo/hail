package nl

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of nl and compares the answers with GNU nl.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Nl)
}
