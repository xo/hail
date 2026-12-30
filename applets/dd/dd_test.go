package dd

import (
	"testing"
	"time"

	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/internal/numeric"
)

// TestGolden runs the cases of dd and compares the answers with GNU dd.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Dd)
}

// TestTransfer checks the line of the bytes copied against lines of GNU
// dd.
func TestTransfer(t *testing.T) {
	for _, tt := range []struct {
		n    int64
		secs float64
		want string
	}{
		{292, 2.306e-05, "292 bytes copied, 2.306e-05 s, 12.7 MB/s\n"},
		{20, 1.052e-05, "20 bytes copied, 1.052e-05 s, 1.9 MB/s\n"},
		{0, 3.22e-06, "0 bytes copied, 3.22e-06 s, 0.0 kB/s\n"},
		{1048576, 0.5, "1048576 bytes (1.0 MB, 1.0 MiB) copied, 0.5 s, 2.1 MB/s\n"},
		{1048576, 0.000390752, "1048576 bytes (1.0 MB, 1.0 MiB) copied, 0.000390752 s, 2.7 GB/s\n"},
	} {
		if got := transfer(tt.n, time.Duration(tt.secs*float64(time.Second)), numeric.Locale{}); got != tt.want {
			t.Errorf("transfer(%d, %g) = %q, want %q", tt.n, tt.secs, got, tt.want)
		}
	}
}
