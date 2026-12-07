package getopt

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of getopt and compares the answers with getopt
// of util-linux.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Getopt)
}
