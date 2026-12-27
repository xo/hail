package compat

// This file reads the tests of modernish and what they print. modernish is
// a library for the shell, under the ISC license. It has two kinds of
// tests. Its regression tests, lib/modernish/tst/*.t, run through
// "modernish --test" and use the whole library. Its tests of the shell,
// lib/modernish/cap/*.t, detect features, quirks and bugs of the shell
// that runs it, and "thisshellhas --show" prints the ones that it detects.
// The files are read in place from a copy outside the repository
// (posixsuite.go).

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// ModernishPin is the commit of modernish whose tests the harness runs, the
// commit of 2026-11-18. contrib/fetch-posix-suites.sh fetches it.
const ModernishPin = "4888713169a7269b5d85f330133a4a9a8373544e"

// ModernishCaps is the file of the cases that are features, quirks and
// bugs of the shell, in a run of modernish.
const ModernishCaps = "cap"

// ModernishTests are the tests of modernish.
type ModernishTests struct {
	// Sets are the names of the sets of regression tests, such as
	// "arith" for lib/modernish/tst/arith.t.
	Sets []string
	// Caps are the names of the features, quirks and bugs that modernish
	// detects, such as "BUG_NOOCTAL" for lib/modernish/cap/BUG_NOOCTAL.t.
	Caps []string
}

// LoadModernishTests returns the tests of modernish in dir, the folder of
// modernish, in order of their names.
func LoadModernishTests(dir string) (ModernishTests, error) {
	var t ModernishTests
	for _, l := range []struct {
		sub   string
		names *[]string
	}{{"tst", &t.Sets}, {"cap", &t.Caps}} {
		paths, err := filepath.Glob(filepath.Join(dir, "lib", "modernish", l.sub, "*.t"))
		if err != nil {
			return ModernishTests{}, fmt.Errorf("listing the tests of modernish in %s: %w", dir, err)
		}
		for _, p := range paths {
			*l.names = append(*l.names, strings.TrimSuffix(filepath.Base(p), ".t"))
		}
		slices.Sort(*l.names)
		if len(*l.names) == 0 {
			return ModernishTests{}, fmt.Errorf("finding the tests of modernish: %s holds no file *.t", filepath.Join(dir, "lib", "modernish", l.sub))
		}
	}
	return t, nil
}

// modernishTestLine matches the line that "modernish --test" prints for
// one test: its number, its title padded to 40 characters, and its result,
// such as "  001: title    - ok".
var modernishTestLine = regexp.MustCompile(`^  ([0-9]{3}): (.{40,}?) - (.*)$`)

// modernishVerdicts maps the first word of the result of a test to its
// verdict. A test that fails as modernish expects, because the shell has a
// bug that modernish knows of, passes.
var modernishVerdicts = map[string]SuiteVerdict{
	"ok":      SuitePassed,
	"xfail":   SuitePassed,
	"skipped": SuiteSkipped,
	"FAIL":    SuiteFailed,
}

// parseModernishTests returns the cases that "modernish --test" printed in
// out for the set of tests set. A case is named by its number and its
// title, and its part "result" is the result that modernish printed, such
// as "ok" or "xfail: BUG_NOOCTAL".
func parseModernishTests(set string, out []byte) []SuiteCase {
	var cases []SuiteCase
	for l := range strings.Lines(string(out)) {
		m := modernishTestLine.FindStringSubmatch(strings.TrimSuffix(l, "\n"))
		if m == nil {
			continue
		}
		word, _, _ := strings.Cut(m[3], ":")
		v, ok := modernishVerdicts[word]
		if !ok {
			v = SuiteFailed
		}
		c := SuiteCase{
			File:    set,
			Name:    m[1] + ": " + strings.TrimRight(m[2], " "),
			Verdict: v,
			Parts:   []SuitePart{{Name: "result", Got: []byte(modernishResult(set, m[1], m[3]) + "\n")}},
		}
		if v != SuitePassed {
			c.Why = m[3]
		}
		cases = append(cases, c)
	}
	return cases
}

// modernishPIDTests are the tests of modernish, by set and number, whose
// result holds the process of the shell or of a job, as in "ok: 12345". The
// process differs on every run, under bash too, so modernishResult writes
// "PID" in its place.
var modernishPIDTests = map[string][]string{
	"process": {
		"006", // get shell PID (main shell)
		"008", // get shell PID (background subshell)
	},
}

// modernishPID matches a process ID in the result of a test.
var modernishPID = regexp.MustCompile(`[0-9]+`)

// modernishResult returns the result of the test number n of the set,
// with "PID" in place of each process ID, for the tests of
// modernishPIDTests.
func modernishResult(set, n, result string) string {
	if slices.Contains(modernishPIDTests[set], n) {
		return modernishPID.ReplaceAllLiteralString(result, "PID")
	}
	return result
}

// parseModernishCaps returns a case for each name in caps, and for each
// other name in out, the output of "thisshellhas --show", which prints one
// name of a feature, quirk or bug that modernish detected on each line. The
// part "detected" of a case is "yes" or "no". modernish states no
// expectation for them.
func parseModernishCaps(caps []string, out []byte) []SuiteCase {
	found := make(map[string]bool)
	names := slices.Clone(caps)
	for _, f := range strings.Fields(string(out)) {
		if !found[f] && !slices.Contains(caps, f) {
			names = append(names, f)
		}
		found[f] = true
	}
	cases := make([]SuiteCase, 0, len(names))
	for _, n := range names {
		got := "no"
		if found[n] {
			got = "yes"
		}
		cases = append(cases, SuiteCase{
			File:    ModernishCaps,
			Name:    n,
			Verdict: SuiteUnjudged,
			Parts:   []SuitePart{{Name: "detected", Got: []byte(got + "\n")}},
		})
	}
	return cases
}
