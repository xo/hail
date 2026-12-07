package date

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of date and compares the answers with GNU date.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Date)
}
