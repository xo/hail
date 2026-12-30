package tabs

import (
	"strings"
	"testing"

	"github.com/xo/hail/applets/internal/tinfo/tinfotest"
)

// TestReference compares tabs with its reference on the database of this host. No
// run has an argument after -TNAME, because tabs of ncurses 6.6 skips it.
func TestReference(t *testing.T) {
	tinfotest.Need(t, "xterm", "vt100", "dumb", "linux", "ansi", "lpr", "wy60")
	xterm := []string{"TERM=xterm"}
	for _, test := range []struct {
		env  []string
		args string
	}{
		{nil, ""}, {[]string{"TERM=bogus"}, ""}, {[]string{"TERM=dumb"}, ""}, {[]string{"TERM=lpr"}, ""}, {[]string{"TERM=wy60"}, "-4"},
		{xterm, ""}, {xterm, "-8"}, {xterm, "-1"}, {xterm, "-0"}, {xterm, "-200"}, {xterm, "-a"}, {xterm, "-a2"}, {xterm, "-c"}, {xterm, "-c2"},
		{xterm, "-c3"}, {xterm, "-f"}, {xterm, "-p"}, {xterm, "-s"}, {xterm, "-u"}, {xterm, "-d"}, {xterm, "-dn"}, {xterm, "-n -4"},
		{xterm, "-d -4"}, {xterm, "1,5,9"}, {xterm, "1 5 9"}, {xterm, "1,+5,+5"}, {xterm, "+5"}, {xterm, "1,5,5"}, {xterm, "5,1"},
		{xterm, "1,x"}, {xterm, "-d 1,300"}, {xterm, "+m"}, {xterm, "+m5"}, {xterm, "+m5 -4"}, {xterm, "+m1000"}, {xterm, "+mx"}, {xterm, "-z"},
		{xterm, "-T vt100"}, {xterm, "-Tvt100"}, {xterm, "-T linux 1,9"}, {xterm, "-T"}, {xterm, "-d +m3 1,+4,+4"}, {xterm, "-1,5"}, {xterm, "-- 1"},
		{append(xterm, "COLUMNS=20"), "-d"}, {append(xterm, "COLUMNS=133"), "-d -7"},
	} {
		tinfotest.Compare(t, Tabs, test.env, "", strings.Fields(test.args)...)
	}
}

// TestNoDatabase sets the tab stops of terminals that the system does not know.
func TestNoDatabase(t *testing.T) {
	for _, term := range []string{"xterm", "vt100", "linux", "screen"} {
		got := tinfotest.RunBare(Tabs, []string{"TERM=" + term, "COLUMNS=20"}, "", "-8")
		if got.Status != 0 || strings.Count(got.Stdout, "\x1bH") != 3 {
			t.Errorf("%s: got %s", term, got)
		}
	}
}
