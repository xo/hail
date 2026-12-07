package strings

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of strings and compares the answers with GNU strings.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Strings)
}
