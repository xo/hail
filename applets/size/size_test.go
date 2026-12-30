package size

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of size and compares the answers with size of GNU
// binutils.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Size)
}
