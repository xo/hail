package compat

// This file reads the tests of GNU bash, tests/run-* with their *.tests and
// *.right files, and compares what a shell printed with the *.right files
// and with what the pinned bash printed (W14). The files of bash are under
// the GPLv3, so they are read in place from a build of bash outside the
// repository, and never copied into it (D8).

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// BashHelpers are the programs that a build of bash makes for its tests.
// The make target check copies them into the folder of the tests, and the
// tests find them on PATH.
var BashHelpers = []string{"recho", "zecho", "printenv", "xcase"}

// BashTest is one test of bash: a script run-NAME, which runs one or more
// test scripts under $THIS_SH and compares their output with *.right files.
type BashTest struct {
	// Name is the name of the script without "run-", such as "alias".
	Name string
	// Script is the name of the script, such as "run-alias".
	Script string
	// Helpers are the helper programs that the test runs (BashHelpers).
	Helpers []string
	// Terminal is true when the test uses /dev/tty, or starts an
	// interactive shell, and so needs a controlling terminal.
	Terminal bool
}

// bashTestsSkipped are the scripts run-* that the make target check does
// not run as tests. run-all runs every other script, and run-minimal is the
// run-all of a build of bash with fewer features.
var bashTestsSkipped = []string{"run-all", "run-minimal", "run-gprof"}

// LoadBashTests returns the tests in dir, the folder tests of a build of
// bash, in order of their names. It finds the helper programs that each test
// runs in its scripts, and in the scripts that those scripts name.
func LoadBashTests(dir string) ([]BashTest, error) {
	names, err := filepath.Glob(filepath.Join(dir, "run-*"))
	if err != nil {
		return nil, fmt.Errorf("listing the tests in %s: %w", dir, err)
	}
	var tests []BashTest
	for _, path := range names {
		script := filepath.Base(path)
		if slices.Contains(bashTestsSkipped, script) || strings.HasSuffix(script, ".orig") || strings.HasSuffix(script, "~") {
			continue
		}
		t, err := scanBashTest(dir, script)
		if err != nil {
			return nil, err
		}
		tests = append(tests, t)
	}
	if len(tests) == 0 {
		return nil, fmt.Errorf("finding the tests: %s holds no script run-*", dir)
	}
	return tests, nil
}

var (
	// bashScriptName matches the name of a script that a test runs or
	// sources, such as ./alias.tests, ./execscript or alias1.sub.
	bashScriptName = regexp.MustCompile(`[\w.+-]+\.(?:tests|sub)\b|\./[\w.+-]+`)
	// bashHelperName matches the name of a helper program as a word.
	bashHelperName = regexp.MustCompile(`\b(?:` + strings.Join(BashHelpers, "|") + `)\b`)
	// bashTerminalUse matches a use of /dev/tty, or a start of the shell
	// under test with -i.
	bashTerminalUse = regexp.MustCompile(`/dev/tty\b|\$\{?THIS_SH\}?[^\n|;&]*\s-i\b`)
)

// scanBashTest returns the test of the script run-NAME in dir. It reads the
// script, each script in dir that it names, and so on, to find the helper
// programs that the test runs, and whether it needs a terminal.
func scanBashTest(dir, script string) (BashTest, error) {
	t := BashTest{Name: strings.TrimPrefix(script, "run-"), Script: script}
	seen := map[string]bool{script: true}
	queue := []string{script}
	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		body, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			if name == script {
				return BashTest{}, fmt.Errorf("reading the test %s: %w", name, err)
			}
			continue
		}
		for _, h := range bashHelperName.FindAll(body, -1) {
			if !slices.Contains(t.Helpers, string(h)) {
				t.Helpers = append(t.Helpers, string(h))
			}
		}
		t.Terminal = t.Terminal || bashTerminalUse.Match(body)
		for _, m := range bashScriptName.FindAll(body, -1) {
			next := strings.TrimPrefix(string(m), "./")
			if seen[next] || strings.Contains(next, "/") {
				continue
			}
			seen[next] = true
			if info, err := os.Stat(filepath.Join(dir, next)); err == nil && info.Mode().IsRegular() {
				queue = append(queue, next)
			}
		}
	}
	slices.Sort(t.Helpers)
	return t, nil
}

// BashOutput is one output that the script of a test compared with a
// *.right file.
type BashOutput struct {
	// Right is the name of the *.right file, as the script named it.
	Right string
	// Want is the contents of the *.right file.
	Want []byte
	// Got is what the shell printed.
	Got []byte
}

// BashResult is the outcome of one test under one shell.
type BashResult struct {
	// Skipped says why the test did not run. It is "" for a test that ran.
	Skipped string
	// Err is set when the test could not run.
	Err error
	// TimedOut is true when the test ran past its time limit.
	TimedOut bool
	// Partial is what the file $BASH_TSTOUT held at the time limit, the
	// output of the test so far.
	Partial []byte
	// Outputs are the outputs that the script compared, in order.
	Outputs []BashOutput
	// Extra is what the script of the test wrote itself, outside the
	// outputs that it compared, without the lines that begin with
	// "warning:", which the scripts write to warn of a known difference.
	// The harness of bash counts any such output as a possible fault.
	Extra []byte

	// shell, work and tmp are the path of the shell, the folder that the
	// test ran in, and the temporary folder of the test, which holds its
	// home folder. They differ from run to run, and Same replaces them.
	shell, work, tmp string
}

// BashVerdict is how a test ended.
type BashVerdict int

// The verdicts of a test.
const (
	// BashMatches is a test whose output is the expected output.
	BashMatches BashVerdict = iota
	// BashDiffers is a test whose output differs, or that could not run.
	BashDiffers
	// BashTimedOut is a test that ran past its time limit.
	BashTimedOut
	// BashSkipped is a test that did not run.
	BashSkipped
)

// String names the verdict, as the report prints it.
func (v BashVerdict) String() string {
	switch v {
	case BashMatches:
		return "matches"
	case BashDiffers:
		return "differs"
	case BashTimedOut:
		return "timed out"
	case BashSkipped:
		return "skipped"
	}
	return "verdict " + strconv.Itoa(int(v))
}

// Right compares the result with the *.right files, as the harness of bash
// does: each output must be the same as its *.right file, and the script
// must print nothing else. It returns the verdict, and for a test that did
// not match, why, with a short diff.
func (r BashResult) Right() (BashVerdict, string) {
	if v, why, ok := r.ended(); ok {
		return v, why
	}
	var why []string
	for _, o := range r.Outputs {
		if !bytes.Equal(o.Want, o.Got) {
			why = append(why, o.Right+":\n"+ShortDiff(o.Want, o.Got, bashDiffLines))
		}
	}
	if len(r.Extra) != 0 {
		why = append(why, "the script printed more:\n"+ShortDiff(nil, r.Extra, bashDiffLines))
	}
	if len(why) != 0 {
		return BashDiffers, strings.Join(why, "\n")
	}
	return BashMatches, ""
}

// Same compares the result with the result ref of another shell, such as
// the pinned bash, in the same way as Right. The path of each shell and of
// the folder that it ran in count as the same.
func (r BashResult) Same(ref BashResult) (BashVerdict, string) {
	if v, why, ok := r.ended(); ok {
		return v, why
	}
	if ref.Skipped != "" || ref.Err != nil {
		return BashSkipped, "the reference did not run"
	}
	var why []string
	if len(r.Outputs) != len(ref.Outputs) {
		why = append(why, fmt.Sprintf("the script compared %d outputs, and %d under the reference", len(r.Outputs), len(ref.Outputs)))
	}
	for i := range min(len(r.Outputs), len(ref.Outputs)) {
		want, got := ref.normal(ref.Outputs[i].Got), r.normal(r.Outputs[i].Got)
		if !bytes.Equal(want, got) {
			why = append(why, r.Outputs[i].Right+":\n"+ShortDiff(want, got, bashDiffLines))
		}
	}
	if want, got := ref.normal(ref.Extra), r.normal(r.Extra); !bytes.Equal(want, got) {
		why = append(why, "what the script printed itself:\n"+ShortDiff(want, got, bashDiffLines))
	}
	if len(why) != 0 {
		return BashDiffers, strings.Join(why, "\n")
	}
	return BashMatches, ""
}

// ended returns the verdict of a test that was skipped, could not run, ran
// out of time, or compared no output.
func (r BashResult) ended() (BashVerdict, string, bool) {
	switch {
	case r.Skipped != "":
		return BashSkipped, r.Skipped, true
	case r.Err != nil:
		return BashDiffers, r.Err.Error(), true
	case r.TimedOut:
		why := "the test ran past its time limit"
		if len(r.Partial) != 0 {
			why += ". The last lines of its output:\n" + lastLines(r.Partial, bashDiffLines)
		}
		return BashTimedOut, why, true
	case len(r.Outputs) == 0:
		return BashDiffers, "the script compared no output", true
	}
	return 0, "", false
}

// normal returns b with the path of the shell, of the folder of the test
// and of its temporary folder replaced by $THIS_SH, $TESTS and $TMP.
func (r BashResult) normal(b []byte) []byte {
	for _, p := range [][2]string{{r.shell, "$THIS_SH"}, {r.work, "$TESTS"}, {r.tmp, "$TMP"}} {
		if p[0] != "" {
			b = bytes.ReplaceAll(b, []byte(p[0]), []byte(p[1]))
		}
	}
	return b
}

// bashDiffLines is the most lines that the diff of one output shows.
const bashDiffLines = 20

// lastLines returns the last n lines of b, as splitLines shows them.
func lastLines(b []byte, n int) string {
	lines := splitLines(b)
	return "  " + strings.Join(lines[max(0, len(lines)-n):], "\n  ")
}

// dropWarnings returns b without the lines that begin with "warning:".
func dropWarnings(b []byte) []byte {
	var out []byte
	for line := range bytes.Lines(b) {
		if !bytes.HasPrefix(line, []byte("warning:")) {
			out = append(out, line...)
		}
	}
	return out
}

// ShortDiff returns the lines that differ between want and got, at most
// limit of them. A line of want begins with "- ", a line of got with "+ ", and a
// line of both with two spaces. Up to two lines of both come before the
// first change. A line shows its control characters as Go escapes them.
func ShortDiff(want, got []byte, limit int) string {
	if bytes.Equal(want, got) {
		return ""
	}
	a, b := splitLines(want), splitLines(got)
	// The lines that both start and end with are not part of the diff.
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}
	var lines []string
	for _, l := range a[max(0, pre-2):pre] {
		lines = append(lines, "  "+l)
	}
	lines = append(lines, editScript(a[pre:len(a)-suf], b[pre:len(b)-suf])...)
	if len(lines) > limit {
		more := len(lines) - limit
		lines = append(lines[:limit], fmt.Sprintf("  ... and %d more lines", more))
	}
	return strings.Join(lines, "\n")
}

// splitLines splits b into lines. A last line with no line feed is marked,
// so that it differs from the same line with one.
func splitLines(b []byte) []string {
	var lines []string
	for line := range bytes.Lines(b) {
		s, ok := strings.CutSuffix(string(line), "\n")
		if !ok {
			s += " (no line feed at the end)"
		}
		q := strconv.Quote(s)
		lines = append(lines, q[1:len(q)-1])
	}
	return lines
}

// editScriptCells is the largest table of the longest common subsequence
// that editScript makes. A larger diff shows every line of a as removed and
// every line of b as added.
const editScriptCells = 4 << 20

// editScript returns the lines that turn a into b, from the longest common
// subsequence of the two: "- " for a line of a, "+ " for a line of b, and
// "  " for a line of both.
func editScript(a, b []string) []string {
	var out []string
	if len(a)*len(b) > editScriptCells {
		for _, l := range a {
			out = append(out, "- "+l)
		}
		for _, l := range b {
			out = append(out, "+ "+l)
		}
		return out
	}
	// lcs[i][j] is the length of the longest common subsequence of a[i:]
	// and b[j:].
	w := len(b) + 1
	lcs := make([]int, (len(a)+1)*w)
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i*w+j] = lcs[(i+1)*w+j+1] + 1
			} else {
				lcs[i*w+j] = max(lcs[(i+1)*w+j], lcs[i*w+j+1])
			}
		}
	}
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		switch {
		case i < len(a) && j < len(b) && a[i] == b[j]:
			out = append(out, "  "+a[i])
			i++
			j++
		case j == len(b) || i < len(a) && lcs[(i+1)*w+j] >= lcs[i*w+j+1]:
			out = append(out, "- "+a[i])
			i++
		default:
			out = append(out, "+ "+b[j])
			j++
		}
	}
	return out
}
