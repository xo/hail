package isutf8

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of isutf8 and compares the answers with isutf8 of
// moreutils.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Isutf8)
}
