package cfloat

import (
	"math"
	"testing"
)

// TestParse reads numbers as strtod of glibc reads them in the C locale.
func TestParse(t *testing.T) {
	for s, want := range map[string]float64{
		"1": 1, " 1.5": 1.5, "+2": 2, "-3": -3, "1e3": 1000, "1e+1": 10, ".5": 0.5, "5.": 5,
		"0x10": 16, "0x1p4": 16, "0x.8": 0.5, "inf": math.Inf(1), "-Infinity": math.Inf(-1), "1e999": math.Inf(1),
	} {
		if got, ok := Parse(s); !ok || got != want {
			t.Errorf("%q: %v %v, want %v", s, got, ok, want)
		}
	}
	if got, ok := Parse("nan"); !ok || !math.IsNaN(got) {
		t.Errorf("nan: %v %v", got, ok)
	}
	for _, s := range []string{"", " ", "x", "1x", "1.5.3", "1_0", "+-1", "1 ", "0x", "1e", "1,5", "e3", "0b1", "1d"} {
		if got, ok := Parse(s); ok {
			t.Errorf("%q: %v, want an error", s, got)
		}
	}
}
