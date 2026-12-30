package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/internal/compat"
)

// checkResult is what the cases of one file gave through the programs.
type checkResult struct {
	name string
	// passed, failed and skipped count the cases.
	passed, failed, skipped int
	// missing counts the cases whose program the folder lacks.
	missing int
	// failures holds a text for each case that failed.
	failures []string
	// err is set when the file of the cases could not be read.
	err error
	// note says why every case of the file was skipped, or is "".
	note string
}

// hostNeeds holds, by the name of a file of cases, a command of the host
// that must succeed for the cases to run. The cases of unshare need user
// namespaces, which a host can forbid to a user without rights, as Ubuntu
// 24.04 does with AppArmor. The answers in memory come from a fake user
// (wraptest.User), so only a real run needs this. The cases of setarch run
// programs under linux32, which a kernel refuses on an arm64 processor
// that cannot run 32-bit programs. The arm64 runners of CI allow it.
var hostNeeds = map[string][]string{
	"setarch": {"setarch", "linux32", "true"},
	"unshare": {"unshare", "-r", "true"},
}

// hostAllows reports whether the host allows the cases of the file name.
func hostAllows(name string) error {
	need, ok := hostNeeds[name]
	if !ok {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, need[0], need[1:]...).CombinedOutput(); err != nil {
		return fmt.Errorf("%q fails on this host: %w: %s", need, err, bytes.TrimSpace(out))
	}
	return nil
}

// checkPrograms runs the cases of names, or of every applet when names is
// empty, through the programs in the folder dir, and compares each answer
// with the golden one (W87, W107). It runs jobs files at once. It starts
// itself again inside limits of processes and memory first (rule 15).
// With skipped, it also runs the cases that skip only the runs in memory.
func checkPrograms(dir string, names []string, jobs int, verbose, skipped bool) error {
	how, err := compat.Contain(compat.DefaultLimits)
	if err != nil {
		return err
	}
	defer compat.KillLeftovers()
	fmt.Fprintf(os.Stderr, "running %s\n", how)
	dir, err = filepath.Abs(dir)
	if err != nil {
		return err
	}
	if len(names) == 0 {
		if names, err = caseNames(); err != nil {
			return err
		}
	}
	r := runner{programs: dir, timeout: 20 * time.Second, limit: 16 << 20, skipped: skipped}
	results := make([]checkResult, len(names))
	var wg sync.WaitGroup
	ch := make(chan int)
	for range max(jobs, 1) {
		wg.Go(func() {
			for i := range ch {
				results[i] = r.check(names[i])
			}
		})
	}
	for i := range names {
		ch <- i
	}
	close(ch)
	wg.Wait()
	var total checkResult
	var failed []string
	for _, res := range results {
		switch {
		case res.err != nil:
			fmt.Printf("%s: %v\n", res.name, res.err)
			failed = append(failed, res.name)
			continue
		case res.failed > 0:
			fmt.Printf("%s: %d of %d cases failed\n", res.name, res.failed, res.passed+res.failed)
			failed = append(failed, res.name)
			if verbose {
				for _, f := range res.failures {
					fmt.Printf("  %s\n", strings.ReplaceAll(f, "\n", "\n    "))
				}
			} else {
				for _, f := range res.failures {
					first, _, _ := strings.Cut(f, "\n")
					fmt.Printf("  %s\n", first)
				}
			}
		case res.note != "":
			fmt.Printf("%s: every case skipped: %s\n", res.name, res.note)
		case res.missing > 0:
			fmt.Printf("%s: %d cases have no program in %s\n", res.name, res.missing, dir)
		}
		total.passed += res.passed
		total.failed += res.failed
		total.skipped += res.skipped
		total.missing += res.missing
	}
	fmt.Printf("%d files of cases: %d cases passed, %d failed, %d skipped, %d without a program\n",
		len(names), total.passed, total.failed, total.skipped, total.missing)
	if len(failed) > 0 {
		return fmt.Errorf("cases failed in %d files: %s", len(failed), strings.Join(failed, " "))
	}
	return nil
}

// caseNames returns the name of each file of cases under testdata/applets.
func caseNames() ([]string, error) {
	paths, err := filepath.Glob(applettest.CasesPath(".", "*"))
	if err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		return nil, errors.New("no cases: run appletgolden from the root of the repository")
	}
	names := make([]string, len(paths))
	for i, p := range paths {
		names[i] = strings.TrimSuffix(filepath.Base(p), ".yaml")
	}
	slices.Sort(names)
	return names, nil
}

// check runs the cases of the file name through the programs of r.
func (r runner) check(name string) checkResult {
	res := checkResult{name: name}
	cases, err := applettest.ReadCases(".", name)
	if err != nil {
		res.err = err
		return res
	}
	goldens, err := applettest.ReadGoldens(".", name)
	if err != nil {
		res.err = err
		return res
	}
	if err := hostAllows(name); err != nil {
		res.skipped = len(cases.Cases)
		res.note = err.Error()
		return res
	}
	answers := make(map[string]applettest.Answer)
	for _, a := range goldens.Cases {
		answers[a.Name] = a
	}
	for _, c := range cases.Cases {
		want, ok := answers[c.Name]
		switch {
		case !ok:
			res.failed++
			res.failures = append(res.failures, fmt.Sprintf("%s: no golden answer", c.Name))
			continue
		case c.SkipReal != "" || c.SkipOS[runtime.GOOS] != "" || c.SkipRealOS[runtime.GOOS] != "" || c.SkipRealArch[runtime.GOARCH] != "" ||
			c.Skip != "" && !r.skipped || c.Terminal != nil && !hasPTY,
			c.Root && os.Geteuid() != 0:
			res.skipped++
			continue
		}
		if _, err := r.program(c.Args[0]); err != nil {
			res.missing++
			continue
		}
		got, err := r.run(&c)
		if badName(err) || noXattrs(&c, err) {
			res.skipped++
			continue
		}
		if err != nil {
			res.failed++
			res.failures = append(res.failures, fmt.Sprintf("%s: %v", c.Name, err))
			continue
		}
		if runtime.GOOS == "windows" {
			sameModes(got, &want)
		}
		if diffs := applettest.Diff(&c, got, &want); len(diffs) > 0 {
			res.failed++
			res.failures = append(res.failures, fmt.Sprintf("%s: %s", c.Name, strings.Join(diffs, "\n")))
			continue
		}
		res.passed++
	}
	return res
}

// noXattrs reports whether the tree of the case c failed with the error err
// because the file system of the temporary folder has no extended attributes.
func noXattrs(c *applettest.Case, err error) bool {
	return errors.Is(err, errors.ErrUnsupported) && slices.ContainsFunc(c.Files, func(f applettest.File) bool {
		return len(f.Xattrs) > 0
	})
}

// sameModes gives each file of got the mode of the file of the same path in
// want. Windows keeps no mode of Unix, and a file there reads as 666 or
// 444, so the modes of the goldens cannot hold.
func sameModes(got, want *applettest.Answer) {
	modes := make(map[string]string, len(want.Files))
	for _, f := range want.Files {
		modes[f.Path] = f.Mode
	}
	for i, f := range got.Files {
		if m, ok := modes[f.Path]; ok {
			got.Files[i].Mode = m
		}
	}
}
