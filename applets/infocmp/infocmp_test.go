package infocmp

import (
	"strings"
	"testing"

	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/tinfo/tinfotest"
)

// TestGolden runs the cases of infocmp and compares the answers with infocmp of
// ncurses.
func TestGolden(t *testing.T) { applettest.Golden(t, Infocmp) }

// TestNoDatabase prints an entry of the list in hail on a system without a
// database.
func TestNoDatabase(t *testing.T) {
	got := tinfotest.RunBare(Infocmp, []string{"TERM=vt100"}, "", "-1")
	for _, want := range []string{"#\tReconstructed via infocmp from file: $HAIL\nvt100|", "\n\tcols#80,\n", "\n\tcup=\\E[%i%p1%d;%p2%dH$<5>,\n"} {
		if !strings.Contains(got.Stdout, want) || got.Status != 0 {
			t.Errorf("the listing lacks %q: %s", want, got)
		}
	}
	if got := tinfotest.RunBare(Infocmp, nil, "", "-D"); got != (tinfotest.Answer{}) {
		t.Errorf("-D gives %s, and there is no database", got)
	}
}

// TestAnalyze names the sequences of a string. infocmp of ncurses 6.6 repeats a
// part of a sequence with parameters, such as {DEC+CKM}[?1h, and hail does not.
func TestAnalyze(t *testing.T) {
	want := `is2: {DECSTR}{DEC-COLM;SCLM}{rmir}{DECPNM}
rs1: {RIS}
rs2: {is2}
smcup: {DEC+1049}\E[22;0;0t
rmcup: {DEC-1049}\E[23;0;0t
smkx: {DEC+CKM}{DECPAM}
rmkx: {DEC-CKM}{DECPNM}
`
	if got := tinfotest.RunBare(Infocmp, []string{"TERM=xterm"}, "", "-i"); got.Stdout != want || got.Status != 0 {
		t.Errorf("got %s; want %q", got, want)
	}
}

// TestMissing asks for the parts that hail leaves out.
func TestMissing(t *testing.T) {
	for _, args := range []string{"-C", "-K", "-F a b", "-Q 2", "-a", "-U", "-s c", "-R BSD"} {
		got := tinfotest.RunBare(Infocmp, []string{"TERM=xterm"}, "", strings.Fields(args)...)
		if got.Status != 1 || got.Stdout != "" || !strings.HasPrefix(got.Stderr, "infocmp: hail does not support -") {
			t.Errorf("%s: got %s", args, got)
		}
	}
}
