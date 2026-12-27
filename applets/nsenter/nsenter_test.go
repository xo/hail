package nsenter

import (
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/wrap/wraptest"
	"github.com/xo/hail/applets/truefalse"
)

// TestGolden runs the cases of nsenter and compares the answers with nsenter of
// util-linux.
func TestGolden(t *testing.T) {
	applettest.GoldenRunner(t, Nsenter, "nsenter", wraptest.User{Programs: applettest.Programs{"true": truefalse.True}})
}

// TestReleaseFrom tests how the applet compares the release of Linux.
func TestReleaseFrom(t *testing.T) {
	for release, want := range map[string]bool{
		"5.8": true, "5.8.0-1-generic": true, "5.7.19": false, "5.10-rc1": true, "6.0": true, "4.19": false, "10.1": true,
		"": false, "x": false, "6": false,
	} {
		if got := releaseFrom(release, 5, 8); got != want {
			t.Errorf("releaseFrom(%q, 5, 8) = %v, want %v", release, got, want)
		}
	}
}

// TestParse tests the numbers that the kernel takes modulo 2^32, and the values of
// a flag that the cases of util-linux cannot show without a namespace.
func TestParse(t *testing.T) {
	for s, want := range map[string]id{
		"5": {given: true, n: 5}, " +5": {given: true, n: 5}, "05": {given: true, n: 5}, "4294967296": {given: true},
		"4294967295": {given: true, n: -1}, "follow": {given: true, follow: true},
	} {
		var i id
		if err := i.parse("uid", s); err != nil || uint32(i.n) != uint32(want.n) || i.follow != want.follow || !i.given {
			t.Errorf("parse(%q) = %+v, %v, want %+v", s, i, err, want)
		}
	}
	for s, want := range map[string]int{"5": 5, "-1": -1, " -7": -7, "2147483647": 1<<31 - 1} {
		if n, err := parseInt(s); err != nil || n != want {
			t.Errorf("parseInt(%q) = %d, %v, want %d", s, n, err, want)
		}
	}
	for _, s := range []string{"", "-", "-+5", "5x", "2147483648"} {
		if n, err := parseInt(s); err == nil {
			t.Errorf("parseInt(%q) = %d, want an error", s, n)
		}
	}
	o := &options{inv: &applet.Invocation{}}
	if err := o.setTarget(" +07"); err != nil || o.target != 7 {
		t.Errorf("setTarget: %d, %v", o.target, err)
	}
}
