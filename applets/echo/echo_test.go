package echo

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of echo and compares the answers with GNU echo.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Echo)
}
