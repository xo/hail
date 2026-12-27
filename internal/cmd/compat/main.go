//go:build unix || windows

// Command compat runs the YAML cases of brush under a shell, compares each
// answer with the golden answer of bash or with the answer that the case
// gives, and prints how many cases pass, by file (W5). It is not part of
// hail.
//
// Run it from the root of the repository:
//
//	go run ./internal/cmd/compat --shell /path/to/hail
//
// The flag --run keeps the cases whose file and name hold a text, -v prints
// the differences of each case that fails, and --strict exits with status 1
// when a case fails.
//
// On Linux, FreeBSD and NetBSD, a case that sets pty runs on a
// pseudo-terminal. On Linux, when the run ends, no process that a case
// started is left (compat.KillLeftovers). The golden answers get the facts
// of the host that runs the cases, such as the paths of programs
// (compat.HostFacts).
//
// On Windows, the run holds itself and each case in a job object, the
// cases that set pty are skipped, and PATH holds the programs of Git for
// Windows (compat.TestPath). docs/VMS.md says how to run it in the VM.
//
// With --bash-tests, it runs the tests of GNU bash instead, tests/run-*
// with their *.right files, from a build of the pinned bash outside the
// repository (W14). It runs them under the pinned bash and under the shell
// of --shell, and prints for each shell how many tests match the *.right
// files, and for the shell how many match what the pinned bash printed:
//
//	go run ./internal/cmd/compat --bash-tests /var/tmp/hail-bash/bash-5.3.20/tests --shell /path/to/hail
//
// With --oils-specs, it runs the spec tests of Oils instead, the files
// spec/*.test.sh of a copy of Oils outside the repository that
// contrib/fetch-oils.sh fetches. It runs each case twice under the pinned
// bash and once under the shell of --shell, and prints for each file how
// many cases the shell answers as bash does:
//
//	go run ./internal/cmd/compat --oils-specs /var/tmp/hail-suites/oils --shell /path/to/hail
//
// With --yash-tests, --smoosh-tests or --modernish, it runs a POSIX test
// suite of another shell from the folder that contrib/fetch-posix-suites.sh
// made, under the pinned bash and under the shell of --shell, and prints
// for each file how many cases are the same under both (posix.go). The
// bash is /var/tmp/hail-bash/bash-5.3.20/bash, or the one that --bash names:
//
//	go run ./internal/cmd/compat --yash-tests /var/tmp/hail-suites/yash --shell /path/to/hail
//
// With --program, it runs the test suite of a real program written in bash
// instead, such as bats-core, from a copy of its pinned release that
// contrib/fetch-programs.sh fetches outside the repository. It runs each
// suite under the pinned bash and under the shell of --shell, and prints for
// each suite how many tests pass under each:
//
//	go run ./internal/cmd/compat --program bats --shell /path/to/hail
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/xo/hail/internal/compat"
	"github.com/xo/ox"
	"github.com/xo/ox/otx"
)

func main() {
	// A shell under test can start copies of itself without end, so the run
	// starts inside limits of processes and memory (compat.Contain).
	how, err := compat.Contain(compat.DefaultLimits)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
	fmt.Fprintf(os.Stderr, "running %s\n", how)
	cases, golden := compat.DefaultSuiteDirs()
	ox.Run(
		ox.Usage("compat", "runs the YAML cases of brush under a shell, and compares the answers"),
		ox.Flags().
			String("shell", "the shell to test").
			String("cases", "the folder of the YAML cases", ox.Default(cases)).
			String("golden", "the folder of the golden files", ox.Default(golden)).
			String("run", "run only the cases whose file and name hold this text").
			Bool("verbose", "print the differences of each case that fails", ox.Short("v")).
			Bool("strict", "exit with status 1 when a case fails").
			Int("jobs", "how many cases run at once", ox.Default(runtime.NumCPU())).
			String("bash-tests", "run the tests of GNU bash in this folder tests of a build of bash 5.3, instead of the YAML cases").
			String("bash", "the pinned bash, by default bash in the folder above --bash-tests, or "+defaultBash+" for --oils-specs").
			Duration("timeout", "how long one test of bash can run", ox.Default(2*time.Minute)).
			String("oils-specs", "run the spec tests of Oils in this copy of Oils, instead of the YAML cases").
			Duration("oils-timeout", "how long one case of Oils can run under one shell", ox.Default(10*time.Second)).
			Bool("oils-stderr", "compare the errors too, for --oils-specs").
			String("yash-tests", "run the POSIX tests of yash in this folder, instead of the YAML cases").
			String("smoosh-tests", "run the shell tests of smoosh in this folder, instead of the YAML cases").
			String("modernish", "run the tests of modernish in this folder, instead of the YAML cases").
			String("program", "run the test suite of this program, bats, bash-completion or git, instead of the YAML cases").
			String("program-dir", "the folder of the program of --program, by default /var/tmp/hail-suites/NAME"),
		ox.Exec(run),
	)
}

// result is the outcome of one case.
type result struct {
	diffs []compat.Difference
	err   error
}

// run runs the suite.
func run(ctx context.Context) error {
	if otx.String(ctx, "bash-tests") != "" {
		return runBashTests(ctx)
	}
	if otx.String(ctx, "oils-specs") != "" {
		return runOils(ctx)
	}
	if flag := posixSuiteFlag(ctx); flag != "" {
		return runPosixSuite(ctx, flag)
	}
	if otx.String(ctx, "program") != "" {
		return runProgram(ctx)
	}
	if otx.String(ctx, "shell") == "" {
		return errors.New("reading the flags: --shell names no shell")
	}
	// No process that a case started outlives the run.
	defer compat.KillLeftovers()
	shell, err := filepath.Abs(otx.String(ctx, "shell"))
	if err != nil {
		return fmt.Errorf("finding the shell: %w", err)
	}
	entries, err := compat.LoadSuite(otx.String(ctx, "cases"), otx.String(ctx, "golden"))
	if err != nil {
		return err
	}
	if filter := otx.String(ctx, "run"); filter != "" {
		entries = slices.DeleteFunc(entries, func(e compat.Entry) bool {
			return !strings.Contains(e.File+": "+e.Case.Name, filter)
		})
	}
	sh := compat.Shell{Path: shell}
	results := make([]result, len(entries))
	sem := make(chan struct{}, max(1, otx.Get[int](ctx, "jobs")))
	var wg sync.WaitGroup
	for i := range entries {
		e := &entries[i]
		if e.Skipped != "" {
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			got, err := sh.Run(e.Set, e.Case, e.Dir)
			if err != nil {
				results[i] = result{err: err}
				return
			}
			results[i] = result{diffs: compat.Compare(e.Case, e.Want, got)}
		}()
	}
	wg.Wait()
	failed := report(entries, results, otx.Get[bool](ctx, "verbose"))
	if failed != 0 && otx.Get[bool](ctx, "strict") {
		compat.KillLeftovers()
		os.Exit(1)
	}
	return nil
}

// count is the outcome of the cases of one file. processOnly counts the
// cases that pass only when a subshell is a process (D44), apart from the
// other skipped cases.
type count struct {
	passed, failed, skipped, processOnly int
}

// report prints the counts by file, and the failures and the skips of D44
// with -v. It returns the count of the cases that failed.
func report(entries []compat.Entry, results []result, verbose bool) int {
	var files []string
	counts := make(map[string]*count)
	var total count
	for i, e := range entries {
		c, ok := counts[e.File]
		if !ok {
			c = new(count)
			counts[e.File] = c
			files = append(files, e.File)
		}
		r := results[i]
		switch {
		case e.ProcessOnly:
			c.processOnly++
			total.processOnly++
			if verbose {
				fmt.Printf("SKIPPED (D44) %s: %s\n  %s\n", e.File, e.Case.Name, e.Skipped)
			}
		case e.Skipped != "":
			c.skipped++
			total.skipped++
		case r.err == nil && len(r.diffs) == 0:
			c.passed++
			total.passed++
		default:
			c.failed++
			total.failed++
			if verbose {
				fmt.Printf("FAIL %s: %s\n", e.File, e.Case.Name)
				if r.err != nil {
					fmt.Printf("  error: %v\n", r.err)
				}
				for _, d := range r.diffs {
					fmt.Printf("  %s\n", d)
				}
			}
		}
	}
	width := len("FILE")
	for _, f := range files {
		width = max(width, len(f))
	}
	fmt.Printf("%-*s %7s %7s %7s %7s\n", width, "FILE", "PASSED", "FAILED", "SKIPPED", "D44")
	for _, f := range files {
		c := counts[f]
		fmt.Printf("%-*s %7d %7d %7d %7d\n", width, f, c.passed, c.failed, c.skipped, c.processOnly)
	}
	fmt.Printf("%-*s %7d %7d %7d %7d\n", width, "TOTAL", total.passed, total.failed, total.skipped, total.processOnly)
	fmt.Println()
	fmt.Println("D44 counts the cases that pass only when a subshell is a process. hail skips them (D44).")
	return total.failed
}
