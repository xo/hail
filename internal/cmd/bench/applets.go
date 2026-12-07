//go:build unix

package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/xo/ox/otx"
)

// program is one build of an applet, or its reference.
type program struct {
	// kind is "Go", "TinyGo" or "GNU".
	kind string
	// path is the absolute path of the program.
	path string
}

// appletAnswer is what one run of an applet gave, to compare with the
// reference.
type appletAnswer struct {
	status int
	// digest is the SHA-256 of the standard output, after the compare mode
	// of the case, and of the work folder when the case reads it.
	digest string
	// size is the size of the standard output in bytes.
	size int64
	// stderr is the first line of the standard error, for a note.
	stderr string
	// err is set when the run did not end by itself.
	err error
}

// appletRow is the result of one case under its three programs.
type appletRow struct {
	c appletCase
	// medians holds the median usage of the Go build, the TinyGo build and
	// the reference, in that order. A zero usage has no result.
	medians [3]usage
	// notes holds what differs from the reference, or why a program gave
	// no result.
	notes []string
}

// runApplets runs the cases of the applets (--applets). It builds each
// applet that a case names with Go and with TinyGo, makes the inputs under
// the folder of --data, and measures each case under the two builds and
// under the reference.
func runApplets(ctx context.Context) error {
	data, err := filepath.Abs(otx.String(ctx, "data"))
	if err != nil {
		return fmt.Errorf("finding the data folder: %w", err)
	}
	cases := appletCases()
	if filter := otx.String(ctx, "run"); filter != "" {
		cases = slices.DeleteFunc(cases, func(c appletCase) bool {
			return !strings.Contains(c.id(), filter)
		})
	}
	if len(cases) == 0 {
		return errors.New("no case of an applet matches --run")
	}
	g := newGenerator(data, otx.Get[float64](ctx, "scale"))
	for _, c := range cases {
		for _, name := range c.inputs() {
			if err := g.ensure(name); err != nil {
				return err
			}
		}
	}
	tinygo := !otx.Get[bool](ctx, "no-tinygo")
	builds, err := buildApplets(cases, filepath.Join(data, "bin"), tinygo, otx.Get[bool](ctx, "reuse"))
	if err != nil {
		return err
	}
	runs := filepath.Join(data, "runs")
	if err := os.RemoveAll(runs); err != nil {
		return fmt.Errorf("removing %s: %w", runs, err)
	}
	if err := os.MkdirAll(runs, 0o755); err != nil {
		return fmt.Errorf("making %s: %w", runs, err)
	}
	defer os.RemoveAll(runs)
	count := max(1, otx.Get[int](ctx, "runs"))
	timeout := otx.Duration(ctx, "timeout")
	var rows []appletRow
	for _, c := range cases {
		fmt.Fprintf(os.Stderr, "%s\n", c.id())
		progs := [3]program{
			{kind: "Go", path: builds[c.applet][0]},
			{kind: "TinyGo", path: builds[c.applet][1]},
			{kind: "GNU", path: c.refPath()},
		}
		row := measureApplet(c, progs, g, runs, count, timeout)
		m := row.medians
		fmt.Fprintf(os.Stderr, "  Go %s, TinyGo %s, GNU %s ms\n", wallCell(m[0]), wallCell(m[1]), wallCell(m[2]))
		rows = append(rows, row)
	}
	printAppletHost(g, count)
	printAppletTables(rows)
	return nil
}

// buildApplets builds each applet that cases names into the folder dir,
// with Go and, when tinygo is set, with TinyGo, two builds at a time. With
// reuse, a TinyGo build that is in dir already is kept. It returns the
// paths of the two builds of each applet. A path is "" when the build is
// missing or failed. An applet whose Go build fails is not built with
// TinyGo.
func buildApplets(cases []appletCase, dir string, tinygo, reuse bool) (map[string][2]string, error) {
	for _, sub := range []string{"go", "tinygo"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			return nil, fmt.Errorf("making %s: %w", dir, err)
		}
	}
	var names []string
	for _, c := range cases {
		if !slices.Contains(names, c.applet) {
			names = append(names, c.applet)
		}
	}
	builds := make(map[string][2]string)
	for _, name := range names {
		out := filepath.Join(dir, "go", name)
		fmt.Fprintf(os.Stderr, "building %s with Go\n", name)
		b, err := exec.Command("go", "build", "-o", out, "./applets/cmd/"+name).CombinedOutput()
		if err != nil {
			fmt.Fprintf(os.Stderr, "skipping %s: %v\n%s", name, err, b)
			continue
		}
		builds[name] = [2]string{out, ""}
	}
	if !tinygo {
		return builds, nil
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 2)
	for _, name := range names {
		if builds[name][0] == "" {
			continue
		}
		out := filepath.Join(dir, "tinygo", name)
		if _, err := os.Stat(out); err == nil && reuse {
			b := builds[name]
			b[1] = out
			builds[name] = b
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			fmt.Fprintf(os.Stderr, "building %s with TinyGo\n", name)
			_ = os.Remove(out)
			b, err := exec.Command("tinygo", "build", "-stack-size=8MB", "-o", out, "./applets/cmd/"+name).CombinedOutput()
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				fmt.Fprintf(os.Stderr, "skipping the TinyGo build of %s: %v\n%s", name, err, b)
				return
			}
			bs := builds[name]
			bs[1] = out
			builds[name] = bs
		}()
	}
	wg.Wait()
	return builds, nil
}

// measureApplet runs the case c under each program: one run that is not
// counted and gives the answer, then count runs, which alternate between
// the programs. It compares the answer of each build with that of the
// reference.
func measureApplet(c appletCase, progs [3]program, g *generator, runs string, count int, timeout time.Duration) appletRow {
	row := appletRow{c: c}
	var answers [3]appletAnswer
	var broken [3]bool
	for i, p := range progs {
		if p.path == "" {
			broken[i] = true
			continue
		}
		_, answers[i] = runApplet(p, c, g, runs, timeout, true)
		if answers[i].err != nil {
			broken[i] = true
			row.notes = append(row.notes, fmt.Sprintf("%s: %v", p.kind, answers[i].err))
		}
	}
	ref := answers[2]
	for i := range 2 {
		a := answers[i]
		switch {
		case broken[i] || broken[2]:
		case a.status != ref.status:
			row.notes = append(row.notes, fmt.Sprintf("%s: exit status %d, GNU %d%s", progs[i].kind, a.status, ref.status, stderrNote(a)))
		case c.compare == compareSize:
			if ref.size > 0 {
				row.notes = append(row.notes, fmt.Sprintf("%s: output is %.3f of the size of GNU", progs[i].kind,
					float64(a.size)/float64(ref.size)))
			}
		case c.compare == compareNone:
		case a.digest != ref.digest:
			row.notes = append(row.notes, fmt.Sprintf("%s: output differs from GNU (%d bytes, GNU %d)%s",
				progs[i].kind, a.size, ref.size, stderrNote(a)))
		}
	}
	var samples [3][]usage
	for range count {
		for i, p := range progs {
			if broken[i] {
				continue
			}
			u, a := runApplet(p, c, g, runs, timeout, false)
			if a.err != nil {
				broken[i] = true
				row.notes = append(row.notes, fmt.Sprintf("%s: %v", p.kind, a.err))
				continue
			}
			samples[i] = append(samples[i], u)
		}
	}
	for i := range progs {
		var wall, user, sys []time.Duration
		var rss, floor []int64
		for _, u := range samples[i] {
			wall, user, sys = append(wall, u.wall), append(user, u.user), append(sys, u.sys)
			rss, floor = append(rss, u.rss), append(floor, u.floor)
		}
		row.medians[i] = usage{
			wall: median(wall), user: median(user), sys: median(sys),
			rss: median(rss), floor: median(floor),
		}
	}
	return row
}

// stderrNote returns the first line of the standard error of a, to add to
// a note, or "".
func stderrNote(a appletAnswer) string {
	if a.stderr == "" {
		return ""
	}
	return ": " + a.stderr
}

// runApplet runs the program p on the case c once, in a new work folder
// under runs, and returns its usage. With check, it also reads the output
// and returns the answer to compare.
func runApplet(p program, c appletCase, g *generator, runs string, timeout time.Duration, check bool) (usage, appletAnswer) {
	work, err := os.MkdirTemp(runs, "run-")
	if err != nil {
		return usage{}, appletAnswer{err: fmt.Errorf("making a folder: %w", err)}
	}
	defer os.RemoveAll(work)
	if c.copyIn != "" {
		out, err := exec.Command("cp", "-a", g.path(c.copyIn), work+"/").CombinedOutput()
		if err != nil {
			return usage{}, appletAnswer{err: fmt.Errorf("copying %s: %w: %s", c.copyIn, err, out)}
		}
	}
	args := c.args
	if p.kind == "GNU" && c.refArgs != nil {
		args = c.refArgs
	}
	cmd := exec.Command(p.path, expandArgs(args, g)...)
	cmd.Args[0] = c.applet
	if p.kind == "GNU" {
		cmd.Args[0] = filepath.Base(p.path)
	}
	cmd.Dir = work
	cmd.Env = append([]string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + work,
		"LC_ALL=C",
		"TZ=UTC",
		"TERM=dumb",
	}, c.env...)
	stdin, err := os.Open(os.DevNull)
	if c.stdin != "" {
		stdin, err = os.Open(g.path(c.stdin))
	}
	if err != nil {
		return usage{}, appletAnswer{err: fmt.Errorf("opening the input: %w", err)}
	}
	defer stdin.Close()
	outPath, errPath := work+".out", work+".err"
	defer os.Remove(outPath)
	defer os.Remove(errPath)
	stdout, err := os.Create(outPath)
	if err != nil {
		return usage{}, appletAnswer{err: fmt.Errorf("creating %s: %w", outPath, err)}
	}
	defer stdout.Close()
	stderr, err := os.Create(errPath)
	if err != nil {
		return usage{}, appletAnswer{err: fmt.Errorf("creating %s: %w", errPath, err)}
	}
	defer stderr.Close()
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
	u, a := wait(cmd, timeout, nil)
	ans := appletAnswer{status: a.status, err: a.err}
	if !check || ans.err != nil {
		return u, ans
	}
	ans.stderr = firstLine(errPath)
	ans.size, ans.digest, ans.err = digestOutput(outPath, c.compare)
	if ans.err == nil && c.tree {
		var d string
		d, ans.err = digestTree(work)
		ans.digest += " " + d
	}
	return u, ans
}

// placeholder matches {name} in an argument of a case.
var placeholder = regexp.MustCompile(`\{([a-z0-9.-]+)\}`)

// expandArgs returns args with each {name} replaced by the path of the
// input name.
func expandArgs(args []string, g *generator) []string {
	out := make([]string, len(args))
	for i, a := range args {
		out[i] = placeholder.ReplaceAllStringFunc(a, func(m string) string {
			return g.path(m[1 : len(m)-1])
		})
	}
	return out
}

// firstLine returns the first line of the file path, at most 200 bytes.
func firstLine(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	b := make([]byte, 200)
	n, _ := io.ReadFull(f, b)
	line, _, _ := bytes.Cut(b[:n], []byte("\n"))
	return string(line)
}

// digestOutput returns the size and the digest of the output in the file
// path. With compareSorted, the digest is of the sorted lines.
func digestOutput(path string, mode compareMode) (int64, string, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, "", fmt.Errorf("opening the output: %w", err)
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return 0, "", fmt.Errorf("reading the output: %w", err)
	}
	h := sha256.New()
	switch mode {
	case compareSize, compareNone:
		return fi.Size(), "", nil
	case compareSorted:
		if fi.Size() > 1<<30 {
			return fi.Size(), "", errors.New("the output is too large to sort")
		}
		data, err := io.ReadAll(f)
		if err != nil {
			return 0, "", fmt.Errorf("reading the output: %w", err)
		}
		lines := bytes.SplitAfter(data, []byte("\n"))
		slices.SortFunc(lines, bytes.Compare)
		for _, l := range lines {
			h.Write(l)
		}
	default:
		if _, err := io.Copy(h, bufio.NewReaderSize(f, 1<<20)); err != nil {
			return 0, "", fmt.Errorf("reading the output: %w", err)
		}
	}
	return fi.Size(), hex.EncodeToString(h.Sum(nil)), nil
}

// digestTree returns the digest of the folder dir: the name, the type,
// the permissions and the content of each file, in the order of their
// names. Times and owners do not count.
func digestTree(dir string) (string, error) {
	h := sha256.New()
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		fmt.Fprintf(h, "%s\x00%v\x00", rel, fi.Mode())
		switch {
		case fi.Mode().IsRegular():
			return hashFile(h, path)
		case fi.Mode()&fs.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			fmt.Fprintf(h, "%s\x00", target)
		}
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("reading the work folder: %w", err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// hashFile writes the content of the file path to h.
func hashFile(h hash.Hash, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(h, f)
	return err
}

// printAppletHost prints the host, the inputs and the number of runs.
func printAppletHost(g *generator, count int) {
	fmt.Printf("Host: %s, %d threads, %s\n\n", cpuName(), runtime.NumCPU(), time.Now().Format("2006-01-02"))
	fmt.Printf("Inputs in `%s`. Median of %d runs after one run that does not count.\n", g.dir, count)
	fmt.Println("Wall time in milliseconds, peak RSS in MB. A ratio is the wall time of a build")
	fmt.Println("divided by the wall time of the reference. A peak marked with <= is not more")
	fmt.Println("than the memory of the helper that started the program.")
	fmt.Println()
}

// printAppletTables prints a table of the rows of each family, and then
// the notes.
func printAppletTables(rows []appletRow) {
	var families []string
	for _, r := range rows {
		if !slices.Contains(families, r.c.family) {
			families = append(families, r.c.family)
		}
	}
	for _, fam := range families {
		fmt.Printf("## %s\n\n", fam)
		fmt.Println("| Applet | Case | Go | TinyGo | GNU | Go / GNU | TinyGo / GNU | Go RSS | TinyGo RSS | GNU RSS | Note |")
		fmt.Println("| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | --- |")
		for _, r := range rows {
			if r.c.family != fam {
				continue
			}
			cells := []string{r.c.applet, "`" + r.c.label + "`"}
			for _, m := range r.medians {
				cells = append(cells, wallCell(m))
			}
			ref := r.medians[2].wall
			cells = append(cells, ratio(r.medians[0].wall, ref), ratio(r.medians[1].wall, ref))
			for _, m := range r.medians {
				cells = append(cells, rssCell(m))
			}
			note := ""
			if len(r.notes) != 0 {
				note = "*"
			}
			cells = append(cells, note)
			fmt.Printf("| %s |\n", strings.Join(cells, " | "))
		}
		fmt.Println()
	}
	var notes []string
	for _, r := range rows {
		for _, n := range r.notes {
			notes = append(notes, fmt.Sprintf("- %s, %s", r.c.id(), n))
		}
	}
	if len(notes) != 0 {
		fmt.Println("\\* Notes: an answer that differs from that of GNU, a run that failed, or the")
		fmt.Println("size of a compressed output:")
		fmt.Println()
		for _, n := range notes {
			fmt.Println(n)
		}
	}
}

// wallCell returns the wall time of m, or "-" when it has none.
func wallCell(m usage) string {
	if m.wall == 0 {
		return "-"
	}
	return millis(m.wall)
}

// rssCell returns the peak memory of m, or "-" when it has none.
func rssCell(m usage) string {
	if m.wall == 0 {
		return "-"
	}
	return peak(m.rss, m.floor)
}
