package dircolors

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of dircolors and compares the answers with GNU
// dircolors.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Dircolors)
}
