package printf

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of printf and compares the answers with GNU
// printf.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Printf)
}
