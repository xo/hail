package cmp

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of cmp and compares the answers with GNU cmp.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Cmp)
}
