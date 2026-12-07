package nologin

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of nologin and compares the answers with
// nologin of util-linux, on a host without /etc/nologin.txt.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Nologin)
}
