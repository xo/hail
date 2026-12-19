package ulopt

import (
	"errors"
	"math"
	"syscall"
	"testing"
)

// TestUint checks the numbers that strtoul of util-linux takes and refuses.
func TestUint(t *testing.T) {
	tests := []struct {
		s    string
		max  uint64
		want uint64
		err  error
	}{
		{"5", math.MaxUint64, 5, nil},
		{" 5", math.MaxUint64, 5, nil},
		{"+5", math.MaxUint64, 5, nil},
		{"0", math.MaxUint64, 0, nil},
		{"-0", math.MaxUint64, 0, nil},
		{"", math.MaxUint64, 0, syscall.EINVAL},
		{"x", math.MaxUint64, 0, syscall.EINVAL},
		{"5x", math.MaxUint64, 0, syscall.EINVAL},
		{"0x3", math.MaxUint64, 0, syscall.EINVAL},
		{"-1", math.MaxUint64, 0, syscall.ERANGE},
		{"18446744073709551615", math.MaxUint64, math.MaxUint64, nil},
		{"18446744073709551616", math.MaxUint64, 0, syscall.ERANGE},
		{"99999999999999999999x", math.MaxUint64, 0, syscall.ERANGE},
		{"4294967296", math.MaxUint32, 0, syscall.ERANGE},
		{"4294967295", math.MaxUint32, math.MaxUint32, nil},
	}
	for _, tt := range tests {
		got, err := Uint(tt.s, tt.max)
		if !errors.Is(err, tt.err) || err == nil && tt.err != nil || err == nil && got != tt.want {
			t.Errorf("Uint(%q, %d) = %d, %v, want %d, %v", tt.s, tt.max, got, err, tt.want, tt.err)
		}
	}
}
