package compat

import (
	"path/filepath"
	"slices"
	"testing"
)

// TestClockForm checks that two renderings of different times in one format
// give one form, and that a wrong case or a missing pad does not.
func TestClockForm(t *testing.T) {
	t.Parallel()
	same := [][2]string{
		{"Date format with year: 'Sat Nov 28{%Y}'\n", "Date format with year: 'Mon Feb 02{%Y}'\n"},
		{"[NOV][SAT][NOVEMBER][SATURDAY][+0000][26][2026][28]", "[MAY][WED][MAY][WEDNESDAY][+0000][27][2027][3]"},
		{"[  Sat][    November][     2026-11-28][  11/28/26][28][0020][006][am]", "[  Thu][   September][     2027-09-02][  09/02/27][2][0020][004][pm]"},
	}
	for _, p := range same {
		if a, b := clockForm([]byte(p[0])), clockForm([]byte(p[1])); string(a) != string(b) {
			t.Errorf("forms differ: %q gives %q, and %q gives %q", p[0], a, p[1], b)
		}
	}
	differ := [][2]string{
		{"[NOV]", "[Nov]"},
		{"[  Sat]", "[Sat]"},
		{"[am]", "[AM]"},
		{"[+0]", "[0]"},
	}
	for _, p := range differ {
		if a, b := clockForm([]byte(p[0])), clockForm([]byte(p[1])); string(a) == string(b) {
			t.Errorf("%q and %q give the same form %q", p[0], p[1], a)
		}
	}
}

// TestCompareClockParts checks that Compare compares a clock part by form,
// and every other part exactly.
func TestCompareClockParts(t *testing.T) {
	t.Parallel()
	c := &Case{Name: "date"}
	want := GoldenCase{Stdout: Text("Sat Nov 28\n"), Stderr: Text("Sat\n"), Clock: []string{"stdout"}}
	got := GoldenCase{Stdout: Text("Mon Dec 07\n"), Stderr: Text("Sat\n")}
	if diffs := Compare(c, want, got); len(diffs) != 0 {
		t.Errorf("Compare gave %v, want no difference", diffs)
	}
	got.Stdout = Text("mon dec 07\n")
	if diffs := Compare(c, want, got); len(diffs) != 1 || diffs[0].Part != "stdout" {
		t.Errorf("Compare gave %v, want a difference in stdout", diffs)
	}
	got = GoldenCase{Stdout: Text("Sat Nov 28\n"), Stderr: Text("Sun\n")}
	if diffs := Compare(c, want, got); len(diffs) != 1 || diffs[0].Part != "stderr" {
		t.Errorf("Compare gave %v, want a difference in stderr", diffs)
	}
}

// TestClockCasesExist fails when a case that clockCases names is no longer
// in its YAML file, as after a copy of new cases that renamed it.
func TestClockCasesExist(t *testing.T) {
	t.Parallel()
	for file, names := range clockCases {
		set, err := ReadCaseSet(filepath.Join(casesDir, filepath.FromSlash(file)))
		if err != nil {
			t.Error(err)
			continue
		}
		for _, name := range names {
			if !slices.ContainsFunc(set.Cases, func(c Case) bool { return c.Name == name }) {
				t.Errorf("%s has no case %q, which clockCases names", file, name)
			}
			if len(ClockParts(file, name)) == 0 {
				t.Errorf("ClockParts(%q, %q) is empty", file, name)
			}
		}
	}
}
