//go:build linux

// Command golden records the answers of bash to the YAML cases of brush, as
// golden files (D25). It is not part of hail.
//
// It runs each case of cases/compat under the bash that --bash names, as the
// harness of brush runs it: with the arguments --norc --noprofile and those
// of the case, a cleared environment, and a new temporary directory that
// holds the files of the case. A case that sets pty runs on a
// pseudo-terminal. It writes one golden file for each YAML file. It runs
// each case twice, and marks a part of the answer that differs between the
// two runs as unstable. It marks the parts of the answers that hold the time
// of the recording as clock parts (compat.ClockParts).
//
// A person runs it on Linux, with the bash that docs/PORT.md
// pins and contrib/build-bash.sh builds, from the root of the repository:
//
//	go run ./internal/cmd/golden --bash /var/tmp/hail-bash/bash-5.3.20/install/bin/bash
//
// CONTRIBUTING.md says how to build that bash. With --z, it records the
// answers of z.sh to the cases of the builtin z instead (D51, z.go).
package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/xo/hail/internal/compat"
	"github.com/xo/ox"
	"github.com/xo/ox/otx"
)

// oracleName is the name of the oracle that the cases name in
// incompatible_configs.
const oracleName = "bash"

// platform is the platform tag of the recording, as brush names Linux.
const platform = "linux"

func main() {
	// A shell under test can start copies of itself without end, so the run
	// starts inside limits of processes and memory (compat.Contain).
	how, err := compat.Contain(compat.DefaultLimits)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
	fmt.Fprintf(os.Stderr, "running %s\n", how)
	ox.Run(
		ox.Usage("golden", "records the answers of bash to the YAML cases of brush"),
		ox.Flags().
			String("bash", "the bash to run, built from the pinned archive").
			String("cases", "the folder of the YAML cases", ox.Default(filepath.Join("internal", "compat", "testdata", "brush", "cases", "compat"))).
			String("out", "the folder of the golden files", ox.Default(filepath.Join("internal", "compat", "testdata", "golden", "compat"))).
			Int("jobs", "how many cases run at once", ox.Default(runtime.NumCPU())).
			String("z", "record the cases of z with this z.sh, at the pinned commit (D51)").
			String("z-cases", "the file of the cases of z", ox.Default(filepath.Join("testdata", "z", "cases.yaml"))).
			String("z-out", "the file of the answers of z.sh", ox.Default(filepath.Join("testdata", "z", "golden.yaml"))),
		ox.Exec(run),
	)
}

// run records every YAML file of the cases folder.
func run(ctx context.Context) error {
	if otx.String(ctx, "bash") == "" {
		return errors.New("reading the flags: --bash names no bash")
	}
	// No process that a case started outlives the run.
	defer compat.KillLeftovers()
	bash, err := filepath.Abs(otx.String(ctx, "bash"))
	if err != nil {
		return fmt.Errorf("finding the bash: %w", err)
	}
	version, err := bashVersion(bash)
	if err != nil {
		return err
	}
	if version != compat.PinnedBash {
		return fmt.Errorf("checking the bash: %s is %s, and the pin is %s", bash, version, compat.PinnedBash)
	}
	if zsh := otx.String(ctx, "z"); zsh != "" {
		return recordZ(ctx, bash, zsh, otx.String(ctx, "z-cases"), otx.String(ctx, "z-out"))
	}
	r := &recorder{
		bash:    bash,
		version: version,
		osID:    hostOSID(),
		jobs:    max(1, otx.Get[int](ctx, "jobs")),
	}
	casesDir, outDir := otx.String(ctx, "cases"), otx.String(ctx, "out")
	var files []string
	err = filepath.WalkDir(casesDir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && filepath.Ext(path) == ".yaml" {
			files = append(files, path)
		}
		return err
	})
	if err != nil {
		return fmt.Errorf("listing %s: %w", casesDir, err)
	}
	slices.Sort(files)
	var total tally
	for _, path := range files {
		rel, err := filepath.Rel(casesDir, path)
		if err != nil {
			return fmt.Errorf("naming %s: %w", path, err)
		}
		// The name of the file under the folder of cases, such as
		// "compat/prompt.yaml", as ClockParts takes it.
		file := filepath.ToSlash(filepath.Join(filepath.Base(casesDir), rel))
		golden, t, err := r.recordFile(path, file)
		if err != nil {
			return err
		}
		total.add(t)
		out := filepath.Join(outDir, rel)
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return fmt.Errorf("making the folder of %s: %w", out, err)
		}
		if err := compat.WriteGoldenSet(out, golden); err != nil {
			return err
		}
	}
	fmt.Printf("%d files, %d cases: %d recorded, %d skipped, %d with an unstable part, %d out of time\n",
		len(files), total.cases, total.recorded, total.skipped, total.unstable, total.timedOut)
	for _, reason := range slices.Sorted(func(yield func(string) bool) {
		for k := range total.skipReasons {
			if !yield(k) {
				return
			}
		}
	}) {
		fmt.Printf("  skipped, %s: %d\n", reason, total.skipReasons[reason])
	}
	return nil
}

// tally counts what a recording did.
type tally struct {
	cases, recorded, skipped, unstable, timedOut int

	skipReasons map[string]int
}

// add adds o to t.
func (t *tally) add(o tally) {
	t.cases += o.cases
	t.recorded += o.recorded
	t.skipped += o.skipped
	t.unstable += o.unstable
	t.timedOut += o.timedOut
	if t.skipReasons == nil {
		t.skipReasons = make(map[string]int)
	}
	for k, v := range o.skipReasons {
		t.skipReasons[k] += v
	}
}

// recorder runs cases under one bash.
type recorder struct {
	bash    string
	version string
	osID    string
	jobs    int
}

// recordFile runs every case of one YAML file, and returns its golden set.
// file is the name of the YAML file under the folder of cases.
func (r *recorder) recordFile(path, file string) (*compat.GoldenSet, tally, error) {
	set, err := compat.ReadCaseSet(path)
	if err != nil {
		return nil, tally{}, err
	}
	golden := &compat.GoldenSet{
		Bash:  r.version,
		Env:   compat.BaseEnv(),
		Cases: make([]compat.GoldenCase, len(set.Cases)),
	}
	t := tally{skipReasons: make(map[string]int)}
	errs := make([]error, len(set.Cases))
	sem := make(chan struct{}, r.jobs)
	var wg sync.WaitGroup
	for i := range set.Cases {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			golden.Cases[i], errs[i] = r.recordCase(set, &set.Cases[i], filepath.Dir(path), file)
		}()
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return nil, tally{}, fmt.Errorf("recording %s: %w", path, err)
	}
	for _, c := range golden.Cases {
		t.cases++
		switch {
		case c.Skipped != "":
			t.skipped++
			t.skipReasons[c.Skipped]++
		default:
			t.recorded++
		}
		if len(c.Unstable) != 0 {
			t.unstable++
		}
		if c.TimedOut {
			t.timedOut++
		}
	}
	return golden, t, nil
}

// recordCase runs one case twice, and returns its answer. file is the name
// of the YAML file under the folder of cases.
func (r *recorder) recordCase(set *compat.CaseSet, c *compat.Case, yamlDir, file string) (compat.GoldenCase, error) {
	if reason := r.skipReason(set, c); reason != "" {
		return compat.GoldenCase{Name: c.Name, Skipped: reason}, nil
	}
	sh := compat.Shell{Path: r.bash}
	first, err := sh.Run(set, c, yamlDir)
	if err != nil {
		return compat.GoldenCase{}, fmt.Errorf("case %q: %w", c.Name, err)
	}
	second, err := sh.Run(set, c, yamlDir)
	if err != nil {
		return compat.GoldenCase{}, fmt.Errorf("case %q: %w", c.Name, err)
	}
	first.Unstable = compat.UnstableParts(first, second)
	first.Clock = compat.ClockParts(file, c.Name)
	return first, nil
}

// skipReason returns why the case does not run under the pinned bash on
// Linux, or "" when it runs. It follows should_skip_test of the runner of
// brush-test-harness, and adds the cases that the recorder cannot run.
func (r *recorder) skipReason(set *compat.CaseSet, c *compat.Case) string {
	switch {
	case c.Skip:
		return "the case sets skip"
	case slices.Contains(set.IncompatibleConfigs, oracleName) || slices.Contains(c.IncompatibleConfigs, oracleName):
		return "the case is incompatible with bash as an oracle"
	case r.osID != "" && slices.Contains(c.IncompatibleOS, r.osID):
		return "the case is incompatible with " + r.osID
	case slices.Contains(set.IncompatiblePlatforms, platform) || slices.Contains(c.IncompatiblePlatforms, platform):
		return "the case is incompatible with linux"
	case c.MinOracleVersion != "" && compareVersions(r.version, c.MinOracleVersion) < 0:
		return "the case needs bash " + c.MinOracleVersion + " or later"
	case c.MaxOracleVersion != "" && compareVersions(r.version, c.MaxOracleVersion) > 0:
		return "the case needs bash " + c.MaxOracleVersion + " or earlier"
	case c.Invocation != "" && c.Invocation != "ExecShellBinary":
		return "the recorder cannot run the invocation " + c.Invocation
	}
	return ""
}

// bashVersion returns $BASH_VERSION of the bash at path.
func bashVersion(path string) (string, error) {
	out, err := exec.Command(path, "--norc", "--noprofile", "-c", `printf %s "$BASH_VERSION"`).Output()
	if err != nil {
		return "", fmt.Errorf("reading the version of %s: %w", path, err)
	}
	return string(out), nil
}

// hostOSID returns the ID of /etc/os-release, as the harness of brush reads
// it, or "".
func hostOSID() string {
	body, err := os.ReadFile("/etc/os-release")
	if err != nil {
		return ""
	}
	for line := range strings.Lines(string(body)) {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "ID="); ok {
			return strings.Trim(v, `"'`)
		}
	}
	return ""
}

// compareVersions compares two dotted versions, such as "5.3" and "5.3.0",
// by their numbers. A missing number counts as 0, and the text after the
// numbers, such as "(1)-release", is ignored.
func compareVersions(a, b string) int {
	na, nb := versionNumbers(a), versionNumbers(b)
	for i := range max(len(na), len(nb)) {
		var x, y int
		if i < len(na) {
			x = na[i]
		}
		if i < len(nb) {
			y = nb[i]
		}
		if c := cmp.Compare(x, y); c != 0 {
			return c
		}
	}
	return 0
}

// versionNumbers returns the leading dotted numbers of a version.
func versionNumbers(v string) []int {
	var out []int
	for part := range strings.SplitSeq(v, ".") {
		digits := part
		if i := strings.IndexFunc(part, func(r rune) bool { return r < '0' || r > '9' }); i >= 0 {
			digits = part[:i]
		}
		n, err := strconv.Atoi(digits)
		if err != nil {
			break
		}
		out = append(out, n)
		if len(digits) != len(part) {
			break
		}
	}
	return out
}
