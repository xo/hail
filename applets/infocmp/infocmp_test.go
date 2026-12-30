package infocmp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/tinfo/tinfotest"
	"github.com/xo/terminfo"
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
	for _, args := range []string{"-a", "-U"} {
		got := tinfotest.RunBare(Infocmp, []string{"TERM=xterm"}, "", strings.Fields(args)...)
		if got.Status != 1 || got.Stdout != "" || !strings.HasPrefix(got.Stderr, "infocmp: hail does not support -") {
			t.Errorf("%s: got %s", args, got)
		}
	}
}

// TestFileFaults compares files with faults.
func TestFileFaults(t *testing.T) {
	dir := t.TempDir()
	for _, test := range []struct{ name, text, flags, want string }{
		{"unknown", "a|b|c, am, use=nothing,", "-F", "line 1, terminal a: there is no entry nothing to use"},
		{"outside", "a|b|c, am, use=nothing,", "-FT", "line 1, terminal a: there is no entry nothing to use"},
		{"twice", "a|b|c, am,\nd|b|e, am,", "-F", "line 2, terminal d: another entry has the name b"},
		{"loop", "a|b|c, am, use=d,\nd|x|e, am, use=a,", "-FT", "terminal a: including"},
	} {
		file := filepath.Join(dir, test.name)
		if err := os.WriteFile(file, []byte(test.text+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		got := tinfotest.Run(Infocmp, []string{"TERM=dumb"}, "", test.flags, "-x", file, file)
		if got.Status != 1 || !strings.Contains(got.Stderr, test.want) {
			t.Errorf("%s: got %s, want the message %q", test.name, got, test.want)
		}
	}
	missing := filepath.Join(dir, "missing")
	if got := tinfotest.Run(Infocmp, nil, "", "-F", missing, missing); got.Status != 1 || !strings.Contains(got.Stderr, "cannot open") {
		t.Errorf("a missing file gives %s", got)
	}
	if got := tinfotest.Run(Infocmp, nil, "", "-F", "-d", missing, missing, missing); got.Status != 0 || !strings.Contains(got.Stderr, "exactly two files") {
		t.Errorf("three files give %s", got)
	}
}

// TestTermcapReset takes the end of the characters for lines out of sgr0, as
// tic does for termcap.
func TestTermcapReset(t *testing.T) {
	for _, test := range []struct{ sgr, sgr0, leave, want string }{
		{"\x1b[0%?%p1%t;7%;m%?%p9%t\x0e%e\x0f%;", "\x1b[m\x0f", "\x0f", "\x1b[0m"},
		{"\x1b[0;10%?%p9%t;11%;m", "\x1b[0;10m", "\x1b[10m", "\x1b[0m"},
		{"\x1b[0%?%p9%t;11%;m", "\x1b[0m$<2>", "", "$<2>"},
		{"", "\x1b[m\x0f", "\x0f", "\x1b[m\x0f"},
		{"\x1b[5m", "\x1b[m", "", "\x1b[m"},
	} {
		e := newEntry(&terminfo.Terminfo{Names: []string{"x"}, Strings: map[int][]byte{
			terminfo.ExitAttributeMode: []byte(test.sgr0), terminfo.ExitAltCharsetMode: []byte(test.leave),
			terminfo.SetAttributes: []byte(test.sgr),
		}}, false)
		if test.leave == "" {
			e.strs[terminfo.ExitAltCharsetMode] = str{state: absent}
		}
		if got := e.termcapReset(); got != test.want {
			t.Errorf("sgr %q and sgr0 %q give %q, want %q", test.sgr, test.sgr0, got, test.want)
		}
	}
}
