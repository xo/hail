package tty

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of tty and compares the answers with GNU tty.
// The standard input of a case is never a terminal.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Tty)
}
