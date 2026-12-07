package comm

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of comm and compares the answers with GNU comm.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Comm)
}
