package fallocate

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of fallocate and compares the answers with
// fallocate of util-linux.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Fallocate)
}

func TestHuman(t *testing.T) {
	tests := []struct {
		n    uint64
		want string
	}{
		{0, "0 B"},
		{15, "15 B"},
		{1023, "1023 B"},
		{1024, "1 KiB"},
		{1536, "1.5 KiB"},
		{1100, "1.1 KiB"},
		{1048575, "1024 KiB"},
		{3 << 30, "3 GiB"},
	}
	for _, test := range tests {
		if got := Human(test.n); got != test.want {
			t.Errorf("Human(%d) = %q, want %q", test.n, got, test.want)
		}
	}
}
