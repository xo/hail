package num

import (
	"math"
	"testing"
)

// TestParse holds what head -c of GNU coreutils 9.12 took and refused.
func TestParse(t *testing.T) {
	tests := []struct {
		s    string
		want uint64
		err  error
	}{
		{"0", 0, nil},
		{"010", 10, nil},
		{" 5", 5, nil},
		{"+5", 5, nil},
		{"1k", 1024, nil},
		{"1K", 1024, nil},
		{"1kB", 1000, nil},
		{"1KD", 1000, nil},
		{"1KiB", 1024, nil},
		{"2b", 1024, nil},
		{"k", 1024, nil},
		{"kB", 1000, nil},
		{"b", 512, nil},
		{"1m", 1 << 20, nil},
		{"1G", 1 << 30, nil},
		{"1E", 1 << 60, nil},
		{"16E", math.MaxUint64, ErrOverflow},
		{"1Z", math.MaxUint64, ErrOverflow},
		{"1Q", math.MaxUint64, ErrOverflow},
		{"18446744073709551615", math.MaxUint64, nil},
		{"18446744073709551616", math.MaxUint64, ErrOverflow},
		{"99999999999999999999", math.MaxUint64, ErrOverflow},
		{"", 0, ErrInvalid},
		{" ", 0, ErrInvalid},
		{"+", 0, ErrInvalid},
		{"++5", 0, ErrInvalid},
		{"-5", 0, ErrInvalid},
		{" -5", 0, ErrInvalid},
		{"5 ", 0, ErrInvalid},
		{"1 k", 0, ErrInvalid},
		{"1.5", 0, ErrInvalid},
		{"0x10", 0, ErrInvalid},
		{"1e3", 0, ErrInvalid},
		{"1g", 0, ErrInvalid},
		{"1B", 0, ErrInvalid},
		{"B", 0, ErrInvalid},
		{"1c", 0, ErrInvalid},
		{"1kk", 0, ErrInvalid},
		{"1Ki", 0, ErrInvalid},
		{"1Kib", 0, ErrInvalid},
		{"1iB", 0, ErrInvalid},
	}
	for _, test := range tests {
		got, err := Parse(test.s, Size)
		if got != test.want || err != test.err {
			t.Errorf("Parse(%q) = %d, %v, want %d, %v", test.s, got, err, test.want, test.err)
		}
	}
	if got, err := Parse("3w", All); got != 6 || err != nil {
		t.Errorf("Parse(3w) = %d, %v", got, err)
	}
	if got, err := Parse("1k", ""); err != ErrInvalid {
		t.Errorf("Parse(1k) with no suffixes = %d, %v", got, err)
	}
}

// TestParseC checks the numbers in base 8 and 16 against what shred -s of GNU
// coreutils 9.13 gave on 2026-12-25.
func TestParseC(t *testing.T) {
	tests := []struct {
		s    string
		want uint64
		err  error
	}{
		{"010", 8, nil},
		{"0x10", 16, nil},
		{"0x1k", 1024, nil},
		{" +5", 5, nil},
		{"0", 0, nil},
		{"5k", 5120, nil},
		{"08", 0, ErrInvalid},
		{"0x", 0, ErrInvalid},
		{"-1", 0, ErrInvalid},
	}
	for _, test := range tests {
		got, err := ParseC(test.s, Size)
		if got != test.want || err != test.err {
			t.Errorf("ParseC(%q) = %d, %v, want %d, %v", test.s, got, err, test.want, test.err)
		}
	}
}

// TestHuman checks the sizes that free and slabtop of procps-ng 4.0.8 gave.
func TestHuman(t *testing.T) {
	for _, test := range []struct {
		kib       uint64
		human, si string
	}{
		{0, "0B", "0B"},
		{4, "4.0Ki", "4.1k"},
		{999, "999Ki", "1.0M"},
		{1000, "1.0Mi", "1.0M"},
		{1023, "1.0Mi", "1.0M"},
		{10236, "9Mi", "10M"},
		{95244, "93Mi", "97M"},
		{1048000, "1.0Gi", "1.1G"},
		{2000000000, "1.9Ti", "2.0T"},
	} {
		if got := Human(test.kib<<10, false); got != test.human {
			t.Errorf("Human(%d KiB) = %s, want %s", test.kib, got, test.human)
		}
		if got := Human(test.kib<<10, true); got != test.si {
			t.Errorf("Human(%d KiB, si) = %s, want %s", test.kib, got, test.si)
		}
	}
	if got := Human(1<<64-1, false); got != "16Ei" {
		t.Errorf("the largest size = %s", got)
	}
}
