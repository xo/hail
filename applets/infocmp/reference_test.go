package infocmp

import (
	"strings"
	"testing"

	"github.com/xo/hail/applets/internal/tinfo/tinfotest"
)

// TestListings compares the listings of infocmp with those of its reference. No
// run has -x and more than two terminals, because ncurses 6.6 then mixes up the
// extended capabilities, and can crash.
func TestListings(t *testing.T) {
	tinfotest.Need(t)
	for _, term := range tinfotest.Terminals() {
		t.Run(term, func(t *testing.T) {
			t.Parallel()
			tinfotest.Need(t, term)
			for _, flags := range []string{
				"", "-x", "-0", "-1", "-1x", "-1fx", "-L", "-Lx", "-I", "-l", "-g", "-G", "-W -w 40 -x", "-W -f -w 50", "-w 30", "-q", "-sd -x",
				"-sl -1", "-si -L", "-R SVr1", "-R AIX -x", "-R Ultrix", "-e", "-E", "-ex", "-Ex", "-T -t -r -x", "-0 -1", "-W -1",
				"-d xterm", "-dx tmux-256color", "-c linux", "-n vt100", "-nx xterm", "-u vt100", "-ux screen", "-p -d vt220",
				"-q -dx dumb", "-L -d ansi",
			} {
				tinfotest.Compare(t, Infocmp, nil, "", append(strings.Fields(flags), term)...)
			}
		})
	}
}

// TestRuns compares single runs of infocmp with those of its reference.
func TestRuns(t *testing.T) {
	tinfotest.Need(t, "xterm", "vt100", "dumb", "linux")
	xterm := []string{"TERM=xterm"}
	for _, test := range []struct {
		env  []string
		args string
	}{
		{nil, ""},
		{xterm, ""},
		{xterm, "bogus"},
		{xterm, "xterm bogus"},
		{xterm, "xterm linux"},
		{xterm, "xterm linux dumb"},
		{xterm, "-d vt100"},
		{xterm, "-d"},
		{xterm, "-w x"},
		{xterm, "-w"},
		{xterm, "-s q"},
		{xterm, "-A /nonexistent"},
		{xterm, "-A /usr/share/terminfo -B /nonexistent -d xterm linux"},
		{xterm, "-A /usr/share/terminfo vt100"},
		{xterm, "-c vt100 linux dumb"},
		{xterm, "-w 0x20"},
		{xterm, "../x/xterm"},
		{xterm, "-D"},
		{[]string{"TERMINFO=/usr/share/terminfo"}, "-D"},
	} {
		tinfotest.Compare(t, Infocmp, test.env, "", strings.Fields(test.args)...)
	}
}
