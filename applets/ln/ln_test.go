package ln

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of ln and compares the answers with GNU ln.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Ln)
}
