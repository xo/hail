package basename

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestBasename runs the cases of basename and compares the answers with
// GNU basename.
func TestBasename(t *testing.T) {
	applettest.Golden(t, Basename)
}

// TestDirname runs the cases of dirname and compares the answers with GNU
// dirname.
func TestDirname(t *testing.T) {
	applettest.Golden(t, Dirname)
}
