package csplit

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of csplit and compares the answers with GNU
// csplit.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Csplit)
}

// TestFormat compares the suffixes of -b with what printf of C gives.
func TestFormat(t *testing.T) {
	tests := []struct {
		format string
		n      int
		want   string
	}{
		{"%#x", 0, "0"}, {"%#x", 1, "0x1"}, {"%#x", 26, "0x1a"},
		{"%05.2d", 0, "   00"}, {"%05.2d", 26, "   26"},
		{"%-04d", 1, "1   "}, {"%-04d", 26, "26  "},
		{"%.0d", 0, ""}, {"%.0d", 1, "1"},
		{"%#5o", 0, "    0"}, {"%#5o", 26, "  032"},
		{"%08.3X", 0, "     000"}, {"%08.3X", 26, "     01A"},
	}
	for _, tt := range tests {
		f, err := parseFormat(tt.format)
		if err != nil {
			t.Fatalf("%s: %v", tt.format, err)
		}
		if got, err := f.name("", tt.n); err != nil || got != tt.want {
			t.Errorf("%s of %d = %q, %v, want %q", tt.format, tt.n, got, err, tt.want)
		}
	}
	f, err := parseFormat("%9999d")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.name("xx", 0); err == nil {
		t.Errorf("a width of 9999 made a name")
	}
}
