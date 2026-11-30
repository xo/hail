package compat

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The examples in these tests are made up for the tests. None comes from a
// suite.

func TestCompareSuiteRuns(t *testing.T) {
	t.Parallel()
	part := func(name, got string) SuitePart { return SuitePart{Name: name, Got: []byte(got)} }
	digits := []suitePattern{{re: regexp.MustCompile(`x[0-9]+`), repl: "x"}}
	ref := &SuiteRun{
		Cases: []SuiteCase{
			{File: "a", Name: "same", Parts: []SuitePart{part("stdout", "in /r/x\n")}},
			{File: "a", Name: "differs", Parts: []SuitePart{part("stdout", "one\n")}},
			{File: "a", Name: "missing", Parts: []SuitePart{part("status", "0")}},
			{File: "b", Name: "skipped", Verdict: SuiteSkipped},
			{File: "b", Name: "fewer parts", Parts: []SuitePart{part("status", "0"), part("stderr", "")}},
		},
		paths:    [][2]string{{"/r", "$TMP"}},
		patterns: digits,
	}
	got := &SuiteRun{
		Cases: []SuiteCase{
			{File: "a", Name: "same", Verdict: SuiteFailed, Parts: []SuitePart{part("stdout", "in /g/x12\n")}},
			{File: "a", Name: "differs", Parts: []SuitePart{part("stdout", "two\n")}},
			{File: "b", Name: "skipped", Verdict: SuiteSkipped},
			{File: "b", Name: "fewer parts", Parts: []SuitePart{part("status", "0")}},
			{File: "c", Name: "extra"},
		},
		paths:    [][2]string{{"/g", "$TMP"}},
		patterns: digits,
	}
	cmps := CompareSuiteRuns(ref, got)
	var names []string
	same := make(map[string]bool)
	for _, c := range cmps {
		names = append(names, c.Name)
		same[c.Name] = c.Same
	}
	if want := []string{"same", "differs", "missing", "skipped", "fewer parts", "extra"}; !slices.Equal(names, want) {
		t.Fatalf("CompareSuiteRuns gave the cases %q, want %q", names, want)
	}
	for name, want := range map[string]bool{"same": true, "differs": false, "missing": false, "skipped": true, "fewer parts": false, "extra": false} {
		if same[name] != want {
			t.Errorf("case %q: Same = %v, want %v (%s)", name, same[name], want, cmps[slices.Index(names, name)].Why)
		}
	}
	if c := cmps[0]; c.Ref != SuitePassed || c.Got != SuiteFailed {
		t.Errorf("case same: verdicts %v and %v, want passed and failed", c.Ref, c.Got)
	}
	if why := cmps[2].Why; !strings.Contains(why, "did not run under the shell") {
		t.Errorf("case missing: Why = %q, want the reason", why)
	}
	if why := cmps[1].Why; !strings.Contains(why, "- one") || !strings.Contains(why, "+ two") {
		t.Errorf("case differs: Why = %q, want a diff", why)
	}
}

func TestCheckSuitePin(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := CheckSuitePin(dir, "abc"); err == nil {
		t.Error("CheckSuitePin of a folder without .hail-pin gave no error")
	}
	if err := os.WriteFile(filepath.Join(dir, ".hail-pin"), []byte("abc\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := CheckSuitePin(dir, "abc"); err != nil {
		t.Errorf("CheckSuitePin of the pinned commit: %v", err)
	}
	if err := CheckSuitePin(dir, "def"); err == nil {
		t.Error("CheckSuitePin of another commit gave no error")
	}
}

func TestSuiteRunNormal(t *testing.T) {
	t.Parallel()
	r := &SuiteRun{
		paths:    [][2]string{{"/w/tests", "$WORK"}, {"/w", "$TMP"}},
		patterns: []suitePattern{{re: regexp.MustCompile(`\$WORK/tmp\.[0-9]+`), repl: "$WORK/tmp.$$"}},
	}
	got := string(r.normal([]byte("/w/tests/tmp.123/sh: /w/x\n")))
	if want := "$WORK/tmp.$$/sh: $TMP/x\n"; got != want {
		t.Errorf("normal = %q, want %q", got, want)
	}
}

// writeFiles writes each file of files, by its path relative to dir.
func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
