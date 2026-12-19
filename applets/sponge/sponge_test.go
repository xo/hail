package sponge

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of sponge and compares the answers with sponge
// of moreutils.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Sponge)
}
