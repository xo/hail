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

func TestSize(t *testing.T) {
	for _, tt := range []struct {
		in   string
		want uint64
		err  error
	}{
		{"0", 0, nil},
		{"512", 512, nil},
		{" +1K", 1024, nil},
		{"1k", 1024, nil},
		{"1kb", 1000, nil},
		{"1KiB", 1024, nil},
		{"2MB", 2000000, nil},
		{"1.5K", 1536, nil},
		{"1.K", 1024, nil},
		{"1.5KB", 1500, nil},
		{"0x10", 16, nil},
		{"0x10K", 16384, nil},
		{"0x1b", 27, nil},
		{"010K", 8192, nil},
		{"8E", 8 << 60, nil},
		{"0Z", 0, syscall.ERANGE},
		{"16E", 0, syscall.ERANGE},
		{"99999999999999999999", 0, syscall.ERANGE},
		{"", 0, syscall.EINVAL},
		{"-1", 0, syscall.EINVAL},
		{"x", 0, syscall.EINVAL},
		{"0x", 0, syscall.EINVAL},
		{"08", 0, syscall.EINVAL},
		{"1.5", 0, syscall.EINVAL},
		{".5K", 0, syscall.EINVAL},
		{"1b", 0, syscall.EINVAL},
		{"1 K", 0, syscall.EINVAL},
		{"1K0", 0, syscall.EINVAL},
		{"1kIB", 0, syscall.EINVAL},
	} {
		if got, err := Size(tt.in); got != tt.want || err != tt.err {
			t.Errorf("Size(%q) = %d, %v, want %d, %v", tt.in, got, err, tt.want, tt.err)
		}
	}
}
