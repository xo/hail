package blocks

import (
	"errors"
	"math"
	"testing"
)

func TestParse(t *testing.T) {
	tests := []struct {
		s    string
		want Size
		err  error
	}{
		{"1", Size{Block: 1, Base: 1024}, nil},
		{"3", Size{Block: 3, Base: 1024}, nil},
		{"1K", Size{Block: 1024, Base: 1024}, nil},
		{"1k", Size{Block: 1024, Base: 1024}, nil},
		{"K", Size{Block: 1024, Base: 1024, Suffix: "K"}, nil},
		{"KiB", Size{Block: 1024, Base: 1024, Suffix: "KiB"}, nil},
		{"KB", Size{Block: 1000, Base: 1000, Suffix: "kB"}, nil},
		{"kB", Size{Block: 1000, Base: 1000, Suffix: "kB"}, nil},
		{"MB", Size{Block: 1000000, Base: 1000, Suffix: "MB"}, nil},
		{"1m", Size{Block: 1 << 20, Base: 1024}, nil},
		{"1E", Size{Block: 1 << 60, Base: 1024}, nil},
		{"'1K", Size{Block: 1024, Base: 1024, Group: true}, nil},
		{"human-readable", Size{Block: 1, Human: true, Base: 1024}, nil},
		{"si", Size{Block: 1, Human: true, Base: 1000}, nil},
		{"h", Size{Block: 1, Human: true, Base: 1024}, nil},
		{"human", Size{Block: 1, Human: true, Base: 1024}, nil},
		{"'hu", Size{Block: 1, Human: true, Base: 1024, Group: true}, nil},
		{"s", Size{Block: 1, Human: true, Base: 1000}, nil},
		{"sii", Size{}, ErrInvalid},
		{"humans", Size{}, ErrInvalid},
		{"0", Size{}, ErrInvalid},
		{"x", Size{}, ErrInvalid},
		{"c", Size{}, ErrInvalid},
		{"-1", Size{}, ErrInvalid},
		{"2b", Size{}, ErrSuffix},
		{"1e", Size{}, ErrSuffix},
		{"1Q", Size{}, ErrSuffix},
		{"1Z", Size{}, ErrTooLarge},
		{"99999999999999999999", Size{}, ErrTooLarge},
	}
	for _, test := range tests {
		got, err := Parse(test.s)
		if test.err != nil {
			if !errors.Is(err, test.err) {
				t.Errorf("Parse(%q): error %v, want %v", test.s, err, test.err)
			}
			continue
		}
		if err != nil || got != test.want {
			t.Errorf("Parse(%q) = %+v, %v, want %+v", test.s, got, err, test.want)
		}
	}
}

func TestHuman(t *testing.T) {
	tests := []struct {
		n     uint64
		h, si string
	}{
		{999, "999", "999"},
		{1000, "1000", "1.0k"},
		{1023, "1023", "1.1k"},
		{1024, "1.0K", "1.1k"},
		{1025, "1.1K", "1.1k"},
		{10239, "10K", "11k"},
		{10240, "10K", "11k"},
		{10241, "11K", "11k"},
		{102400, "100K", "103k"},
		{1048063, "1.0M", "1.1M"},
		{1048576, "1.0M", "1.1M"},
		{1048577, "1.1M", "1.1M"},
		{10485760, "10M", "11M"},
		{1073741823, "1.0G", "1.1G"},
	}
	for _, test := range tests {
		if got := Human(test.n, 1024); got != test.h {
			t.Errorf("Human(%d, 1024) = %s, want %s", test.n, got, test.h)
		}
		if got := Human(test.n, 1000); got != test.si {
			t.Errorf("Human(%d, 1000) = %s, want %s", test.n, got, test.si)
		}
	}
}

// TestParseForms tests the numbers that strtoumax reads in base 0, and the
// suffixes that GNU 9.12 refuses, from what du -B and DU_BLOCK_SIZE do.
func TestParseForms(t *testing.T) {
	tests := []struct {
		s    string
		want uint64
		err  error
		env  uint64
	}{
		{"0x10", 16, nil, 16},
		{"010", 8, nil, 8},
		{" 1", 1, nil, 1},
		{"+1", 1, nil, 1},
		{" 2k", 2048, nil, 2048},
		{"1 ", 0, ErrSuffix, 1},
		{"2k ", 0, ErrSuffix, 2048},
		{"1kx", 0, ErrSuffix, 1024},
		{"Kx", 0, ErrSuffix, 1024},
		{"1y", 0, ErrSuffix, 1},
		{"1p", 0, ErrSuffix, 1},
		{"1pB", 0, ErrSuffix, 1},
		{"e", 0, ErrSuffix, 1},
		{"y", 0, ErrSuffix, 1},
		{"2x", 0, ErrSuffix, 2},
		{"1.5", 0, ErrSuffix, 1},
		{"1iB", 0, ErrSuffix, 1},
		{"x", 0, ErrInvalid, 0},
		{"B", 0, ErrInvalid, 0},
		{"", 0, ErrInvalid, 0},
		{"0", 0, ErrInvalid, 0},
		{"0k", 0, ErrInvalid, 0},
		{"0x", 0, ErrInvalid, 0},
		{"-1", 0, ErrInvalid, 0},
		{" -1", 0, ErrInvalid, 0},
		{"Y", 0, ErrTooLarge, math.MaxUint64},
		{"99999999999999999999", 0, ErrTooLarge, math.MaxUint64},
	}
	for _, test := range tests {
		got, err := Parse(test.s)
		switch {
		case test.err != nil && !errors.Is(err, test.err):
			t.Errorf("Parse(%q): error %v, want %v", test.s, err, test.err)
		case test.err == nil && (err != nil || got.Block != test.want):
			t.Errorf("Parse(%q) = %+v, %v, want %d", test.s, got, err, test.want)
		}
		env, ok := ParseEnv(test.s)
		if ok != (test.env != 0) || env.Block != test.env {
			t.Errorf("ParseEnv(%q) = %+v, %v, want %d", test.s, env, ok, test.env)
		}
	}
}
