//go:build unix || windows

package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/xo/hail/internal/compat"
	"github.com/xo/ox/otx"
)

// runBashTests runs the tests of bash under the pinned bash, and under the
// shell of --shell when it names one, and prints the report.
func runBashTests(ctx context.Context) error {
	// No process that a test started outlives the run.
	defer compat.KillLeftovers()
	dir, err := filepath.Abs(otx.String(ctx, "bash-tests"))
	if err != nil {
		return fmt.Errorf("finding the tests of bash: %w", err)
	}
	buildDir := filepath.Dir(dir)
	bash := otx.String(ctx, "bash")
	if bash == "" {
		bash = filepath.Join(buildDir, "bash")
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
	tests, err := compat.LoadBashTests(dir)
	if err != nil {
		return err
	}
	if filter := otx.String(ctx, "run"); filter != "" {
		tests = slices.DeleteFunc(tests, func(t compat.BashTest) bool {
			return !strings.Contains(t.Name, filter)
		})
	}
	suite := compat.BashSuite{
		Dir:      dir,
		BuildDir: buildDir,
		Timeout:  otx.Get[time.Duration](ctx, "timeout"),
		Jobs:     max(1, otx.Get[int](ctx, "jobs")),
	}
	// The shells run one after the other, because some tests write files of
	// fixed names in /tmp.
	fmt.Fprintf(os.Stderr, "running %d tests of bash under %s\n", len(tests), bash)
	ref, err := suite.Run(bash, tests)
	if err != nil {
		return err
	}
	var got []compat.BashResult
	if shell != "" {
		fmt.Fprintf(os.Stderr, "running %d tests of bash under %s\n", len(tests), shell)
		if got, err = suite.Run(shell, tests); err != nil {
			return err
		}
	}
	failed := reportBashTests(tests, ref, filepath.Base(shell), got, otx.Get[bool](ctx, "verbose"))
	if failed != 0 && otx.Get[bool](ctx, "strict") {
		compat.KillLeftovers()
		os.Exit(1)
	}
	return nil
}

// bashCounts counts the verdicts of the tests under one shell.
type bashCounts [compat.BashSkipped + 1]int

// reportBashTests prints the verdict of each test, and the counts, and with
// verbose, why each test failed under bash, and why each test differs under
// the shell from what bash printed. It returns the count of the tests whose
// output under the shell differs from the output under bash.
func reportBashTests(tests []compat.BashTest, ref []compat.BashResult, name string, got []compat.BashResult, verbose bool) int {
	var refRight, gotRight, gotSame bashCounts
	type row struct{ test, refRight, gotRight, gotSame string }
	var rows []row
	for i, t := range tests {
		v, why := ref[i].Right()
		refRight[v]++
		r := row{test: t.Name, refRight: v.String()}
		if verbose && v != compat.BashMatches {
			printFailure("bash 5.3", t.Name, ".right", why)
		}
		if got != nil {
			v, _ := got[i].Right()
			gotRight[v]++
			r.gotRight = v.String()
			v, why := got[i].Same(ref[i])
			gotSame[v]++
			r.gotSame = v.String()
			if verbose && v != compat.BashMatches {
				printFailure(name, t.Name, "bash 5.3", why)
			}
		}
		rows = append(rows, r)
	}
	width := len("TEST")
	for _, t := range tests {
		width = max(width, len(t.Name))
	}
	if got == nil {
		fmt.Printf("%-*s %-10s\n", width, "TEST", "BASH 5.3")
		for _, r := range rows {
			fmt.Printf("%-*s %-10s\n", width, r.test, r.refRight)
		}
	} else {
		fmt.Printf("%-*s %-10s %-10s %-10s\n", width, "TEST", "BASH 5.3", strings.ToUpper(name), "SAME")
		for _, r := range rows {
			fmt.Printf("%-*s %-10s %-10s %-10s\n", width, r.test, r.refRight, r.gotRight, r.gotSame)
		}
	}
	fmt.Println()
	labels := []string{"bash 5.3 against .right"}
	counts := []bashCounts{refRight}
	if got != nil {
		labels = append(labels, name+" against .right", name+" against bash 5.3")
		counts = append(counts, gotRight, gotSame)
	}
	width = 0
	for _, l := range labels {
		width = max(width, len(l))
	}
	fmt.Printf("%-*s %8s %8s %10s %8s\n", width, "TOTAL", "MATCHES", "DIFFERS", "TIMED OUT", "SKIPPED")
	for i, l := range labels {
		c := counts[i]
		fmt.Printf("%-*s %8d %8d %10d %8d\n", width, l, c[compat.BashMatches], c[compat.BashDiffers], c[compat.BashTimedOut], c[compat.BashSkipped])
	}
	return gotSame[compat.BashDiffers] + gotSame[compat.BashTimedOut]
}

// printFailure prints why a test failed under a shell, against what.
func printFailure(shell, test, against, why string) {
	fmt.Printf("FAIL %s: %s, against %s\n", shell, test, against)
	for line := range strings.Lines(why) {
		fmt.Printf("  %s", line)
	}
	fmt.Println()
}

// bashVersion returns $BASH_VERSION of the bash at path.
func bashVersion(path string) (string, error) {
	out, err := exec.Command(path, "--norc", "--noprofile", "-c", `printf %s "$BASH_VERSION"`).Output()
	if err != nil {
		return "", fmt.Errorf("reading the version of %s: %w", path, err)
	}
	return string(out), nil
}
