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

// runOils runs the spec tests of Oils under the pinned bash and under the
// shell of --shell, and prints how many cases the shell answers as bash
// does, by file.
func runOils(ctx context.Context) error {
	// No process that a case started outlives the run.
	defer compat.KillLeftovers()
	root, err := filepath.Abs(otx.String(ctx, "oils-specs"))
	if err != nil {
		return fmt.Errorf("finding the copy of Oils: %w", err)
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
	if otx.String(ctx, "shell") == "" {
		return errors.New("reading the flags: --oils-specs needs --shell")
	}
	shell, err := filepath.Abs(otx.String(ctx, "shell"))
	if err != nil {
		return fmt.Errorf("finding the shell: %w", err)
	}
	files, err := compat.LoadOilsFiles(root)
	if err != nil {
		return err
	}
	if filter := otx.String(ctx, "run"); filter != "" {
		for i := range files {
			files[i].Cases = slices.DeleteFunc(files[i].Cases, func(c compat.OilsCase) bool {
				return !strings.Contains(files[i].Name+": "+c.Name, filter)
			})
			files[i].ProcessOnly = slices.DeleteFunc(files[i].ProcessOnly, func(s compat.ProcessSkip) bool {
				return !strings.Contains(s.File+": "+s.Name, filter)
			})
		}
	}
	suite := compat.OilsSuite{
		Root:    root,
		Bash:    bash,
		Timeout: otx.Get[time.Duration](ctx, "oils-timeout"),
		Jobs:    max(1, otx.Get[int](ctx, "jobs")),
	}
	n := 0
	for _, f := range files {
		if f.Excluded == "" {
			n += len(f.Cases)
		}
	}
	fmt.Fprintf(os.Stderr, "running %d cases of Oils %s twice under %s and once under %s\n", n, compat.OilsRelease, bash, shell)
	results, err := suite.Run(shell, files)
	if err != nil {
		return err
	}
	differs := reportOils(files, results, otx.Get[bool](ctx, "oils-stderr"), otx.Get[bool](ctx, "verbose"))
	if differs != 0 && otx.Get[bool](ctx, "strict") {
		compat.KillLeftovers()
		os.Exit(1)
	}
	return nil
}

// defaultBash is the pinned bash that CONTRIBUTING.md builds, which the
// external suites use when --bash names none.
const defaultBash = "/var/tmp/hail-bash/bash-5.3.20/bash"

// oilsCounts counts the verdicts of the cases of one file. ni counts the
// cases that Oils marks N-I for bash, and niSame those of them that the
// shell answers as bash does. processOnly counts the cases that pass only
// when a subshell is a process, which do not run (D44).
type oilsCounts struct {
	verdicts    [compat.OilsUnstable + 1]int
	ni, niSame  int
	cases       int
	processOnly int
}

// reportOils prints the counts by file, the files that the harness leaves
// out, and the TOTAL line, and with verbose, why each case is not the same.
// It returns the count of the cases that differ or time out.
func reportOils(files []compat.OilsFile, results [][]compat.OilsResult, stderr, verbose bool) int {
	var total oilsCounts
	var rows []string
	width := len("FILE")
	for _, f := range files {
		if f.Excluded == "" && len(f.Cases)+len(f.ProcessOnly) != 0 {
			width = max(width, len(f.Name))
		}
	}
	for i, f := range files {
		if f.Excluded != "" {
			continue
		}
		c := oilsCounts{processOnly: len(f.ProcessOnly)}
		if verbose {
			for _, s := range f.ProcessOnly {
				fmt.Printf("SKIPPED (D44) %s: %s\n  %s\n\n", s.File, s.Name, s.Why)
			}
		}
		for j, k := range f.Cases {
			v, why := results[i][j].Verdict(stderr)
			c.cases++
			c.verdicts[v]++
			ni := k.BashQualifier() == "N-I"
			if ni {
				c.ni++
				if v == compat.OilsSame {
					c.niSame++
				}
			}
			if verbose && v != compat.OilsSame {
				label := ""
				if q := k.BashQualifier(); q != "" {
					label = " [Oils: " + q + " bash]"
				}
				fmt.Printf("%s %s: %s (line %d)%s\n", strings.ToUpper(v.String()), f.Name, k.Name, k.Line, label)
				for line := range strings.Lines(why) {
					fmt.Printf("  %s", line)
				}
				fmt.Print("\n\n")
			}
		}
		for v := range c.verdicts {
			total.verdicts[v] += c.verdicts[v]
		}
		total.cases += c.cases
		total.ni += c.ni
		total.niSame += c.niSame
		total.processOnly += c.processOnly
		// A file whose cases --run left out gets no line.
		if c.cases+c.processOnly != 0 {
			rows = append(rows, oilsRow(width, f.Name, c))
		}
	}
	fmt.Printf("%-*s %6s %6s %8s %10s %9s %9s %5s\n", width, "FILE", "CASES", "SAME", "DIFFERS", "TIMED OUT", "UNSTABLE", "N-I SAME", "D44")
	for _, r := range rows {
		fmt.Println(r)
	}
	fmt.Println(oilsRow(width, "TOTAL", total))
	fmt.Println()
	fmt.Println("N-I SAME counts the cases that Oils marks N-I for bash, and how many of them the shell answers as bash does.")
	fmt.Println("UNSTABLE counts the cases that bash answers in two ways in two runs. They do not count.")
	fmt.Println("D44 counts the cases that pass only when a subshell is a process. hail skips them (D44), and they are not in CASES.")
	fmt.Println()
	// The files left out, by reason.
	var reasons []string
	left := make(map[string][]string)
	for _, f := range files {
		if f.Excluded == "" {
			continue
		}
		if _, ok := left[f.Excluded]; !ok {
			reasons = append(reasons, f.Excluded)
		}
		left[f.Excluded] = append(left[f.Excluded], f.Name)
	}
	for _, r := range reasons {
		fmt.Printf("Left out %d files, because %s: %s\n", len(left[r]), r, strings.Join(left[r], ", "))
	}
	return total.verdicts[compat.OilsDiffers] + total.verdicts[compat.OilsTimedOut]
}

// oilsRow formats the counts of one file, or of every file.
func oilsRow(width int, name string, c oilsCounts) string {
	v := c.verdicts
	return fmt.Sprintf("%-*s %6d %6d %8d %10d %9d %9s %5d", width, name, c.cases,
		v[compat.OilsSame], v[compat.OilsDiffers], v[compat.OilsTimedOut], v[compat.OilsUnstable],
		fmt.Sprintf("%d/%d", c.niSame, c.ni), c.processOnly)
}
