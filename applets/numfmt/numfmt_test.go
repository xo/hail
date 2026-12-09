package numfmt

import (
	"math/rand/v2"
	"strconv"
	"testing"

	"github.com/xo/hail/applet"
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

// TestFast checks that the fast way, with integers, gives the answer of
// the slow way, in a long double, for many numbers and options.
func TestFast(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	var nums []string
	for range 3000 {
		v := r.Uint64N(1 << uint(r.IntN(62)+1))
		s := strconv.FormatUint(v, 10)
		if r.IntN(4) == 0 {
			s = "-" + s
		}
		nums = append(nums, s)
	}
	for _, p := range []uint64{1000, 1024} {
		for k := uint64(1); k < 1<<53; k *= p {
			for _, d := range []uint64{0, 1, 5, 9, 10, 11, 50, 99, 100, 101, 500, 999, 1000, 1001} {
				for _, v := range []uint64{k*10 - d, k*10 + d, k*p - d, k*p + d, k*95/10 + d, k*95/10 - d, k*15/10 + d, k*999/1000 + d} {
					nums = append(nums, strconv.FormatUint(v, 10), "-"+strconv.FormatUint(v, 10))
				}
			}
		}
	}
	nums = append(nums, "0", "-0", "007", "1K", "1Ki", "2M", "3 K", "999999999999999999", "1.5", "x", "")
	inv := &applet.Invocation{}
	for _, to := range []scale{scaleNone, scaleSI, scaleIEC, scaleIECI} {
		for _, from := range []scale{scaleNone, scaleAuto, scaleSI, scaleIEC} {
			for round := roundUp; round <= roundNearest; round++ {
				for _, f := range []format{{}, {prec: 2, hasPrec: true}, {width: 12, zero: true}} {
					n := &numfmt{inv: inv, f: f, o: options{from: from, to: to, round: round, fromUnit: 1, toUnit: 1}}
					for _, s := range nums {
						got, ok := n.fast(s)
						if !ok {
							continue
						}
						want, msg := n.slow(s)
						if msg != "" || got != want {
							t.Fatalf("to %d from %d round %d format %+v: %q: fast %+v, slow %+v %q", to, from, round, f, s, got, want, msg)
						}
					}
				}
			}
		}
	}
}
