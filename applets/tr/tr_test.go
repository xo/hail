package tr

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of tr and compares the answers with GNU tr.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Tr)
}
