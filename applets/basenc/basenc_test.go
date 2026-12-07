package basenc

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of base64, base32 and basenc and compares the
// answers with GNU coreutils.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Base64)
	applettest.Golden(t, Base32)
	applettest.Golden(t, Basenc)
}
