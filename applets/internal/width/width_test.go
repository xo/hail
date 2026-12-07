package width

import "testing"

// TestRune holds what wc -L of GNU coreutils 9.12 counted in C.UTF-8.
func TestRune(t *testing.T) {
	tests := []struct {
		r    rune
		want int
	}{
		{'a', 1}, {0x7f, -1}, {0x01, -1}, {0x85, -1}, {0xad, 1}, {0x301, 0},
		{0x1160, 0}, {0x200b, 0}, {0x4e2d, 2}, {0x1f600, 2}, {0xfffd, 1},
		{0x378, -1}, {0x3000, 2}, {0x20000, 2}, {0xe000, 1},
	}
	for _, test := range tests {
		if got := Rune(test.r); got != test.want {
			t.Errorf("Rune(%U) = %d, want %d", test.r, got, test.want)
		}
	}
}
