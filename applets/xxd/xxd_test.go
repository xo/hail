package xxd

import (
	"strings"
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of xxd and compares the answers with xxd of
// Vim.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Xxd)
}

// TestUsage runs the command lines that xxd answers with its help on the
// standard error and the status 1. The help of hail has other words, so
// the cases of these lines skip the comparison of the standard error.
func TestUsage(t *testing.T) {
	for _, args := range [][]string{
		{"xxd", "-h"},
		{"xxd", "-Z"},
		{"xxd", "-c"},
		{"xxd", "-cols=4"},
		{"xxd", "-R", "bad"},
		{"xxd", "a", "b", "c"},
	} {
		a, err := applettest.Run(Xxd, &applettest.Case{Name: "usage", Args: args})
		if err != nil {
			t.Fatal(err)
		}
		if a.Status != 1 || a.Stdout != "" || !strings.Contains(a.Stderr, "Usage:") {
			t.Errorf("%q: status %d, stdout %q, stderr %q", args, a.Status, a.Stdout, a.Stderr)
		}
	}
}

// TestStrtol reads numbers as strtol of C with the base 0.
func TestStrtol(t *testing.T) {
	for _, tt := range []struct {
		s    string
		want int64
	}{
		{"12", 12},
		{"0x1f", 31},
		{"010", 8},
		{"-3", -3},
		{"+7", 7},
		{" 5x", 5},
		{"x", 0},
		{"0x", 0},
		{"99999999999999999999", 1<<63 - 1},
		{"-99999999999999999999", -1 << 63},
	} {
		if got := strtol(tt.s); got != tt.want {
			t.Errorf("strtol(%q) = %d, want %d", tt.s, got, tt.want)
		}
	}
}
