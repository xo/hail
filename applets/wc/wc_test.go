package wc

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of wc and compares the answers with GNU wc.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Wc)
}
