package uniq

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of uniq and compares the answers with GNU uniq.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Uniq)
}
