package rsync

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of rsync and compares the answers with the
// reference.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Rsync)
}

func TestNoControls(t *testing.T) {
	for in, want := range map[string]string{
		"plain\nté\\#033":    "plain\nté\\#033",
		"a\x1b[31mb\x7f\t":   `a\#033[31mb\#177\#011`,
		"\u009b2J\x9b2J\xe9": `\#302\#2332J\#2332J` + "\xe9",
	} {
		if got := noControls(in); got != want {
			t.Errorf("noControls(%q) is %q, and must be %q", in, got, want)
		}
		if got := noControls(want); got != want {
			t.Errorf("the second time, noControls(%q) is %q", want, got)
		}
	}
}
