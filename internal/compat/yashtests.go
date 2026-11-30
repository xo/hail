package compat

// This file reads the tests of yash and what its harness, run-test.sh,
// wrote about each case. The tests are under the GPLv2, and are read in
// place from a copy outside the repository (posixsuite.go).

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// YashPin is the commit of yash whose tests the harness runs, the release
// 2.61. contrib/fetch-posix-suites.sh fetches it.
const YashPin = "519475a68692ba3c375e40a62a39b2b48d4a431f"

// YashTest is one file of the tests of yash, such as alias-p.tst. The
// harness runs only the POSIX tests, the files *-p.tst, which every POSIX
// shell must pass. The files *-y.tst test what only yash does.
type YashTest struct {
	// Name is the name of the file.
	Name string
	// Terminal is true when the file needs a terminal of its own. Such a
	// file holds the word %REQUIRETTY%.
	Terminal bool
}

// LoadYashTests returns the POSIX tests of yash in dir, the folder of yash,
// in order of their names.
func LoadYashTests(dir string) ([]YashTest, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "tests", "*-p.tst"))
	if err != nil {
		return nil, fmt.Errorf("listing the tests of yash in %s: %w", dir, err)
	}
	slices.Sort(paths)
	var tests []YashTest
	for _, path := range paths {
		body, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("reading the test of yash %s: %w", path, err)
		}
		tests = append(tests, YashTest{
			Name:     filepath.Base(path),
			Terminal: bytes.Contains(body, []byte("%REQUIRETTY%")),
		})
	}
	if len(tests) == 0 {
		return nil, fmt.Errorf("finding the tests of yash: %s/tests holds no file *-p.tst", dir)
	}
	return tests, nil
}

// The lines of a result file of run-test.sh that the harness reads. Every
// other line is a line of a diff, which begins with a space, "+", "-" or
// "@".
const (
	yashStart      = "%%% START: "
	yashSkipped    = "%%% SKIPPED: "
	yashStatus     = "% exit status: "
	yashStdout     = "% standard output diff:"
	yashStderr     = "% standard error diff:"
	yashStderrSome = "% standard error (expecting non-empty output):"
)

// yashEnds maps the line that ends a case to its verdict. A case that
// fails as the test expects, because it shows a known fault of yash,
// passes.
var yashEnds = map[string]SuiteVerdict{
	"%%% OK[PASSED]: ":                 SuitePassed,
	"%%% OK[FAILED_AS_EXPECTED]: ":     SuitePassed,
	"%%% ERROR[FAILED]: ":              SuiteFailed,
	"%%% ERROR[PASSED_UNEXPECTEDLY]: ": SuiteFailed,
}

// parseYashResults returns the cases in trs, the result file that
// run-test.sh wrote for the test file. For each case, it keeps the parts
// that the case checks: the exit status, from trs, and the output and the
// errors, which output returns from the files that run-test.sh kept for the
// case, such as 12.out and 12.err for the case at line 12.
//
// A case is named by its line and its name, such as "12: echo". A case
// that started and did not end fails.
func parseYashResults(file string, trs []byte, output func(line, ext string) []byte) []SuiteCase {
	var cases []SuiteCase
	var cur *SuiteCase
	var line string
	var log []string
	name := func(rest string) (string, string) {
		rest = strings.TrimPrefix(rest, file+":")
		n, title, _ := strings.Cut(rest, ": ")
		return n, n + ": " + title
	}
	end := func(v SuiteVerdict, why string) {
		cur.Verdict = v
		if v == SuiteFailed {
			cur.Why = why
		}
		cases = append(cases, *cur)
		cur = nil
	}
	for l := range strings.Lines(string(trs)) {
		l = strings.TrimSuffix(l, "\n")
		switch {
		case strings.HasPrefix(l, yashStart):
			if cur != nil {
				end(SuiteFailed, "the case did not end")
			}
			var n string
			line, n = name(strings.TrimPrefix(l, yashStart))
			cur = &SuiteCase{File: file, Name: n}
			log = nil
			continue
		case strings.HasPrefix(l, yashSkipped):
			_, n := name(strings.TrimPrefix(l, yashSkipped))
			cases = append(cases, SuiteCase{File: file, Name: n, Verdict: SuiteSkipped})
			continue
		case cur == nil:
			continue
		case strings.HasPrefix(l, yashStatus):
			_, actual, _ := strings.Cut(l, " actual=")
			cur.Parts = append(cur.Parts, SuitePart{Name: "status", Got: []byte(actual + "\n")})
		case l == yashStdout:
			cur.Parts = append(cur.Parts, SuitePart{Name: "stdout", Got: output(line, "out")})
		case l == yashStderr || l == yashStderrSome:
			cur.Parts = append(cur.Parts, SuitePart{Name: "stderr", Got: output(line, "err")})
		}
		for prefix, v := range yashEnds {
			if strings.HasPrefix(l, prefix) {
				end(v, strings.Join(log, "\n"))
				break
			}
		}
		if cur != nil && len(log) < bashDiffLines {
			log = append(log, l)
		}
	}
	if cur != nil {
		end(SuiteFailed, "the case did not end")
	}
	return cases
}
