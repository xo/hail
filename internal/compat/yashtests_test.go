package compat

import (
	"slices"
	"strings"
	"testing"
)

func TestLoadYashTests(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"tests/b-p.tst": "test_oE 'b'\n",
		"tests/a-p.tst": "# %REQUIRETTY%\n",
		"tests/c-y.tst": "test_oE 'c'\n",
	})
	tests, err := LoadYashTests(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []YashTest{{Name: "a-p.tst", Terminal: true}, {Name: "b-p.tst"}}
	if !slices.Equal(tests, want) {
		t.Errorf("LoadYashTests = %v, want %v", tests, want)
	}
	if _, err := LoadYashTests(t.TempDir()); err == nil {
		t.Error("LoadYashTests of an empty folder gave no error")
	}
}

func TestParseYashResults(t *testing.T) {
	t.Parallel()
	trs := `%%% START: x-p.tst:5: prints a word
% exit status: expected=0 actual=0

% standard output diff:
--- -
+++ 5.out
@@ -1 +1 @@
-word
+other

% standard error diff:

%%% ERROR[FAILED]: x-p.tst:5: prints a word

%%% SKIPPED: x-p.tst:9: needs a thing

%%% START: x-p.tst:12: fails on purpose
% exit status: expected=n actual=130(INT)

% standard error (expecting non-empty output):
oops

%%% OK[FAILED_AS_EXPECTED]: x-p.tst:12: fails on purpose

%%% START: x-p.tst:20: never ends
% standard output diff:
`
	output := func(line, ext string) []byte { return []byte(line + "." + ext) }
	cases := parseYashResults("x-p.tst", []byte(trs), output)
	type summary struct {
		name    string
		verdict SuiteVerdict
		parts   []string
	}
	var got []summary
	for _, c := range cases {
		s := summary{name: c.Name, verdict: c.Verdict}
		for _, p := range c.Parts {
			s.parts = append(s.parts, p.Name+"="+strings.TrimSuffix(string(p.Got), "\n"))
		}
		got = append(got, s)
	}
	want := []summary{
		{"5: prints a word", SuiteFailed, []string{"status=0", "stdout=5.out", "stderr=5.err"}},
		{"9: needs a thing", SuiteSkipped, nil},
		{"12: fails on purpose", SuitePassed, []string{"status=130(INT)", "stderr=12.err"}},
		{"20: never ends", SuiteFailed, []string{"stdout=20.out"}},
	}
	if len(got) != len(want) {
		t.Fatalf("parseYashResults gave %d cases, want %d: %v", len(got), len(want), got)
	}
	for i := range want {
		if got[i].name != want[i].name || got[i].verdict != want[i].verdict || !slices.Equal(got[i].parts, want[i].parts) {
			t.Errorf("case %d = %v, want %v", i, got[i], want[i])
		}
	}
	if cases[0].Why == "" || cases[3].Why != "the case did not end" {
		t.Errorf("the reasons are %q and %q", cases[0].Why, cases[3].Why)
	}
}
