package unlink

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of unlink and compares the answers with GNU unlink.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Unlink)
}
