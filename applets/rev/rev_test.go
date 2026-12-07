package rev

import (
	"slices"
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of rev and compares the answers with rev of util-linux.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Rev)
}

// TestShorts checks that -h and -V become --help and --version.
func TestShorts(t *testing.T) {
	got := shorts([]string{"-0V", "-h", "f", "--", "-V"})
	want := []string{"-0", "--version", "--help", "f", "--", "-V"}
	if !slices.Equal(got, want) {
		t.Errorf("shorts = %q, want %q", got, want)
	}
}
