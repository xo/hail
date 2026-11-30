//go:build unix || windows

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/xo/hail/internal/compat"
	"github.com/xo/ox/otx"
)

// runProgram runs the test suite of the program of --program under the
// pinned bash, and under the shell of --shell when it names one, and prints
// the report.
func runProgram(ctx context.Context) error {
	// No process that a suite started outlives the run.
	defer compat.KillLeftovers()
	name := otx.String(ctx, "program")
	p, ok := compat.Programs[name]
	if !ok {
		return fmt.Errorf("reading the flags: --program names %q, and the programs are %s", name, strings.Join(compat.ProgramNames(), ", "))
	}
	dir := otx.String(ctx, "program-dir")
	if dir == "" {
		dir = filepath.Join(compat.ProgramsDir, p.Name)
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return fmt.Errorf("finding %s: %w", p.Name, err)
	}
	if err := p.Check(dir); err != nil {
		return err
	}
	bash := otx.String(ctx, "bash")
	if bash == "" {
		bash = defaultBash
	}
	if bash, err = filepath.Abs(bash); err != nil {
		return fmt.Errorf("finding the bash: %w", err)
	}
	version, err := bashVersion(bash)
	if err != nil {
		return err
	}
	if version != compat.PinnedBash {
		return fmt.Errorf("checking the bash: %s is %s, and the pin is %s", bash, version, compat.PinnedBash)
	}
	var shell string
	if s := otx.String(ctx, "shell"); s != "" {
		if shell, err = filepath.Abs(s); err != nil {
			return fmt.Errorf("finding the shell: %w", err)
		}
	}
	suites, err := p.Suites(dir)
	if err != nil {
		return err
	}
	if filter := otx.String(ctx, "run"); filter != "" {
		suites = slices.DeleteFunc(suites, func(s string) bool {
			return !strings.Contains(s, filter)
		})
		if len(suites) == 0 {
			return errors.New("reading the flags: --run keeps no suite")
		}
	}
	ps := compat.ProgramSuite{
		Program: p,
		Dir:     dir,
		Timeout: otx.Get[time.Duration](ctx, "timeout"),
		Jobs:    max(1, otx.Get[int](ctx, "jobs")),
	}
	// The shells run one after the other, because the run of git points
	// the shell of its build at one shell at a time.
	fmt.Fprintf(os.Stderr, "running %d suites of %s %s under %s\n", len(suites), p.Name, p.Version, bash)
	ref, err := ps.Run(bash, bash, suites)
	if err != nil {
		return err
	}
	// Without a shell, the report compares bash with itself.
	got, shellName := ref, "bash"
	if shell != "" {
		shellName = filepath.Base(shell)
		fmt.Fprintf(os.Stderr, "running %d suites of %s %s under %s\n", len(suites), p.Name, p.Version, shell)
		if got, err = ps.Run(shell, bash, suites); err != nil {
			return err
		}
	}
	differ := reportProgram(p, ref, got, shellName, otx.Get[bool](ctx, "verbose"))
	if differ != 0 && shell != "" && otx.Get[bool](ctx, "strict") {
		compat.KillLeftovers()
		os.Exit(1)
	}
	return nil
}

// reportProgram prints the counts of each suite of p and the total, and with
// verbose, each test that failed under bash and each test that passed
// under bash and failed under the shell, with what the suite printed about
// it, and why each test of D44 is skipped. A test that passes only when a
// subshell is a process counts only in the column D44. It returns the count
// of the tests that passed under bash and failed under the shell.
func reportProgram(p *compat.Program, ref, got []compat.SuiteResult, name string, verbose bool) int {
	width := len("SUITE")
	for _, r := range ref {
		width = max(width, len(r.Suite))
	}
	type row struct {
		suite string
		c     compat.SuiteCounts
	}
	var rows []row
	var total compat.SuiteCounts
	for i, r := range ref {
		pairs, c := p.PairTests(r, got[i])
		rows = append(rows, row{r.Suite, c})
		total.Add(c)
		if !verbose {
			continue
		}
		printSuiteTrouble("bash 5.3", r)
		printSuiteTrouble(name, got[i])
		for _, pair := range pairs {
			switch {
			case pair.ProcessOnly != "":
				fmt.Printf("SKIPPED (D44) %s: %s\n  %s\n\n", r.Suite, pair.Name, pair.ProcessOnly)
			case pair.Bash.Status != compat.TestPassed:
				printTestFailure("bash 5.3", r.Suite, pair.Name, pair.Bash.Output)
			case pair.Shell.Status != compat.TestPassed:
				printTestFailure(name, r.Suite, pair.Name, pair.Shell.Output)
			}
		}
	}
	upper := strings.ToUpper(name)
	fmt.Printf("%-*s %6s %8s %8s %8s %10s %11s %5s\n", width, "SUITE", "TESTS", "BASH 5.3", upper, "BOTH", upper+" ONLY", "BASH FAILS", "D44")
	printRow := func(suite string, c compat.SuiteCounts) {
		fmt.Printf("%-*s %6d %8d %8d %8d %10d %11d %5d\n", width, suite, c.Tests, c.Bash, c.Shell, c.Both, c.ShellOnly, c.BashFailed, c.ProcessOnly)
	}
	for _, r := range rows {
		printRow(r.suite, r.c)
	}
	printRow("TOTAL", total)
	fmt.Println()
	fmt.Println("D44 counts the tests that pass only when a subshell is a process. hail skips them (D44), and they are not in TESTS.")
	return total.ShellOnly
}

// printSuiteTrouble prints why a suite under a shell could not run, ran out
// of time or reported no test, with the last lines of its output.
func printSuiteTrouble(shell string, r compat.SuiteResult) {
	var why string
	switch {
	case r.Err != nil:
		why = r.Err.Error()
	case r.TimedOut:
		why = "it ran out of time"
	case len(r.Tests) == 0 && !r.SkippedAll:
		why = "it reported no test"
	default:
		return
	}
	fmt.Printf("SUITE %s: %s, %s\n", shell, r.Suite, why)
	printIndented(tailLines(string(r.Output), 20))
}

// printTestFailure prints that a test failed under a shell, with the first
// lines of what the suite printed about it.
func printTestFailure(shell, suite, test, output string) {
	fmt.Printf("FAIL %s: %s: %s\n", shell, suite, test)
	printIndented(headLines(output, 40))
}

// printIndented prints text with each line indented, and then an empty
// line.
func printIndented(text string) {
	for line := range strings.Lines(text) {
		fmt.Printf("  %s", strings.TrimRight(line, "\n")+"\n")
	}
	fmt.Println()
}

// headLines returns the first n lines of s.
func headLines(s string, n int) string {
	lines := strings.SplitAfter(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = append(lines[:n], "...\n")
	}
	return strings.Join(lines, "")
}

// tailLines returns the last n lines of s.
func tailLines(s string, n int) string {
	lines := strings.SplitAfter(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "")
}
