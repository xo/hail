package compat

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestLoadModernishTests(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"lib/modernish/tst/zeta.t":   "",
		"lib/modernish/tst/alpha.t":  "",
		"lib/modernish/tst/run.sh":   "",
		"lib/modernish/cap/BUG_X.t":  "",
		"lib/modernish/cap/FEAT.t":   "",
		"lib/modernish/cap/README.x": "",
	})
	tests, err := LoadModernishTests(dir)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"alpha", "zeta"}; !slices.Equal(tests.Sets, want) {
		t.Errorf("Sets = %q, want %q", tests.Sets, want)
	}
	if want := []string{"BUG_X", "FEAT"}; !slices.Equal(tests.Caps, want) {
		t.Errorf("Caps = %q, want %q", tests.Caps, want)
	}
}

func TestParseModernishTests(t *testing.T) {
	t.Parallel()
	// Each line is as modernish prints it, with printf '  %03d: %-40s - %s\n'.
	line := func(n int, title, result string) string {
		return fmt.Sprintf("  %03d: %-40s - %s\n", n, title, result)
	}
	out := "--- a header ---\n" +
		"* lib/modernish/tst/alpha.t \n" +
		line(1, "adds two numbers", "ok") +
		line(2, "a title with - a dash in it", "xfail: BUG_X") +
		line(3, "a title that is longer than forty characters", "skipped: no FEAT") +
		line(4, "breaks", "FAIL: wrong") +
		"Out of 4 tests:\n"
	cases := parseModernishTests("alpha", []byte(out))
	type summary struct {
		name, result string
		verdict      SuiteVerdict
	}
	var got []summary
	for _, c := range cases {
		got = append(got, summary{c.Name, strings.TrimSuffix(string(c.Parts[0].Got), "\n"), c.Verdict})
	}
	want := []summary{
		{"001: adds two numbers", "ok", SuitePassed},
		{"002: a title with - a dash in it", "xfail: BUG_X", SuitePassed},
		{"003: a title that is longer than forty characters", "skipped: no FEAT", SuiteSkipped},
		{"004: breaks", "FAIL: wrong", SuiteFailed},
	}
	if !slices.Equal(got, want) {
		t.Errorf("parseModernishTests =\n%v\nwant\n%v", got, want)
	}
}

// TestModernishPIDTests checks that the result of a test that prints a
// process ID holds "PID" in its place, and that another result keeps its
// numbers.
func TestModernishPIDTests(t *testing.T) {
	t.Parallel()
	out := fmt.Sprintf("  006: %-40s - %s\n", "get shell PID (main shell)", "ok: 12345") +
		fmt.Sprintf("  010: %-40s - %s\n", "insubshell -u (regular subshell)", "ok: 12345")
	cases := parseModernishTests("process", []byte(out))
	if len(cases) != 2 {
		t.Fatalf("parseModernishTests gave %d cases, want 2", len(cases))
	}
	for i, want := range []string{"ok: PID\n", "ok: 12345\n"} {
		if got := string(cases[i].Parts[0].Got); got != want {
			t.Errorf("%s: result %q, want %q", cases[i].Name, got, want)
		}
	}
}

func TestParseModernishCaps(t *testing.T) {
	t.Parallel()
	cases := parseModernishCaps([]string{"BUG_X", "FEAT"}, []byte("FEAT\nOTHER\n"))
	var got []string
	for _, c := range cases {
		if c.File != ModernishCaps || c.Verdict != SuiteUnjudged {
			t.Errorf("case %s: file %q, verdict %v", c.Name, c.File, c.Verdict)
		}
		got = append(got, c.Name+"="+strings.TrimSuffix(string(c.Parts[0].Got), "\n"))
	}
	if want := []string{"BUG_X=no", "FEAT=yes", "OTHER=yes"}; !slices.Equal(got, want) {
		t.Errorf("parseModernishCaps = %q, want %q", got, want)
	}
}
