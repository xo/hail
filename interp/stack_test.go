package interp

import "testing"

// TestMachType checks $MACHTYPE for some systems, as bash built there
// gives it.
func TestMachType(t *testing.T) {
	for _, tt := range []struct{ goos, goarch, want string }{
		{"linux", "amd64", "x86_64-pc-linux-gnu"},
		{"linux", "386", "i686-pc-linux-gnu"},
		{"linux", "arm64", "aarch64-unknown-linux-gnu"},
		{"linux", "riscv64", "riscv64-unknown-linux-gnu"},
		{"darwin", "arm64", "aarch64-apple-darwin"},
		{"windows", "amd64", "x86_64-pc-msys"},
	} {
		if got := machTypeOf(tt.goos, tt.goarch); got != tt.want {
			t.Errorf("machTypeOf(%s, %s) = %q, want %q", tt.goos, tt.goarch, got, tt.want)
		}
	}
}
