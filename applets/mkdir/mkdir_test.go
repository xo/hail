package mkdir

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of mkdir and compares the answers with GNU
// mkdir.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Mkdir)
}
