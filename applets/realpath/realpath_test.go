package realpath

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestRealpath runs the cases of realpath and compares the answers with GNU
// realpath.
func TestRealpath(t *testing.T) {
	applettest.Golden(t, Realpath)
}

// TestReadlink runs the cases of readlink and compares the answers with GNU
// readlink.
func TestReadlink(t *testing.T) {
	applettest.Golden(t, Readlink)
}

// TestRelative checks the relative names that realpath --relative-to
// prints.
func TestRelative(t *testing.T) {
	for _, tt := range []struct{ p, dir, want string }{
		{"/w/f", "/w/d", "../f"},
		{"/w/d/g", "/w/d", "g"},
		{"/w/d", "/w/d", "."},
		{"/a/b", "/", "a/b"},
		{"/", "/a/b", "../.."},
		{"/ab", "/a", "../ab"},
	} {
		if got := Relative(tt.p, tt.dir); got != tt.want {
			t.Errorf("Relative(%q, %q) = %q, want %q", tt.p, tt.dir, got, tt.want)
		}
	}
}
