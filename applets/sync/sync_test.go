package sync

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of sync and compares the answers with GNU sync.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Sync)
}
