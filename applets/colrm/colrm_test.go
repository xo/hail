package colrm

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of colrm and compares the answers with colrm
// of util-linux.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Colrm)
}
