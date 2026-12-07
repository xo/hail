package fmt

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of fmt and compares the answers with GNU fmt.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Fmt)
}
