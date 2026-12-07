package link

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of link and compares the answers with GNU link.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Link)
}
