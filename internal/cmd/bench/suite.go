//go:build unix

package main

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/xo/ox/otx"
)

// suite holds the scripts of --suite: short scripts in the style of real
// use, such as a configure script, a summary of a log and a test library.
// They run only builtins and programs that hail has as applets, so that
// each shell runs the same programs.
//
//go:embed testdata/suite/*.sh
var suite embed.FS

// legend is one shell of --suite and what it runs.
type legend struct {
	short, desc string
}

// runSuite runs each script of the suite under bash and under each other
// shell, compares the standard output, the standard error and the exit
// status with those of bash, and prints the time and the memory of each
// (--suite). It builds hail under the folder of --data, as --sizes does.
func runSuite(ctx context.Context, dir string) error {
	data, err := filepath.Abs(otx.String(ctx, "data"))
	if err != nil {
		return fmt.Errorf("finding the data folder: %w", err)
	}
	builds, err := buildHail(filepath.Join(data, "builds"), !otx.Get[bool](ctx, "no-tinygo"),
		!otx.Get[bool](ctx, "no-upx"), otx.Get[bool](ctx, "reuse"))
	if err != nil {
		return err
	}
	shells, legends, err := suiteShells(ctx, builds)
	if err != nil {
		return err
	}
	scripts := filepath.Join(dir, "suite")
	names, err := writeSuite(scripts)
	if err != nil {
		return err
	}
	if filter := otx.String(ctx, "run"); filter != "" {
		names = slices.DeleteFunc(names, func(n string) bool { return !strings.Contains(n, filter) })
	}
	if len(names) == 0 {
		return errors.New("no script of the suite matches --run")
	}
	runs := max(1, otx.Get[int](ctx, "runs"))
	timeout := otx.Duration(ctx, "timeout")
	var rows []row
	for _, name := range names {
		fmt.Fprintf(os.Stderr, "%s\n", name)
		b := benchmark{name: name, args: []string{filepath.Join(scripts, name+".sh")}}
		rows = append(rows, measure(b, shells, runs, timeout, dir, true)...)
	}
	printSuiteHost(legends, runs)
	printSuite(rows, shells, names)
	return nil
}

// suiteShells returns the shells of the suite, bash first, and a line of
// the legend for each.
func suiteShells(ctx context.Context, builds []hailBuild) ([]shell, []legend, error) {
	bash := lookPath(otx.String(ctx, "bash"))
	if bash == "" {
		return nil, nil, errors.New("finding bash: name it with --bash")
	}
	shells := []shell{{name: "bash", path: bash}}
	legends := []legend{{"bash", "`" + bash + "`, with the programs of the host"}}
	brush := otx.String(ctx, "brush")
	if brush == "" {
		brush = os.Getenv("HAIL_BENCH_BRUSH")
	}
	if p := lookPath(brush); p != "" {
		shells = append(shells, shell{name: "brush", path: p})
		legends = append(legends, legend{"brush", "brush, with the programs of the host"})
	}
	if p := lookPath(otx.String(ctx, "brush-coreutils")); p != "" {
		shells = append(shells, shell{name: "brush+uu", path: p})
		legends = append(legends, legend{"brush+uu", "brush with its bundled uutils, and the programs of the host that uutils lacks"})
	}
	for _, b := range builds {
		s := shell{name: b.short(), path: b.path}
		desc := "hail, " + b.name + ", with the programs of the host"
		if b.applets {
			s.pathDir = b.links
			desc = "hail, " + b.name + ", which runs its applets in its own process"
		}
		shells = append(shells, s)
		legends = append(legends, legend{s.name, desc})
	}
	for _, v := range otx.Slice[string](ctx, "shell") {
		name, path, ok := strings.Cut(v, "=")
		if !ok {
			return nil, nil, fmt.Errorf("reading --shell %q: want name=path", v)
		}
		p := lookPath(path)
		if p == "" {
			return nil, nil, fmt.Errorf("finding %s", path)
		}
		shells = append(shells, shell{name: name, path: p})
		legends = append(legends, legend{name, "`" + p + "`, with the programs of the host"})
	}
	return shells, legends, nil
}

// writeSuite writes the scripts of the suite to the folder dir, and
// returns their names without .sh, in order.
func writeSuite(dir string) ([]string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("making %s: %w", dir, err)
	}
	entries, err := suite.ReadDir("testdata/suite")
	if err != nil {
		return nil, fmt.Errorf("reading the suite: %w", err)
	}
	var names []string
	for _, e := range entries {
		data, err := suite.ReadFile("testdata/suite/" + e.Name())
		if err != nil {
			return nil, fmt.Errorf("reading %s: %w", e.Name(), err)
		}
		if err := os.WriteFile(filepath.Join(dir, e.Name()), data, 0o644); err != nil {
			return nil, fmt.Errorf("writing %s: %w", e.Name(), err)
		}
		names = append(names, strings.TrimSuffix(e.Name(), ".sh"))
	}
	slices.Sort(names)
	return names, nil
}

// compareAnswers returns "" when got is the answer want, or what differs:
// the exit status, and the first line of the standard output and of the
// standard error that differs.
func compareAnswers(want, got answer) string {
	var notes []string
	if got.status != want.status {
		notes = append(notes, fmt.Sprintf("exit status %d, bash %d", got.status, want.status))
	}
	if d := firstDiff(want.stdout, got.stdout); d != "" {
		notes = append(notes, "stdout "+d)
	}
	if d := firstDiff(want.stderr, got.stderr); d != "" {
		notes = append(notes, "stderr "+d)
	}
	return strings.Join(notes, "; ")
}

// firstDiff returns "" when a and b are equal, or the number of the first
// line that differs, with that line from each.
func firstDiff(a, b []byte) string {
	if bytes.Equal(a, b) {
		return ""
	}
	al, bl := lines(a), lines(b)
	for i := range max(len(al), len(bl)) {
		var x, y []byte
		if i < len(al) {
			x = al[i]
		}
		if i < len(bl) {
			y = bl[i]
		}
		if !bytes.Equal(x, y) {
			return fmt.Sprintf("line %d: bash %s, got %s", i+1, quoteLine(x), quoteLine(y))
		}
	}
	return ""
}

// lines returns the lines of b, each with its newline, if it has one.
func lines(b []byte) [][]byte {
	l := bytes.SplitAfter(b, []byte("\n"))
	if len(l[len(l)-1]) == 0 {
		l = l[:len(l)-1]
	}
	return l
}

// quoteLine returns a line for a note: quoted, cut to 100 bytes, or "end"
// when there is none.
func quoteLine(b []byte) string {
	if b == nil {
		return "end"
	}
	return fmt.Sprintf("%q", truncate(string(b), 100))
}

// printSuiteHost prints the host, the shells and how the runs count.
func printSuiteHost(legends []legend, runs int) {
	fmt.Printf("Host: %s, %d threads, %s\n\n", cpuName(), runtime.NumCPU(), time.Now().Format("2006-01-02"))
	fmt.Println("| Shell | What it runs |")
	fmt.Println("| --- | --- |")
	for _, l := range legends {
		fmt.Printf("| %s | %s |\n", l.short, l.desc)
	}
	fmt.Println()
	fmt.Printf("Each script ran once to check its answer, then %d times that count. The time\n", runs)
	fmt.Println("is the median wall time. The first table gives the time of bash in milliseconds,")
	fmt.Println("and the time of each other shell as a multiple of it.")
	fmt.Println()
}

// printSuite prints the times, the peak memory and the passes and fails of
// the rows, one column for each shell.
func printSuite(rows []row, shells []shell, names []string) {
	cell := make(map[string]map[string]row)
	for _, r := range rows {
		if cell[r.bench] == nil {
			cell[r.bench] = make(map[string]row)
		}
		cell[r.bench][r.shell.name] = r
	}
	header := func(first string) {
		h, rule := "| "+first+" |", "| --- |"
		for _, s := range shells {
			h += " " + s.name + " |"
			rule += " ---: |"
		}
		fmt.Println(h)
		fmt.Println(rule)
	}

	header("Script")
	sums := make(map[string]time.Duration)
	logs := make(map[string]float64)
	counted := make(map[string]int)
	for _, n := range names {
		base := cell[n]["bash"].median.wall
		line := "| " + n + " |"
		for i, s := range shells {
			r := cell[n][s.name]
			sums[s.name] += r.median.wall
			if i == 0 {
				line += " " + wallCell(r.median) + " |"
				continue
			}
			c := ratio(r.median.wall, base)
			if r.median.wall != 0 && base != 0 {
				logs[s.name] += math.Log(float64(r.median.wall) / float64(base))
				counted[s.name]++
			}
			if r.failed != "" {
				c += " *"
			}
			line += " " + c + " |"
		}
		fmt.Println(line)
	}
	line := "| Sum, ms |"
	for _, s := range shells {
		line += " " + millis(sums[s.name]) + " |"
	}
	fmt.Println(line)
	line = "| Geometric mean |"
	for i, s := range shells {
		if i == 0 || counted[s.name] == 0 {
			line += " 1.00 |"
			continue
		}
		line += fmt.Sprintf(" %.2f |", math.Exp(logs[s.name]/float64(counted[s.name])))
	}
	fmt.Println(line)
	fmt.Println()
	fmt.Println("\\* The answer differs from that of bash.")
	fmt.Println()

	fmt.Println("The peak RSS of each run, in MB. A peak marked with <= is not more than the memory")
	fmt.Println("of the helper that started the shell.")
	fmt.Println()
	header("Script")
	for _, n := range names {
		line := "| " + n + " |"
		for _, s := range shells {
			line += " " + rssCell(cell[n][s.name].median) + " |"
		}
		fmt.Println(line)
	}
	fmt.Println()

	fmt.Println("The answer of each shell against that of bash: the standard output, the standard")
	fmt.Println("error and the exit status.")
	fmt.Println()
	header("Script")
	passes := make(map[string]int)
	for _, n := range names {
		line := "| " + n + " |"
		for i, s := range shells {
			r, ok := cell[n][s.name]
			switch {
			case i == 0:
				line += " oracle |"
			case !ok:
				line += " - |"
			case r.failed == "":
				passes[s.name]++
				line += " pass |"
			default:
				line += " fail |"
			}
		}
		fmt.Println(line)
	}
	line = "| Passes |"
	for i, s := range shells {
		if i == 0 {
			line += fmt.Sprintf(" %d |", len(names))
			continue
		}
		line += fmt.Sprintf(" %d |", passes[s.name])
	}
	fmt.Println(line)
	fmt.Println()
	fmt.Println("What differs, with the first line that differs:")
	fmt.Println()
	for _, n := range names {
		for _, s := range shells[1:] {
			if r := cell[n][s.name]; r.failed != "" {
				fmt.Printf("- %s under %s: %s\n", n, s.name, r.failed)
			}
		}
	}
}
