//go:build unix || windows

package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/xo/hail/internal/compat"
	"github.com/xo/ox/otx"
)

// defaultPosixBash is the pinned bash that runs the POSIX test suites when
// --bash names none: the build of bash that CONTRIBUTING.md makes.
const defaultPosixBash = "/var/tmp/hail-bash/bash-5.3.20/bash"

// posixSuiteFlags are the flags that each run a POSIX test suite.
var posixSuiteFlags = []string{"yash-tests", "smoosh-tests", "modernish"}

// posixSuiteFlag returns the flag of the POSIX test suite that the flags
// name, or "" when they name none.
func posixSuiteFlag(ctx context.Context) string {
	for _, f := range posixSuiteFlags {
		if otx.String(ctx, f) != "" {
			return f
		}
	}
	return ""
}

// runPosixSuite runs the POSIX test suite that the flag names under the
// pinned bash and under the shell of --shell, and prints the report.
func runPosixSuite(ctx context.Context, flag string) error {
	// No process that a case started outlives the run.
	defer compat.KillLeftovers()
	dir, err := filepath.Abs(otx.String(ctx, flag))
	if err != nil {
		return fmt.Errorf("finding the suite: %w", err)
	}
	if otx.String(ctx, "shell") == "" {
		return fmt.Errorf("reading the flags: --%s needs --shell", flag)
	}
	shell, err := filepath.Abs(otx.String(ctx, "shell"))
	if err != nil {
		return fmt.Errorf("finding the shell: %w", err)
	}
	bash := otx.String(ctx, "bash")
	if bash == "" {
		bash = defaultPosixBash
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
	filter := otx.String(ctx, "run")
	timeout := otx.Get[time.Duration](ctx, "timeout")
	jobs := max(1, otx.Get[int](ctx, "jobs"))
	var runSuite func(shell string) (*compat.SuiteRun, error)
	// processOnly says why a case passes only when a subshell is a process
	// (D44).
	var processOnly func(file, name string) string
	switch flag {
	case "yash-tests":
		if err := compat.CheckSuitePin(dir, compat.YashPin); err != nil {
			return err
		}
		tests, err := compat.LoadYashTests(dir)
		if err != nil {
			return err
		}
		tests = slices.DeleteFunc(tests, func(t compat.YashTest) bool { return !strings.Contains(t.Name, filter) })
		suite := compat.YashSuite{Dir: dir, Bash: bash, Timeout: timeout, Jobs: jobs}
		runSuite = func(shell string) (*compat.SuiteRun, error) { return suite.Run(shell, tests) }
		processOnly = compat.YashProcessOnly
	case "smoosh-tests":
		if err := compat.CheckSuitePin(dir, compat.SmooshPin); err != nil {
			return err
		}
		tests, err := compat.LoadSmooshTests(dir)
		if err != nil {
			return err
		}
		tests = slices.DeleteFunc(tests, func(t compat.SmooshTest) bool { return !strings.Contains(t.Name, filter) })
		suite := compat.SmooshSuite{Dir: dir, Timeout: timeout, Jobs: jobs}
		runSuite = func(shell string) (*compat.SuiteRun, error) { return suite.Run(shell, tests) }
		processOnly = compat.SmooshProcessOnly
	case "modernish":
		if err := compat.CheckSuitePin(dir, compat.ModernishPin); err != nil {
			return err
		}
		tests, err := compat.LoadModernishTests(dir)
		if err != nil {
			return err
		}
		tests.Sets = slices.DeleteFunc(tests.Sets, func(set string) bool { return !strings.Contains(set, filter) })
		if !strings.Contains(compat.ModernishCaps, filter) {
			tests.Caps = nil
		}
		suite := compat.ModernishSuite{Dir: dir, Timeout: timeout, Jobs: jobs}
		runSuite = func(shell string) (*compat.SuiteRun, error) { return suite.Run(shell, tests) }
		processOnly = compat.ModernishProcessOnly
	default:
		return errors.New("running a POSIX test suite: no suite is named " + flag)
	}
	// The shells run one after the other, so that each gets the whole of
	// --jobs.
	fmt.Fprintf(os.Stderr, "running the suite of --%s under %s\n", flag, bash)
	ref, err := runSuite(bash)
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "running the suite of --%s under %s\n", flag, shell)
	got, err := runSuite(shell)
	if err != nil {
		return err
	}
	verbose := otx.Get[bool](ctx, "verbose")
	if verbose {
		printSuiteErrors("bash 5.3", ref)
		printSuiteErrors(filepath.Base(shell), got)
	}
	cmps := compat.CompareSuiteRuns(ref, got)
	compat.MarkProcessOnly(cmps, processOnly)
	differ := reportPosixSuite(cmps, filepath.Base(shell), verbose)
	if differ != 0 && otx.Get[bool](ctx, "strict") {
		compat.KillLeftovers()
		os.Exit(1)
	}
	return nil
}

// printSuiteErrors prints why the run of each file of the suite under the
// shell name did not end well, in order of the files.
func printSuiteErrors(name string, run *compat.SuiteRun) {
	files := slices.Sorted(maps.Keys(run.Errors))
	for _, f := range files {
		fmt.Printf("ERROR %s: %s\n", name, f)
		for line := range strings.Lines(run.Errors[f]) {
			fmt.Printf("  %s\n", strings.TrimSuffix(line, "\n"))
		}
	}
}

// posixCounts counts the cases of one file of a suite. processOnly counts
// the cases that pass only when a subshell is a process (D44), which do not
// count in the other counts.
type posixCounts struct {
	cases, refPassed, gotPassed, same, processOnly int
}

// reportPosixSuite prints, for each file of the suite, how many cases pass
// against the suite under bash and under the shell, and how many cases
// under the shell are the same as under bash, and then the totals. A case
// that passes only when a subshell is a process counts only in the column
// D44. With verbose, it first prints how each case that is not the same
// differs, and why each case of D44 is skipped. It returns the count of the
// cases that count and are not the same.
func reportPosixSuite(cmps []compat.SuiteComparison, name string, verbose bool) int {
	var files []string
	counts := make(map[string]*posixCounts)
	var total posixCounts
	for _, c := range cmps {
		n, ok := counts[c.File]
		if !ok {
			n = new(posixCounts)
			counts[c.File] = n
			files = append(files, c.File)
		}
		if c.ProcessOnly != "" {
			n.processOnly++
			total.processOnly++
			if verbose {
				fmt.Printf("SKIPPED (D44) %s: %s\n  %s\n", c.File, c.Name, c.ProcessOnly)
			}
			continue
		}
		for _, p := range []*posixCounts{n, &total} {
			p.cases++
			if c.Ref == compat.SuitePassed {
				p.refPassed++
			}
			if c.Got == compat.SuitePassed {
				p.gotPassed++
			}
			if c.Same {
				p.same++
			}
		}
		if verbose && !c.Same {
			fmt.Printf("DIFF %s: %s\n", c.File, c.Name)
			for line := range strings.Lines(c.Why) {
				fmt.Printf("  %s\n", strings.TrimSuffix(line, "\n"))
			}
		}
	}
	width := len("TOTAL")
	for _, f := range files {
		width = max(width, len(f))
	}
	shellCol := strings.ToUpper(name) + " OK"
	fmt.Printf("%-*s %7s %11s %*s %7s %7s\n", width, "FILE", "CASES", "BASH 5.3 OK", len(shellCol), shellCol, "SAME", "D44")
	for _, f := range files {
		n := counts[f]
		fmt.Printf("%-*s %7d %11d %*d %7d %7d\n", width, f, n.cases, n.refPassed, len(shellCol), n.gotPassed, n.same, n.processOnly)
	}
	fmt.Printf("%-*s %7d %11d %*d %7d %7d\n", width, "TOTAL", total.cases, total.refPassed, len(shellCol), total.gotPassed, total.same, total.processOnly)
	fmt.Println()
	fmt.Println("D44 counts the cases that pass only when a subshell is a process. hail skips them (D44), and they are not in CASES.")
	return total.cases - total.same
}
