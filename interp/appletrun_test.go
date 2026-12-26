package interp

import (
	"slices"
	"testing"
)

// TestCopyArgs checks the arguments of a copy of hail that runs an applet. A
// program of OpenBSD finds its own file by the first one.
func TestCopyArgs(t *testing.T) {
	args := []string{"tmux", "-V"}
	if got := copyArgs("linux", "/bin/hail", "tmux", args); !slices.Equal(got, args) {
		t.Errorf("on Linux: %q", got)
	}
	if got, want := copyArgs("openbsd", "/bin/hail", "tmux", args), []string{"/bin/hail", "--applet=tmux", "-V"}; !slices.Equal(got, want) {
		t.Errorf("on OpenBSD: %q, want %q", got, want)
	}
}
