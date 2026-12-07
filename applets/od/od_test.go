package od

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of od and compares the answers with GNU od.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Od)
}
