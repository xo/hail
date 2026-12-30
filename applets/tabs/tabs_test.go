package tabs

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of tabs and compares the answers with tabs of
// ncurses.
func TestGolden(t *testing.T) { applettest.Golden(t, Tabs) }
