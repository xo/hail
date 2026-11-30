package compat

// This file reads what the test suites of real programs written in bash,
// such as bats-core, report, and compares the reports of two shells. The
// programs are fetched at test time only, into a folder outside the
// repository, by contrib/fetch-programs.sh. The repository never holds a
// file of them, as for the tests of GNU bash (D8).

import (
	"bufio"
	"bytes"
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// ProgramsDir is the folder into which contrib/fetch-programs.sh fetches
// the programs, each in a folder of its name.
const ProgramsDir = "/var/tmp/hail-suites"

// Program is a program written in bash whose own test suite runs under a
// shell. Its pinned release is the one that contrib/fetch-programs.sh
// fetches.
type Program struct {
	// Name is the name of the program, which is also the name of its folder
	// in ProgramsDir.
	Name string
	// Version is the pinned release.
	Version string
	// Commit is the commit of the pinned release in the repository of the
	// program.
	Commit string
	// License is the license of the program.
	License string

	// versionFile is the file of the program, relative to its folder, that
	// holds versionText for the pinned release.
	versionFile string
	versionText string
	// pattern matches the files of the suites, relative to the folder of
	// the program.
	pattern string
}

// Programs are the programs whose test suites the harness runs, by name.
var Programs = map[string]*Program{
	"bats": {
		Name:        "bats",
		Version:     "1.14.0",
		Commit:      "eb7f42f8d608ac693d7a4b67474f6714ea68cfc5",
		License:     "MIT",
		versionFile: "libexec/bats-core/bats",
		versionText: "BATS_VERSION='1.14.0'",
		pattern:     "test/*.bats",
	},
	"bash-completion": {
		Name:        "bash-completion",
		Version:     "2.18.0",
		Commit:      "b80d38cce5645fb98acd4eba857843fdf66be570",
		License:     "GPL-2.0-or-later",
		versionFile: "bash_completion",
		versionText: "18 # x-release-please-minor",
		pattern:     "test/t/{,unit/}test_*.py",
	},
	"git": {
		Name:        "git",
		Version:     "2.56.1",
		Commit:      "03b41523c576f26ad34085378717a0c1b287470f",
		License:     "GPL-2.0-only",
		versionFile: "GIT-VERSION-FILE",
		versionText: "GIT_VERSION=2.56.1",
		pattern:     "t/t[0-9][0-9][0-9][0-9]-*.sh",
	},
}

// ProgramNames returns the names of Programs in order.
func ProgramNames() []string {
	var names []string
	for n := range Programs {
		names = append(names, n)
	}
	slices.Sort(names)
	return names
}

// Check returns an error when dir does not hold the pinned release of p.
func (p *Program) Check(dir string) error {
	data, err := os.ReadFile(filepath.Join(dir, p.versionFile))
	if err != nil {
		return fmt.Errorf("checking %s: %w. Run contrib/fetch-programs.sh %s", p.Name, err, p.Name)
	}
	if !bytes.Contains(data, []byte(p.versionText)) {
		return fmt.Errorf("checking %s: %s is not release %s", p.Name, dir, p.Version)
	}
	return nil
}

// Suites returns the files of the suites of p in dir, relative to dir, in
// order of their names.
func (p *Program) Suites(dir string) ([]string, error) {
	var names []string
	for _, pat := range expandBraces(p.pattern) {
		m, err := filepath.Glob(filepath.Join(dir, pat))
		if err != nil {
			return nil, fmt.Errorf("listing the suites of %s: %w", p.Name, err)
		}
		for _, path := range m {
			// A glob matches the names that begin with a dot too.
			if strings.HasPrefix(filepath.Base(path), ".") {
				continue
			}
			rel, err := filepath.Rel(dir, path)
			if err != nil {
				return nil, fmt.Errorf("listing the suites of %s: %w", p.Name, err)
			}
			names = append(names, filepath.ToSlash(rel))
		}
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("listing the suites of %s: %s holds no %s", p.Name, dir, p.pattern)
	}
	slices.Sort(names)
	return names, nil
}

// expandBraces expands the one brace form {a,b} in pattern, which
// filepath.Glob does not know.
func expandBraces(pattern string) []string {
	i := strings.IndexByte(pattern, '{')
	j := strings.IndexByte(pattern, '}')
	if i < 0 || j < i {
		return []string{pattern}
	}
	var out []string
	for alt := range strings.SplitSeq(pattern[i+1:j], ",") {
		out = append(out, pattern[:i]+alt+pattern[j+1:])
	}
	return out
}

// TestStatus is the outcome of one test of a program.
type TestStatus int

// The outcomes of a test.
const (
	// TestFailed is a test that failed, or that did not report.
	TestFailed TestStatus = iota
	// TestPassed is a test that passed.
	TestPassed
	// TestSkipped is a test that the suite skipped, or that it marks as a
	// known failure.
	TestSkipped
)

// TestResult is the outcome of one test of a suite.
type TestResult struct {
	// Name names the test in its suite. A name that repeats in a suite
	// gets " (2)", " (3)" and so on.
	Name string
	// Status is the outcome.
	Status TestStatus
	// Output is what the suite printed about a test that failed.
	Output string
}

// SuiteResult is the outcome of one suite of a program under one shell.
type SuiteResult struct {
	// Suite is the file of the suite.
	Suite string
	// Tests are the tests that the suite reported, in its order.
	Tests []TestResult
	// TimedOut is true when the suite ran past its time limit.
	TimedOut bool
	// SkippedAll is true when the suite skipped all of its tests, as a
	// script of git does when the host lacks what it tests.
	SkippedAll bool
	// Output is what the suite printed, for a suite that reported no test
	// or ran out of time.
	Output []byte
	// Err is set when the suite could not run.
	Err error
}

// tapLine matches a line of TAP that reports a test. Git writes "- "
// before the name, and for a test that it skips, "# skip" with no name
// before it.
var tapLine = regexp.MustCompile(`^(not )?ok \d+\b(?: -)?\s*(.*?)\s*(?:# (?i:(skip|todo))\b.*)?$`)

// tapSkipAll matches the plan of a report in TAP that skips every test.
var tapSkipAll = regexp.MustCompile(`(?m)^1\.\.0\b`)

// SkipsAll reports whether a report in TAP skips every test.
func SkipsAll(out []byte) bool {
	return tapSkipAll.Match(out)
}

// ParseTAP returns the tests that a report in TAP reports, as bats --tap
// and the test scripts of git write it. A test marked "# skip" is skipped,
// and so is one marked "# TODO", a known failure in git. The lines that
// begin with "#" after a test that failed are its output.
func ParseTAP(out []byte) []TestResult {
	var tests []TestResult
	seen := make(map[string]int)
	last := -1
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		line := sc.Text()
		m := tapLine.FindStringSubmatch(line)
		if m == nil {
			if last >= 0 && strings.HasPrefix(line, "#") {
				tests[last].Output += line + "\n"
			}
			continue
		}
		t := TestResult{Name: uniqueName(seen, m[2]), Status: TestPassed}
		switch {
		case m[3] != "":
			t.Status = TestSkipped
		case m[1] != "":
			t.Status = TestFailed
		}
		tests = append(tests, t)
		last = -1
		if t.Status == TestFailed {
			last = len(tests) - 1
		}
	}
	return tests
}

// uniqueName returns name, or name with its count when it repeats.
func uniqueName(seen map[string]int, name string) string {
	seen[name]++
	if n := seen[name]; n > 1 {
		return name + " (" + strconv.Itoa(n) + ")"
	}
	return name
}

// junitSuites is the report that pytest --junitxml writes.
type junitSuites struct {
	Cases []junitCase `xml:"testsuite>testcase"`
}

// junitCase is one test in a report of pytest.
type junitCase struct {
	Class   string        `xml:"classname,attr"`
	Name    string        `xml:"name,attr"`
	Failure *junitMessage `xml:"failure"`
	Error   *junitMessage `xml:"error"`
	Skipped *junitMessage `xml:"skipped"`
}

// junitMessage is why a test failed or was skipped.
type junitMessage struct {
	Message string `xml:"message,attr"`
	Text    string `xml:",chardata"`
}

// ParseJUnit returns the tests in a report that pytest --junitxml wrote. A
// test that pytest skipped, or that it expected to fail, is skipped.
func ParseJUnit(data []byte) ([]TestResult, error) {
	var r junitSuites
	if err := xml.Unmarshal(data, &r); err != nil {
		return nil, fmt.Errorf("reading the report of pytest: %w", err)
	}
	var tests []TestResult
	seen := make(map[string]int)
	for _, c := range r.Cases {
		name := c.Name
		if i := strings.LastIndexByte(c.Class, '.'); i >= 0 {
			name = c.Class[i+1:] + "::" + c.Name
		}
		t := TestResult{Name: uniqueName(seen, name), Status: TestPassed}
		switch {
		case c.Failure != nil:
			t.Status, t.Output = TestFailed, c.Failure.Message+"\n"+c.Failure.Text
		case c.Error != nil:
			t.Status, t.Output = TestFailed, c.Error.Message+"\n"+c.Error.Text
		case c.Skipped != nil:
			t.Status = TestSkipped
		}
		tests = append(tests, t)
	}
	return tests, nil
}

// TestPair is one test of a suite under bash and under the shell.
type TestPair struct {
	// Name names the test in its suite.
	Name string
	// Bash and Shell are the outcomes under each. A test that one shell
	// did not report failed under that shell.
	Bash, Shell TestResult
	// ProcessOnly says why the test passes only when a subshell is a
	// process (D44). It is "" for a test that counts.
	ProcessOnly string
}

// SuiteCounts counts the tests of a suite.
type SuiteCounts struct {
	// Tests counts the tests that bash ran and did not skip.
	Tests int
	// Bash and Shell count the tests that passed under each.
	Bash, Shell int
	// Both counts the tests that passed under both.
	Both int
	// ShellOnly counts the tests that passed under bash and failed under
	// the shell. These are the differences of the shell.
	ShellOnly int
	// BashFailed counts the tests that failed under bash. Most depend on
	// the host, such as a program that it lacks.
	BashFailed int
	// ProcessOnly counts the tests that pass only when a subshell is a
	// process (D44). They do not count in the other counts.
	ProcessOnly int
}

// Add adds the counts of o to c.
func (c *SuiteCounts) Add(o SuiteCounts) {
	c.Tests += o.Tests
	c.Bash += o.Bash
	c.Shell += o.Shell
	c.Both += o.Both
	c.ShellOnly += o.ShellOnly
	c.BashFailed += o.BashFailed
	c.ProcessOnly += o.ProcessOnly
}

// PairTests pairs the tests of a suite of p under bash, ref, with the tests
// of the same suite under the shell, got. The tests that bash skipped are
// left out. A test that passes only when a subshell is a process (D44)
// counts only in ProcessOnly. It returns the pairs, in the order of bash,
// and their counts.
func (p *Program) PairTests(ref, got SuiteResult) ([]TestPair, SuiteCounts) {
	byName := make(map[string]TestResult, len(got.Tests))
	for _, t := range got.Tests {
		byName[t.Name] = t
	}
	var pairs []TestPair
	var c SuiteCounts
	for _, b := range ref.Tests {
		if b.Status == TestSkipped {
			continue
		}
		s, ok := byName[b.Name]
		if !ok {
			s = TestResult{Name: b.Name, Status: TestFailed, Output: "the test did not report under the shell\n"}
		}
		pair := TestPair{Name: b.Name, Bash: b, Shell: s, ProcessOnly: processOnly(programProcessOnly[p.Name], ref.Suite, b.Name)}
		pairs = append(pairs, pair)
		if pair.ProcessOnly != "" {
			c.ProcessOnly++
			continue
		}
		c.Tests++
		bashOK, shellOK := b.Status == TestPassed, s.Status == TestPassed
		switch {
		case bashOK && shellOK:
			c.Bash++
			c.Shell++
			c.Both++
		case bashOK:
			c.Bash++
			c.ShellOnly++
		case shellOK:
			c.Shell++
			c.BashFailed++
		default:
			c.BashFailed++
		}
	}
	return pairs, c
}
