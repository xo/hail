//go:build unix

// Command bench runs a set of scripts under hail, bash and brush, several
// times each, and prints the time and the memory of each run (W17). It is
// not part of hail.
//
// Run it from the root of the repository, with the builds to measure:
//
//	go run ./internal/cmd/bench --hail ./hail --tinygo ./hail-tinygo
//
// bash is the one on PATH, or the one that --bash names. The pinned bash
// 5.3 runs too when --bash53 names it or it is in its default place. brush
// runs when --brush or HAIL_BENCH_BRUSH names it. --shell adds a shell,
// as name=path, such as a build of hail before a change. A shell that is
// not given or not found is skipped.
//
// For each script and shell, the table gives the median of the runs: the
// wall time, the user and system time and the peak resident memory of the
// largest process, which wait4 reports, and the wall time as a multiple of
// the time of bash. The first run of each script and shell is not counted.
// Its output and exit status are compared with those of bash, and the
// table marks a shell whose answer differs. A small helper starts each
// shell, so that the peak memory holds little of the memory of bench
// (internal/cmd/bench/helper). bench builds it with the go command.
//
// --applets measures the applets instead: the Go build and the TinyGo
// build of each one, from applets/cmd, against the program that it follows
// (W123). The cases are in appletcases.go, and the inputs that they read
// are generated from a seed under --data.
//
// --cases runs the script of each YAML case once under each shell instead,
// and prints the peak memory and the time of the whole run.
//
// --sizes builds hail with Go and with TinyGo, each without applets and
// with them, packs each build with upx, and prints the size of each beside
// bash and the programs that the applets follow, brush and uutils (W124).
// It checks that each build runs, and prints the time that each program
// takes to start.
//
// --suite runs the scripts of testdata/suite, short scripts in the style
// of real use, under bash and the other shells, the builds of hail of
// --sizes among them. It compares the standard output, the standard error
// and the exit status of each with those of bash (W124).
//
// A shell under test can start copies of itself without end, so the run
// starts inside limits of processes and memory (compat.Contain), and each
// run of a script has a time limit.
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
	"time"

	"github.com/xo/hail/internal/compat"
	"github.com/xo/ox"
	"github.com/xo/ox/otx"
)

// defaultAppletData is the folder of the inputs of --applets. It is on
// disk, as /tmp is often memory.
const defaultAppletData = "/var/tmp/hail-bench"

// defaultBash53 is where CONTRIBUTING.md builds the pinned bash 5.3.
const defaultBash53 = "/var/tmp/hail-bash/bash-5.3/install/bin/bash"

func main() {
	how, err := compat.Contain(compat.DefaultLimits)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
	fmt.Fprintf(os.Stderr, "running %s\n", how)
	ox.Run(
		ox.Usage("bench", "runs scripts under hail, bash and brush, and prints their time and memory"),
		ox.Flags().
			String("hail", "a Go build of hail").
			String("tinygo", "a TinyGo build of hail").
			String("bash", "bash, the shell that the others are compared with", ox.Default("bash")).
			String("bash53", "the pinned bash 5.3", ox.Default(defaultBash53)).
			String("brush", "brush, or $HAIL_BENCH_BRUSH").
			Array("shell", "another shell to measure, as name=path, such as another build of hail").
			Int("runs", "how many runs of each script count", ox.Default(5)).
			String("run", "run only the scripts whose name holds this text").
			Duration("timeout", "the time limit of one run", ox.Default("2m")).
			Bool("cases", "run the scripts of the YAML cases, and print their memory").
			Int("jobs", "how many YAML cases run at once, with --cases", ox.Default(max(1, runtime.NumCPU()/2))).
			Bool("applets", "measure the applets against their references instead of the shells").
			String("data", "the folder of the inputs and the builds, with --applets, --sizes and --suite", ox.Default(defaultAppletData)).
			Float64("scale", "multiply the size of each input, with --applets", ox.Default(1)).
			Bool("no-tinygo", "do not build and measure the TinyGo builds, with --applets, --sizes and --suite").
			Bool("reuse", "keep the builds of an earlier run, with --applets, --sizes and --suite").
			Bool("sizes", "measure the sizes of the builds of hail, bash, brush and uutils, and their start").
			Bool("suite", "run the scripts of the suite under each shell and compare them with bash").
			String("brush-coreutils", "brush built with its bundled uutils, with --sizes and --suite").
			String("uutils", "the program of uutils coreutils that holds every tool, with --sizes").
			String("uutils-dir", "a folder of the programs of uutils coreutils, one for each tool, with --sizes").
			Bool("no-upx", "do not pack the builds of hail with upx, with --suite"),
		ox.Exec(run),
	)
}

// shell is a shell to measure.
type shell struct {
	// name names the shell in the table.
	name string
	// path is the absolute path of the program.
	path string
	// argv0 is the name that the program gets as its first argument, or ""
	// for path.
	argv0 string
	// pathDir is a folder that goes first on PATH, or "".
	pathDir string
}

// run runs the benchmarks, or the YAML cases with --cases, the applets
// with --applets, the sizes with --sizes, or the suite with --suite.
func run(ctx context.Context) error {
	// No process that a run started outlives the program.
	defer compat.KillLeftovers()
	if otx.Get[bool](ctx, "sizes") || otx.Get[bool](ctx, "suite") {
		dir, err := os.MkdirTemp("", "hail-bench-")
		if err != nil {
			return fmt.Errorf("making a directory: %w", err)
		}
		defer os.RemoveAll(dir)
		if err := buildHelper(dir); err != nil {
			return err
		}
		if otx.Get[bool](ctx, "sizes") {
			return runSizes(ctx, dir)
		}
		return runSuite(ctx, dir)
	}
	if otx.Get[bool](ctx, "applets") {
		dir, err := os.MkdirTemp("", "hail-bench-")
		if err != nil {
			return fmt.Errorf("making a directory: %w", err)
		}
		defer os.RemoveAll(dir)
		if err := buildHelper(dir); err != nil {
			return err
		}
		return runApplets(ctx)
	}
	shells, err := findShells(ctx)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "hail-bench-")
	if err != nil {
		return fmt.Errorf("making a directory: %w", err)
	}
	defer os.RemoveAll(dir)
	if err := buildHelper(dir); err != nil {
		return err
	}
	printHost(shells)
	if otx.Get[bool](ctx, "cases") {
		return runCases(shells, otx.Get[int](ctx, "jobs"), dir)
	}
	scripts := filepath.Join(dir, "scripts")
	if err := writeScripts(scripts); err != nil {
		return err
	}
	benches := benchmarks(scripts)
	if filter := otx.String(ctx, "run"); filter != "" {
		benches = slices.DeleteFunc(benches, func(b benchmark) bool {
			return !strings.Contains(b.name, filter)
		})
	}
	runs := max(1, otx.Get[int](ctx, "runs"))
	timeout := otx.Duration(ctx, "timeout")
	var rows []row
	for _, b := range benches {
		fmt.Fprintf(os.Stderr, "%s\n", b.name)
		rows = append(rows, measure(b, shells, runs, timeout, dir, false)...)
	}
	printTable(rows, shells, runs)
	return nil
}

// findShells returns the shells that the flags name and that exist. bash
// comes first, as the others are compared with it.
func findShells(ctx context.Context) ([]shell, error) {
	brush := otx.String(ctx, "brush")
	if brush == "" {
		brush = os.Getenv("HAIL_BENCH_BRUSH")
	}
	candidates := []struct {
		name, path string
		required   bool
	}{
		{"bash", otx.String(ctx, "bash"), true},
		{"bash 5.3", otx.String(ctx, "bash53"), false},
		{"hail (Go)", otx.String(ctx, "hail"), false},
		{"hail (TinyGo)", otx.String(ctx, "tinygo"), false},
		{"brush", brush, false},
	}
	for _, s := range otx.Slice[string](ctx, "shell") {
		name, path, ok := strings.Cut(s, "=")
		if !ok {
			return nil, fmt.Errorf("reading --shell %q: want name=path", s)
		}
		candidates = append(candidates, struct {
			name, path string
			required   bool
		}{name, path, true})
	}
	var shells []shell
	for _, c := range candidates {
		if c.path == "" {
			continue
		}
		path, err := exec.LookPath(c.path)
		if err == nil {
			path, err = filepath.Abs(path)
		}
		if err != nil {
			if c.required {
				return nil, fmt.Errorf("finding %s: %w", c.name, err)
			}
			fmt.Fprintf(os.Stderr, "skipping %s: %v\n", c.name, err)
			continue
		}
		if slices.ContainsFunc(shells, func(s shell) bool { return s.path == path }) {
			continue
		}
		shells = append(shells, shell{name: c.name, path: path})
	}
	if len(shells) < 2 {
		return nil, errors.New("finding the shells: name a build of hail or brush with --hail, --tinygo or --brush")
	}
	return shells, nil
}

// printHost prints the processor and the system of the host, and the size
// of each shell, for the record of the results.
func printHost(shells []shell) {
	fmt.Printf("Host: %s, %d threads, %s/%s, %s\n\n", cpuName(), runtime.NumCPU(), runtime.GOOS, runtime.GOARCH,
		time.Now().Format("2006-01-02"))
	fmt.Println("| Shell | Path | Size |")
	fmt.Println("| --- | --- | ---: |")
	for _, s := range shells {
		size := "?"
		if fi, err := os.Stat(s.path); err == nil {
			size = formatSize(fi.Size())
		}
		fmt.Printf("| %s | `%s` | %s |\n", s.name, s.path, size)
	}
	fmt.Println()
}

// cpuName returns the model of the processor, from /proc/cpuinfo on Linux,
// or "unknown processor".
func cpuName() string {
	data, err := os.ReadFile("/proc/cpuinfo")
	if err != nil {
		return "unknown processor"
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		if name, ok := strings.CutPrefix(line, "model name"); ok {
			return strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(name), ":"))
		}
	}
	return "unknown processor"
}

// formatSize returns a size in bytes in MB with one decimal, as 1.5 MB.
func formatSize(n int64) string {
	return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
}

// usage is what one run of a shell took.
type usage struct {
	wall, user, sys time.Duration
	// rss is the peak resident memory of the largest process, in bytes.
	// floor is the peak memory of the helper, under which rss cannot read
	// (internal/cmd/bench/helper).
	rss, floor int64
}

// answer is what one run of a shell gave, to compare with bash.
type answer struct {
	stdout []byte
	// stderr holds at most the first maxOutput bytes of the standard error.
	stderr []byte
	status int
	// err is set when the run did not end by itself, such as after the
	// time limit.
	err error
}

// runOnce runs the shell with args in a new directory under parent, with
// its standard input empty, and returns its usage and its answer.
func runOnce(sh shell, args []string, parent string, timeout time.Duration) (usage, answer) {
	dir, err := os.MkdirTemp(parent, "run-")
	if err != nil {
		return usage{}, answer{err: fmt.Errorf("making a directory: %w", err)}
	}
	defer os.RemoveAll(dir)
	cmd := exec.Command(sh.path, args...)
	if sh.argv0 != "" {
		cmd.Args[0] = sh.argv0
	}
	cmd.Dir = dir
	path := os.Getenv("PATH")
	if sh.pathDir != "" {
		path = sh.pathDir + string(os.PathListSeparator) + path
	}
	cmd.Env = []string{
		"PATH=" + path,
		"HOME=" + dir,
		"LC_ALL=C",
		"TERM=dumb",
	}
	var stdout bytes.Buffer
	stderr := &capWriter{max: maxOutput}
	cmd.Stdout, cmd.Stderr = &stdout, stderr
	u, a := wait(cmd, timeout, &stdout)
	a.stderr = stderr.buf.Bytes()
	return u, a
}

// maxOutput is the most bytes of the standard error that a run keeps.
const maxOutput = 1 << 20

// capWriter keeps the first max bytes written to it, and drops the rest.
type capWriter struct {
	buf bytes.Buffer
	max int
}

// Write keeps what fits under the cap, and reports every byte written.
func (w *capWriter) Write(p []byte) (int, error) {
	if room := w.max - w.buf.Len(); room > 0 {
		w.buf.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}

// median returns the middle value of values, which it sorts.
func median[T int64 | time.Duration](values []T) T {
	if len(values) == 0 {
		return 0
	}
	slices.Sort(values)
	return values[len(values)/2]
}

// row is the result of one script under one shell.
type row struct {
	bench  string
	shell  shell
	median usage
	// failed says why the shell gave no result, or how its answer differs
	// from that of bash. It is "" when the answers agree.
	failed string
}

// measure runs the benchmark b under each shell: one run that is not
// counted and checks the answer, then runs more runs, which alternate
// between the shells. With strict, the check also compares the standard
// error, and the note gives the first line that differs.
func measure(b benchmark, shells []shell, runs int, timeout time.Duration, dir string, strict bool) []row {
	rows := make([]row, len(shells))
	samples := make([][]usage, len(shells))
	// broken is true for a shell whose run did not end by itself. It does
	// not run the script again.
	broken := make([]bool, len(shells))
	var want answer
	for i, sh := range shells {
		rows[i] = row{bench: b.name, shell: sh}
		_, got := runOnce(sh, b.args, dir, timeout)
		compat.KillLeftovers()
		switch {
		case got.err != nil:
			rows[i].failed, broken[i] = got.err.Error(), true
		case i == 0:
			want = got
		case strict:
			rows[i].failed = compareAnswers(want, got)
		case got.status != want.status:
			rows[i].failed = fmt.Sprintf("exit status %d, bash %d", got.status, want.status)
		case !bytes.Equal(got.stdout, want.stdout):
			rows[i].failed = "output differs from bash"
		}
	}
	for range runs {
		for i, sh := range shells {
			if broken[i] {
				continue
			}
			u, got := runOnce(sh, b.args, dir, timeout)
			// A process that the run left, outside the group of the
			// helper, must not slow or stop the next run.
			compat.KillLeftovers()
			if got.err != nil {
				rows[i].failed, broken[i] = got.err.Error(), true
				continue
			}
			samples[i] = append(samples[i], u)
		}
	}
	for i := range rows {
		var wall, user, sys []time.Duration
		var rss, floor []int64
		for _, u := range samples[i] {
			wall, user, sys = append(wall, u.wall), append(user, u.user), append(sys, u.sys)
			rss, floor = append(rss, u.rss), append(floor, u.floor)
		}
		rows[i].median = usage{
			wall: median(wall), user: median(user), sys: median(sys),
			rss: median(rss), floor: median(floor),
		}
	}
	return rows
}

// printTable prints the results: one row for each script and shell, and
// then the wall time of each script under each shell as a multiple of the
// time of bash.
func printTable(rows []row, shells []shell, runs int) {
	fmt.Printf("Median of %d runs. Wall, user and system time in milliseconds, peak RSS in MB.\n", runs)
	fmt.Println("A peak marked with <= is the memory of the helper that started the shell,")
	fmt.Println("and the shell held at most that much.")
	fmt.Println()
	fmt.Println("| Script | Shell | Wall | User | System | Peak RSS | Wall / bash |")
	fmt.Println("| --- | --- | ---: | ---: | ---: | ---: | ---: |")
	base := make(map[string]usage)
	for _, r := range rows {
		if r.shell.path == shells[0].path && r.failed == "" {
			base[r.bench] = r.median
		}
	}
	var notes []string
	for _, r := range rows {
		if r.median.wall == 0 {
			fmt.Printf("| %s | %s | - | - | - | - | - |\n", r.bench, r.shell.name)
		} else {
			fmt.Printf("| %s | %s | %s | %s | %s | %s | %s |\n", r.bench, r.shell.name,
				millis(r.median.wall), millis(r.median.user), millis(r.median.sys),
				peak(r.median.rss, r.median.floor), ratio(r.median.wall, base[r.bench].wall))
		}
		if r.failed != "" {
			notes = append(notes, fmt.Sprintf("- %s under %s: %s", r.bench, r.shell.name, r.failed))
		}
	}
	fmt.Println()
	fmt.Println("Wall time as a multiple of the time of bash:")
	fmt.Println()
	header, rule := "| Script |", "| --- |"
	for _, s := range shells {
		header += " " + s.name + " |"
		rule += " ---: |"
	}
	fmt.Println(header)
	fmt.Println(rule)
	var line string
	for i, r := range rows {
		if i == 0 || rows[i-1].bench != r.bench {
			if line != "" {
				fmt.Println(line)
			}
			line = "| " + r.bench + " |"
		}
		cell := ratio(r.median.wall, base[r.bench].wall)
		if r.failed != "" {
			cell += " *"
		}
		line += " " + cell + " |"
	}
	if line != "" {
		fmt.Println(line)
	}
	if len(notes) != 0 {
		fmt.Println()
		fmt.Println("\\* The answer differs from that of bash, or the run failed:")
		fmt.Println()
		for _, n := range notes {
			fmt.Println(n)
		}
	}
}

// peak returns the peak memory rss in MB, marked with <= when it is not
// more than floor, the memory of the helper.
func peak(rss, floor int64) string {
	s := fmt.Sprintf("%.1f", float64(rss)/(1<<20))
	if rss <= floor {
		s = "<= " + s
	}
	return s
}

// millis returns d in milliseconds, with one decimal under 100.
func millis(d time.Duration) string {
	ms := float64(d) / float64(time.Millisecond)
	if ms < 100 {
		return fmt.Sprintf("%.1f", ms)
	}
	return fmt.Sprintf("%.0f", ms)
}

// ratio returns t as a multiple of base, as 1.25, or "-" when either is
// not known.
func ratio(t, base time.Duration) string {
	if t == 0 || base == 0 {
		return "-"
	}
	return fmt.Sprintf("%.2f", float64(t)/float64(base))
}
