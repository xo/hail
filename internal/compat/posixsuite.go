package compat

// This file holds what the POSIX test suites of other shells have in
// common: the tests of yash, the shell tests of smoosh and the tests of
// modernish. Each suite runs under the pinned bash and under the shell
// under test, and the harness compares what the two shells did, case by
// case (D34). It also counts how many cases pass against what the suite
// itself expects. The suites are fetched outside the repository by
// contrib/fetch-posix-suites.sh, and the repository never holds a file of
// them.

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// SuiteVerdict is how a case ended against what its suite expects.
type SuiteVerdict int

// The verdicts of a case against its suite.
const (
	// SuitePassed is a case that gave what the suite expects.
	SuitePassed SuiteVerdict = iota
	// SuiteFailed is a case that did not give what the suite expects, or
	// that did not end.
	SuiteFailed
	// SuiteSkipped is a case that the suite skipped.
	SuiteSkipped
	// SuiteUnjudged is a case for which the suite states no expectation,
	// such as a feature that modernish detects.
	SuiteUnjudged
)

// String names the verdict, as the report prints it.
func (v SuiteVerdict) String() string {
	switch v {
	case SuitePassed:
		return "passed"
	case SuiteFailed:
		return "failed"
	case SuiteSkipped:
		return "skipped"
	case SuiteUnjudged:
		return "unjudged"
	}
	return "verdict " + strconv.Itoa(int(v))
}

// SuitePart is one part of what a shell did in a case, which the harness
// compares with the same part under another shell, such as "stdout".
type SuitePart struct {
	// Name names the part.
	Name string
	// Got is what the shell gave.
	Got []byte
}

// SuiteCase is one case of a suite under one shell.
type SuiteCase struct {
	// File is the file of the suite that holds the case.
	File string
	// Name names the case in its file. File and Name together are unique.
	Name string
	// Verdict is how the case ended against what the suite expects.
	Verdict SuiteVerdict
	// Why says why the case failed or was skipped, when the suite says.
	Why string
	// Parts are the parts of what the shell did that the suite checks.
	Parts []SuitePart
}

// SuiteRun is a run of a suite under one shell.
type SuiteRun struct {
	// Cases are the cases that ran, in order.
	Cases []SuiteCase
	// Errors says, for a file whose run did not end well, why, such as
	// the last lines of its output.
	Errors map[string]string

	// paths are the paths that differ from run to run, such as the
	// temporary folders, with the names that replace them (normal).
	paths [][2]string
	// patterns are replaced in the same way, after the paths.
	patterns []suitePattern
}

// suitePattern is a regular expression and the text that replaces each of
// its matches. The text holds no reference to a group, so a "$" in it is a
// "$".
type suitePattern struct {
	re   *regexp.Regexp
	repl string
}

// addError records why the run of a file did not end well, after what it
// recorded for the file before.
func (r *SuiteRun) addError(file, why string) {
	if r.Errors == nil {
		r.Errors = make(map[string]string)
	}
	if prev := r.Errors[file]; prev != "" {
		why = prev + "\n" + why
	}
	r.Errors[file] = why
}

// normal returns b with the paths and patterns of the run replaced.
func (r *SuiteRun) normal(b []byte) []byte {
	for _, p := range r.paths {
		if p[0] != "" {
			b = bytes.ReplaceAll(b, []byte(p[0]), []byte(p[1]))
		}
	}
	for _, p := range r.patterns {
		b = p.re.ReplaceAllLiteral(b, []byte(p.repl))
	}
	return b
}

// SuiteComparison is one case of a suite under the pinned bash and under
// the shell under test.
type SuiteComparison struct {
	// File and Name name the case.
	File, Name string
	// Ref and Got are the verdicts against the suite under bash and under
	// the shell. A case that did not run under a shell is SuiteFailed.
	Ref, Got SuiteVerdict
	// Same is true when the shell did what bash did, part by part.
	Same bool
	// Why says how the shell differs from bash, with a short diff of each
	// part that differs.
	Why string
	// ProcessOnly says why the case passes only when a subshell is a
	// process (D44). It is "" for a case that counts. MarkProcessOnly sets
	// it.
	ProcessOnly string
}

// CompareSuiteRuns compares the run got of the shell under test with the
// run ref of the pinned bash, case by case. The cases come in the order of
// ref, and then the cases that ran only under the shell. A case that ran
// under one shell only differs. A part of a case is the same when it is
// the same under both shells, after each run replaced its own paths. A
// case that the suite skipped under both shells is the same, because its
// parts are not there.
func CompareSuiteRuns(ref, got *SuiteRun) []SuiteComparison {
	type key struct{ file, name string }
	index := make(map[key]int, len(got.Cases))
	for i, c := range got.Cases {
		index[key{c.File, c.Name}] = i
	}
	var out []SuiteComparison
	seen := make(map[key]bool, len(ref.Cases))
	for _, rc := range ref.Cases {
		k := key{rc.File, rc.Name}
		seen[k] = true
		cmp := SuiteComparison{File: rc.File, Name: rc.Name, Ref: rc.Verdict, Got: SuiteFailed}
		i, ok := index[k]
		if !ok {
			cmp.Why = "the case did not run under the shell"
			out = append(out, cmp)
			continue
		}
		gc := got.Cases[i]
		cmp.Got = gc.Verdict
		cmp.Same, cmp.Why = sameParts(ref, got, rc, gc)
		out = append(out, cmp)
	}
	for _, gc := range got.Cases {
		if seen[key{gc.File, gc.Name}] {
			continue
		}
		cmp := SuiteComparison{File: gc.File, Name: gc.Name, Ref: SuiteFailed, Got: gc.Verdict}
		cmp.Why = "the case did not run under bash"
		out = append(out, cmp)
	}
	return out
}

// sameParts compares the parts of the case rc of the run ref with the parts
// of the case gc of the run got. It returns whether they are the same, and
// if not, why.
func sameParts(ref, got *SuiteRun, rc, gc SuiteCase) (bool, string) {
	var why []string
	if (rc.Verdict == SuiteSkipped) != (gc.Verdict == SuiteSkipped) {
		why = append(why, fmt.Sprintf("the case %s under bash and %s under the shell", rc.Verdict, gc.Verdict))
	}
	parts := make(map[string][]byte, len(gc.Parts))
	for _, p := range gc.Parts {
		parts[p.Name] = p.Got
	}
	done := make(map[string]bool, len(rc.Parts))
	for _, p := range rc.Parts {
		done[p.Name] = true
		g, ok := parts[p.Name]
		if !ok {
			why = append(why, p.Name+": the shell gave no "+p.Name)
			continue
		}
		want, have := ref.normal(p.Got), got.normal(g)
		if !bytes.Equal(want, have) {
			why = append(why, p.Name+":\n"+ShortDiff(want, have, bashDiffLines))
		}
	}
	for _, p := range gc.Parts {
		if !done[p.Name] {
			why = append(why, p.Name+": bash gave no "+p.Name)
		}
	}
	if len(why) != 0 {
		return false, strings.Join(why, "\n")
	}
	return true, ""
}

// CheckSuitePin returns an error unless the folder dir holds a suite at the
// commit pin, as contrib/fetch-posix-suites.sh writes it in .hail-pin.
func CheckSuitePin(dir, pin string) error {
	b, err := os.ReadFile(filepath.Join(dir, ".hail-pin"))
	if err != nil {
		return fmt.Errorf("reading the pin of %s: %w. Run contrib/fetch-posix-suites.sh", dir, err)
	}
	if got := strings.TrimSpace(string(b)); got != pin {
		return fmt.Errorf("checking %s: it is at %s, and the pin is %s. Run contrib/fetch-posix-suites.sh", dir, got, pin)
	}
	return nil
}
