//go:build unix

package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/xo/hail/internal/compat"
)

// caseTimeout is the time limit of one YAML case with --cases.
const caseTimeout = 15 * time.Second

// runCases runs the script of each YAML case once under each shell, jobs
// at a time, and prints the peak memory of the shells and the time of the
// whole run, in the folder dir. It does not compare the answers: internal/cmd/compat does
// that. A case runs as the harness runs it, with its arguments, its
// environment and its standard input, but without its files. A case that
// needs a pseudo-terminal, or another way to start the shell, is left out.
func runCases(shells []shell, jobs int, dir string) error {
	cases, golden := compat.DefaultSuiteDirs()
	entries, err := compat.LoadSuite(cases, golden)
	if err != nil {
		return err
	}
	entries = slices.DeleteFunc(entries, func(e compat.Entry) bool {
		return e.Skipped != "" || e.Case.Pty || e.Case.Invocation != ""
	})
	fmt.Printf("The script of each of %d YAML cases, run once, %d at a time.\n\n", len(entries), jobs)
	fmt.Println("Wall, user and system time in seconds, for the whole run. Peak RSS in MB, of each case.")
	fmt.Println("A peak marked with <= is not more than the median memory of the helper that")
	fmt.Println("started the shell, and the shell held at most that much.")
	fmt.Println()
	fmt.Println("| Shell | Wall | User | System | Peak RSS, median | Peak RSS, 99th percentile | Peak RSS, largest | Largest in | No answer |")
	fmt.Println("| --- | ---: | ---: | ---: | ---: | ---: | ---: | --- | ---: |")
	for _, sh := range shells {
		fmt.Fprintf(os.Stderr, "%s\n", sh.name)
		start := time.Now()
		usages := make([]usage, len(entries))
		failed := make([]bool, len(entries))
		sem := make(chan struct{}, max(1, jobs))
		var wg sync.WaitGroup
		for i := range entries {
			wg.Add(1)
			sem <- struct{}{}
			go func() {
				defer wg.Done()
				defer func() { <-sem }()
				u, a := runCase(sh, entries[i].Case, dir)
				usages[i], failed[i] = u, a.err != nil
			}()
		}
		wg.Wait()
		wall := time.Since(start)
		var user, sys time.Duration
		rss := make([]int64, len(usages))
		floors := make([]int64, len(usages))
		largest, timedOut := 0, 0
		for i, u := range usages {
			user += u.user
			sys += u.sys
			rss[i], floors[i] = u.rss, u.floor
			if u.rss > usages[largest].rss {
				largest = i
			}
			if failed[i] {
				timedOut++
			}
		}
		top := entries[largest]
		sorted := slices.Clone(rss)
		slices.Sort(sorted)
		slices.Sort(floors)
		floor := floors[len(floors)/2]
		fmt.Printf("| %s | %.1f | %.1f | %.1f | %s | %s | %.1f | %s: %s | %d |\n", sh.name,
			wall.Seconds(), user.Seconds(), sys.Seconds(),
			peak(sorted[len(sorted)/2], floor), peak(sorted[len(sorted)*99/100], floor),
			float64(usages[largest].rss)/(1<<20),
			top.File, top.Case.Name, timedOut)
	}
	return nil
}

// runCase runs the script of the case c once under the shell, in a new
// directory under parent.
func runCase(sh shell, c *compat.Case, parent string) (usage, answer) {
	dir, err := os.MkdirTemp(parent, "case-")
	if err != nil {
		return usage{}, answer{err: fmt.Errorf("making a directory: %w", err)}
	}
	defer os.RemoveAll(dir)
	var args []string
	for _, a := range compat.DefaultArgs {
		if !slices.Contains(c.RemovedDefaultArgs, a) {
			args = append(args, a)
		}
	}
	cmd := exec.Command(sh.path, append(args, c.Args...)...)
	cmd.Args[0] = compat.Argv0
	cmd.Dir = dir
	env := compat.BaseEnv()
	env["HOME"] = dir
	for k, v := range c.Env {
		env[k] = v
	}
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	if c.Stdin != nil {
		cmd.Stdin = strings.NewReader(*c.Stdin)
	}
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	return wait(cmd, caseTimeout, &stdout)
}
