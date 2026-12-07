package hexdump

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of hexdump and hd and compares the answers
// with hexdump of util-linux.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Hexdump)
	applettest.Golden(t, Hd)
}
