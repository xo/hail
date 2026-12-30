package infocmp

import (
	"os"
	"path/filepath"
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

// TestTermcap compares the listings in the form of termcap, and the compiled
// entries, with those of the reference.
func TestTermcap(t *testing.T) {
	tinfotest.Need(t)
	for _, term := range tinfotest.Sample(tinfotest.Terminals()) {
		t.Run(term, func(t *testing.T) {
			t.Parallel()
			tinfotest.Need(t, term)
			for _, flags := range tinfotest.Sample([]string{
				"-C", "-K", "-C -x", "-C -r", "-C -r -x", "-C -r -T", "-C -T", "-C -T -r -t", "-C -t", "-K -r -T -x", "-K -T -1", "-C -1", "-C -0",
				"-C -w 40", "-C -W -w 30 -r -T", "-C -W -w 50 -T -x -r", "-C -R SVr1", "-C -R AIX -T", "-C -sd", "-C -si -1", "-C -l", "-C -I", "-C -L",
				"-C -f -r", "-sc", "-sc -L -1", "-R BSD", "-R BSD -1x", "-C -q", "-C -d xterm", "-C -c linux", "-C -n vt100",
				"-C -u vt100", "-C -r -T -ux screen", "-Q1", "-Q2", "-Q3", "-Q3 -x", "-Q2 -x -0", "-Q2 -q -x -w 30", "-Q1 -1", "-Q4", "-Q0",
			}) {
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

// The two files of the source form that TestFiles compares.
const (
	oldSource = `# A comment.
base|the common part,
	am, cols#80, bel=^G, cup=\E[%i%p1%d;%p2%dH$<5>,
one|first|the first terminal,
	xenl, it#8, bold=\E[1m, XX, use=base,
two|the second terminal,
	km@, lines#24, acsc=qxaa, use=base, use=xterm,
three|the third terminal,
	am, cr=\r,
gone|removed from the second file, am,
both|other|a name for two, am,
`
	newSource = `base|the common part,
	am, cols#80, bel=^G, cup=\E[%i%p1%d;%p2%dH$<9>,
first|one|the first terminal,
	xenl, it#4, XX, U8#1, use=base,
two|the second terminal,
	lines#24, acsc=aaqx, use=base,
three|the third terminal,
	am, cr=\r,
new|only here, am,
both|a name, am,
other|another name, am,
`
)

// TestFiles compares the comparison of two files with that of the reference.
func TestFiles(t *testing.T) {
	tinfotest.Need(t, "xterm")
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	for name, text := range map[string]string{a: oldSource, b: newSource} {
		if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, flags := range tinfotest.Sample([]string{
		"-Fx", "-Fxd", "-Fxc", "-Fxn", "-Fxp", "-Fxq", "-FxcL", "-FxC", "-FxG -c", "-FxT -c", "-F -x -u", "-F -x -c",
	}) {
		for _, files := range [][]string{{a, b}, {b, a}, {a, a}} {
			args := append(strings.Fields(flags), files...)
			got, want := tinfotest.Run(Infocmp, nil, "", args...), tinfotest.Reference(t, "infocmp", nil, "", args...)
			// The names of the program and of the files are the same, and the
			// words of the messages are not.
			if got.Stdout != want.Stdout || got.Status != want.Status {
				t.Errorf("%q:\n got %s\nwant %s", args, got, want)
			}
		}
	}
}
