package numfmt

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of numfmt and compares the answers with GNU
// numfmt.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Numfmt)
}

// TestParseFormat checks the parts that parseFormat reads from a FORMAT.
func TestParseFormat(t *testing.T) {
	quote := func(s string) string { return "'" + s + "'" }
	for _, tt := range []struct {
		in   string
		want format
		msg  string
	}{
		{in: "%f", want: format{}},
		{in: "a%%b%f", want: format{prefix: "a%%"}},
		{in: "%f%%", want: format{suffix: "%%"}},
		{in: "%0'-10.3fx", want: format{suffix: "x", width: -10, group: true, prec: 3, hasPrec: true}},
		{in: "%08f", want: format{width: 8, zero: true}},
		{in: "%99999999999999999999f", want: format{width: 1<<63 - 1}},
		{in: "%.99999999999999999999f", msg: "invalid precision in format '%.99999999999999999999f'"},
		{in: "%", msg: "format '%' ends in %"},
		{in: "x", msg: "format 'x' has no % directive"},
		{in: "%d", msg: "invalid format '%d', directive must be %[0]['][-][N][.][N]f"},
		{in: "%f%d", msg: "format '%f%d' has too many % directives"},
	} {
		got, msg := parseFormat(tt.in, quote)
		if msg != tt.msg {
			t.Errorf("%q: message %q, want %q", tt.in, msg, tt.msg)
			continue
		}
		if msg == "" && got != tt.want {
			t.Errorf("%q: got %+v, want %+v", tt.in, got, tt.want)
		}
	}
}

// TestParseUnitSize checks the sizes of --from-unit and --to-unit.
func TestParseUnitSize(t *testing.T) {
	for _, tt := range []struct {
		in   string
		want uint64
		ok   bool
	}{
		{"1", 1, true},
		{"K", 1000, true},
		{"Ki", 1024, true},
		{"2k", 2000, true},
		{"1E", 1e18, true},
		{"15Ei", 15 << 60, true},
		{"16Ei", 0, false},
		{"18446744073709551615", 1<<64 - 1, true},
		{"18446744073709551616", 0, false},
		{"0", 0, false},
		{"1KB", 0, false},
		{"1m", 0, false},
		{"-1", 0, false},
		{"", 0, false},
	} {
		got, ok := parseUnitSize(tt.in)
		if got != tt.want || ok != tt.ok {
			t.Errorf("%q: got %d, %t, want %d, %t", tt.in, got, ok, tt.want, tt.ok)
		}
	}
}
