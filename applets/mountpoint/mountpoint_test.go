package mountpoint

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of mountpoint and compares the answers with
// mountpoint of util-linux.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Mountpoint)
}
