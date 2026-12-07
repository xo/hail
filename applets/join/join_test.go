package join

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of join and compares the answers with GNU join.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Join)
}
