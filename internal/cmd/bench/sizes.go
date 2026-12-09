//go:build unix

package main

import (
	"bytes"
	"context"
	"debug/elf"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/goccy/go-yaml"
	"github.com/xo/ox/otx"
)

// startRuns is how many runs give the median start time of a program,
// with --sizes.
const startRuns = 21

// libDirs are the folders where the dynamic linker of Linux looks for a
// shared library when the program names no other.
var libDirs = []string{"/usr/lib", "/usr/lib64", "/lib", "/lib64", "/usr/lib/x86_64-linux-gnu", "/lib/x86_64-linux-gnu"}

// sizeRow is one row of the table of sizes. A size of 0 is not measured.
type sizeRow struct {
	what  string
	files int
	// size is the sum of the files as they are, and stripped the sum
	// without their symbols.
	size, stripped int64
	// best and lzma are the sizes after upx --best and upx --lzma.
	best, lzma int64
}

// fileSet is a set of files, each counted once by its device and inode.
type fileSet struct {
	paths []string
	seen  map[[2]uint64]bool
}

// add adds the file at path, after links, and reports whether it was new.
func (s *fileSet) add(path string) bool {
	var st syscall.Stat_t
	if err := syscall.Stat(path, &st); err != nil {
		return false
	}
	if s.seen == nil {
		s.seen = make(map[[2]uint64]bool)
	}
	key := [2]uint64{uint64(st.Dev), uint64(st.Ino)}
	if s.seen[key] {
		return false
	}
	s.seen[key] = true
	s.paths = append(s.paths, path)
	return true
}

// runSizes measures the size of bash and the references of the applets,
// of brush and uutils, of the builds of hail with and without upx, and of
// the standalone applets (--sizes). It builds hail and the standalone
// applets under the folder of --data. It then checks that each build of
// hail runs, and measures the time that each program takes to start.
func runSizes(ctx context.Context, dir string) error {
	data, err := filepath.Abs(otx.String(ctx, "data"))
	if err != nil {
		return fmt.Errorf("finding the data folder: %w", err)
	}
	tinygo, reuse := !otx.Get[bool](ctx, "no-tinygo"), otx.Get[bool](ctx, "reuse")
	builds, err := buildHail(filepath.Join(data, "builds"), tinygo, true, reuse)
	if err != nil {
		return err
	}
	standalone := map[string]string{"Go": filepath.Join(data, "builds", "applets-go")}
	if err := buildStandalone("go", standalone["Go"], reuse); err != nil {
		return err
	}
	if tinygo {
		standalone["TinyGo"] = filepath.Join(data, "builds", "applets-tinygo")
		if err := buildStandalone("tinygo", standalone["TinyGo"], reuse); err != nil {
			return err
		}
	}
	tmp := filepath.Join(dir, "strip")
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		return fmt.Errorf("making %s: %w", tmp, err)
	}
	names, err := manifestApplets()
	if err != nil {
		return err
	}
	refs, missing := referencePaths(names)
	var rows []sizeRow
	var libRows []libRow

	bash := lookPath(otx.String(ctx, "bash"))
	if bash != "" {
		rows = append(rows, measureFiles("bash", []string{bash}, tmp))
		libs := sharedLibs([]string{bash})
		rows = append(rows, measureFiles("the shared libraries of bash", libs, tmp))
	}
	var set fileSet
	for _, name := range names {
		if p := refs[name]; p != "" {
			set.add(p)
		}
	}
	rows = append(rows, measureFiles(fmt.Sprintf("the references of %d applets", len(names)-len(missing)), set.paths, tmp))
	libs := sharedLibs(set.paths)
	rows = append(rows, measureFiles("the shared libraries of the references", libs, tmp))
	var all fileSet
	for _, p := range set.paths {
		all.add(p)
	}
	if bash != "" {
		all.add(bash)
		for _, l := range sharedLibs([]string{bash}) {
			all.add(l)
		}
	}
	for _, l := range libs {
		all.add(l)
	}
	rows = append(rows, measureFiles("bash, the references and their libraries", all.paths, tmp))
	libRows = libraryRows(set.paths, bash)

	for _, p := range []struct{ what, flag string }{
		{"brush", "brush"},
		{"brush with uutils", "brush-coreutils"},
		{"uutils, one program for every tool", "uutils"},
	} {
		if path := lookPath(otx.String(ctx, p.flag)); path != "" {
			rows = append(rows, measureFiles(p.what, []string{path}, tmp))
		}
	}
	var uuSep []string
	if d := otx.String(ctx, "uutils-dir"); d != "" {
		uuSep = programs(d)
		rows = append(rows, measureFiles("uutils, one program for each tool", uuSep, tmp))
	}
	for _, b := range builds {
		if b.packer != "" {
			continue
		}
		r := measureFiles("hail, "+b.name, []string{b.path}, tmp)
		for _, p := range builds {
			if p.packer != "" && p.compiler == b.compiler && p.applets == b.applets {
				if fi, err := os.Stat(p.path); err == nil {
					if p.packer == "--best" {
						r.best = fi.Size()
					} else {
						r.lzma = fi.Size()
					}
				}
			}
		}
		rows = append(rows, r)
	}
	perApplet := make(map[string]map[string]sizeRow)
	for _, compiler := range []string{"Go", "TinyGo"} {
		d, ok := standalone[compiler]
		if !ok {
			continue
		}
		progs := programs(d)
		rows = append(rows, measureFiles(fmt.Sprintf("the standalone applets, %s", compiler), progs, tmp))
		for _, p := range progs {
			name := filepath.Base(p)
			if perApplet[name] == nil {
				perApplet[name] = make(map[string]sizeRow)
			}
			perApplet[name][compiler] = measureFiles(name, []string{p}, tmp)
		}
	}

	printSizesHost()
	printSizeTable(rows)
	if len(missing) != 0 {
		fmt.Printf("The host lacks the reference of %d applets: %s.\n\n", len(missing), strings.Join(missing, ", "))
	}
	printLibraries(libRows)
	starts := measureStarts(ctx, builds, standalone, uuSep, dir)
	printStarts(starts)
	printPerApplet(perApplet, refs, tmp)
	return nil
}

// lookPath returns the absolute path of the program name, or "" when name
// is "" or not found.
func lookPath(name string) string {
	if name == "" {
		return ""
	}
	p, err := exec.LookPath(name)
	if err != nil {
		fmt.Fprintf(os.Stderr, "skipping %s: %v\n", name, err)
		return ""
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return ""
	}
	return abs
}

// manifestApplets returns the names of the applets that are written: the
// rows of applets/manifest.yaml that name a package.
func manifestApplets() ([]string, error) {
	buf, err := os.ReadFile(filepath.Join("applets", "manifest.yaml"))
	if err != nil {
		return nil, fmt.Errorf("reading the manifest from the root of the repository: %w", err)
	}
	var m struct {
		Applets []struct {
			Name    string `yaml:"name"`
			Package string `yaml:"package"`
		} `yaml:"applets"`
	}
	if err := yaml.Unmarshal(buf, &m); err != nil {
		return nil, fmt.Errorf("reading the manifest: %w", err)
	}
	var names []string
	for _, r := range m.Applets {
		if r.Package != "" {
			names = append(names, r.Name)
		}
	}
	return names, nil
}

// referencePaths returns the path of the reference of each applet of
// names, as --applets finds it, and the names that have none on the host.
func referencePaths(names []string) (map[string]string, []string) {
	paths := make(map[string]string)
	var missing []string
	for _, name := range names {
		p := appletCase{applet: name}.refPath()
		if p == "" {
			missing = append(missing, name)
			continue
		}
		paths[name] = p
	}
	return paths, missing
}

// programs returns the executable files of the folder dir, without links,
// in the order of their names.
func programs(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "skipping %s: %v\n", dir, err)
		return nil
	}
	var paths []string
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		fi, err := e.Info()
		if err != nil || fi.Mode()&0o111 == 0 {
			continue
		}
		paths = append(paths, filepath.Join(dir, e.Name()))
	}
	return paths
}

// measureFiles returns the row what for the files paths: their number,
// their size, and their size without symbols, from a copy in the folder
// tmp.
func measureFiles(what string, paths []string, tmp string) sizeRow {
	r := sizeRow{what: what}
	out := filepath.Join(tmp, "copy")
	for _, p := range paths {
		fi, err := os.Stat(p)
		if err != nil {
			continue
		}
		r.files++
		r.size += fi.Size()
		_ = os.Remove(out)
		if err := strip(p, out); err != nil {
			r.stripped += fi.Size()
			continue
		}
		if si, err := os.Stat(out); err == nil {
			r.stripped += si.Size()
		}
	}
	return r
}

// sharedLibs returns the shared libraries that the programs paths load,
// and the libraries that those load, each once. It reads the names that
// each ELF file needs and its interpreter, and looks for each name in
// libDirs. A program that is not ELF, such as a script, needs none.
func sharedLibs(paths []string) []string {
	var set fileSet
	queue := slices.Clone(paths)
	done := make(map[string]bool)
	for len(queue) > 0 {
		p := queue[0]
		queue = queue[1:]
		if done[p] {
			continue
		}
		done[p] = true
		for _, lib := range needed(p) {
			if set.add(lib) {
				queue = append(queue, lib)
			}
		}
	}
	slices.Sort(set.paths)
	return set.paths
}

// needed returns the paths of the shared libraries and the interpreter
// that the ELF file path names.
func needed(path string) []string {
	f, err := elf.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []string
	for _, p := range f.Progs {
		if p.Type != elf.PT_INTERP {
			continue
		}
		b := make([]byte, p.Filesz)
		if _, err := p.ReadAt(b, 0); err == nil {
			if interp := string(bytes.TrimRight(b, "\x00")); interp != "" {
				out = append(out, resolve(interp))
			}
		}
	}
	names, _ := f.ImportedLibraries()
	for _, name := range names {
		for _, d := range libDirs {
			p := filepath.Join(d, name)
			if _, err := os.Stat(p); err == nil {
				out = append(out, resolve(p))
				break
			}
		}
	}
	return out
}

// resolve returns path after its links, or path when that fails.
func resolve(path string) string {
	if p, err := filepath.EvalSymlinks(path); err == nil {
		return p
	}
	return path
}

// libRow is one shared library, and how many of the programs use it.
type libRow struct {
	path  string
	size  int64
	users int
	bash  bool
}

// libraryRows returns a row for each shared library of bash and of the
// programs refs, with the number of the programs of refs that use it.
func libraryRows(refs []string, bash string) []libRow {
	users := make(map[string]int)
	for _, p := range refs {
		for _, l := range sharedLibs([]string{p}) {
			users[l]++
		}
	}
	bashLibs := make(map[string]bool)
	if bash != "" {
		for _, l := range sharedLibs([]string{bash}) {
			bashLibs[l] = true
			if _, ok := users[l]; !ok {
				users[l] = 0
			}
		}
	}
	var rows []libRow
	for l, n := range users {
		r := libRow{path: l, users: n, bash: bashLibs[l]}
		if fi, err := os.Stat(l); err == nil {
			r.size = fi.Size()
		}
		rows = append(rows, r)
	}
	slices.SortFunc(rows, func(a, b libRow) int { return strings.Compare(a.path, b.path) })
	return rows
}

// megabytes returns n bytes in MB of 10^6 bytes, with two decimals, or
// "-" for 0.
func megabytes(n int64) string {
	if n == 0 {
		return "-"
	}
	return fmt.Sprintf("%.2f", float64(n)/1e6)
}

// printSizesHost prints the host and the versions of the compilers.
func printSizesHost() {
	fmt.Printf("Host: %s, %d threads, %s/%s, %s\n\n", cpuName(), runtime.NumCPU(), runtime.GOOS, runtime.GOARCH,
		time.Now().Format("2006-01-02"))
	for _, args := range [][]string{{"go", "version"}, {"tinygo", "version"}, {"upx", "--version"}} {
		out, err := exec.Command(args[0], args[1:]...).Output()
		if err != nil {
			continue
		}
		line, _, _ := strings.Cut(string(out), "\n")
		fmt.Printf("- %s\n", line)
	}
	fmt.Println()
}

// printSizeTable prints the table of sizes.
func printSizeTable(rows []sizeRow) {
	fmt.Println("Sizes in MB of 10^6 bytes. Without symbols is the size after strip of binutils.")
	fmt.Println("upx packs the build without symbols.")
	fmt.Println()
	fmt.Println("| What | Files | Size | Without symbols | upx --best | upx --lzma |")
	fmt.Println("| --- | ---: | ---: | ---: | ---: | ---: |")
	for _, r := range rows {
		fmt.Printf("| %s | %d | %s | %s | %s | %s |\n", r.what, r.files, megabytes(r.size), megabytes(r.stripped),
			megabytes(r.best), megabytes(r.lzma))
	}
	fmt.Println()
}

// printLibraries prints each shared library, its size and its users.
func printLibraries(rows []libRow) {
	fmt.Println("The shared libraries of bash and of the references, with the number of references")
	fmt.Println("that load each one:")
	fmt.Println()
	fmt.Println("| Library | Size | References | bash |")
	fmt.Println("| --- | ---: | ---: | --- |")
	for _, r := range rows {
		b := ""
		if r.bash {
			b = "yes"
		}
		fmt.Printf("| `%s` | %s | %d | %s |\n", r.path, megabytes(r.size), r.users, b)
	}
	fmt.Println()
}

// startRow is the start of one program: its median usage, and whether its
// answer was the one that the check wants.
type startRow struct {
	what   string
	median usage
	// check is "ok", or what went wrong.
	check string
}

// measureStarts runs each program of the table of start times startRuns
// times, after a run that checks its answer, and returns the rows.
func measureStarts(ctx context.Context, builds []hailBuild, standalone map[string]string, uuSep []string, dir string) []startRow {
	type probe struct {
		what string
		sh   shell
		args []string
		want string
	}
	var probes []probe
	add := func(what, path, argv0 string, args []string, want string) {
		if path != "" {
			probes = append(probes, probe{what, shell{name: what, path: path, argv0: argv0}, args, want})
		}
	}
	echo := []string{"-c", "echo ok"}
	add("bash -c 'echo ok'", lookPath(otx.String(ctx, "bash")), "", echo, "ok\n")
	add("brush -c 'echo ok'", lookPath(otx.String(ctx, "brush")), "", echo, "ok\n")
	add("brush with uutils -c 'echo ok'", lookPath(otx.String(ctx, "brush-coreutils")), "", echo, "ok\n")
	for _, b := range builds {
		add("hail, "+b.name+" -c 'echo ok'", b.path, "", echo, "ok\n")
	}
	pipe := []string{"-c", "printf 'b\\na\\n' | sort | tr a-z A-Z"}
	for _, b := range builds {
		if b.applets {
			p := probe{"hail, " + b.name + ", sort and tr in the shell", shell{path: b.path, pathDir: b.links}, pipe, "A\nB\n"}
			probes = append(probes, p)
		}
	}
	add("true, GNU", appletCase{applet: "true"}.refPath(), "", nil, "")
	for _, p := range uuSep {
		if filepath.Base(p) == "true" {
			add("true, uutils", p, "", nil, "")
		}
	}
	add("true, brush with uutils", lookPath(otx.String(ctx, "brush-coreutils")), "brush", []string{"--invoke-bundled", "true"}, "")
	for _, compiler := range []string{"Go", "TinyGo"} {
		if d, ok := standalone[compiler]; ok {
			add("true, standalone "+compiler, filepath.Join(d, "true"), "", nil, "")
		}
	}
	for _, b := range builds {
		if b.applets {
			add("true, a link to hail, "+b.name, b.path, "true", nil, "")
		}
	}
	var rows []startRow
	for _, p := range probes {
		fmt.Fprintf(os.Stderr, "start: %s\n", p.what)
		row := startRow{what: p.what, check: "ok"}
		_, a := runOnce(p.sh, p.args, dir, 30*time.Second)
		switch {
		case a.err != nil:
			row.check = a.err.Error()
		case a.status != 0:
			row.check = fmt.Sprintf("exit status %d: %s", a.status, firstLineOf(a.stderr))
		case string(a.stdout) != p.want:
			row.check = fmt.Sprintf("output %q", truncate(string(a.stdout), 40))
		}
		var wall, user, sys []time.Duration
		var rss, floor []int64
		for range startRuns {
			u, a := runOnce(p.sh, p.args, dir, 30*time.Second)
			if a.err != nil {
				break
			}
			wall, user, sys = append(wall, u.wall), append(user, u.user), append(sys, u.sys)
			rss, floor = append(rss, u.rss), append(floor, u.floor)
		}
		row.median = usage{wall: median(wall), user: median(user), sys: median(sys), rss: median(rss), floor: median(floor)}
		rows = append(rows, row)
	}
	return rows
}

// printStarts prints the start times and the checks.
func printStarts(rows []startRow) {
	fmt.Printf("The time to start, run and end, as the median of %d runs, in milliseconds, and the\n", startRuns)
	fmt.Println("peak RSS in MB. Check is ok when the program gave the answer that it should.")
	fmt.Println()
	fmt.Println("| Program | Wall | User | System | Peak RSS | Check |")
	fmt.Println("| --- | ---: | ---: | ---: | ---: | --- |")
	for _, r := range rows {
		fmt.Printf("| %s | %s | %s | %s | %s | %s |\n", r.what, wallCell(r.median), millis(r.median.user), millis(r.median.sys),
			rssCell(r.median), r.check)
	}
	fmt.Println()
}

// printPerApplet prints the size of each standalone applet under Go and
// TinyGo, with and without symbols, beside the size of its reference.
func printPerApplet(per map[string]map[string]sizeRow, refs map[string]string, tmp string) {
	names := make([]string, 0, len(per))
	for name := range per {
		names = append(names, name)
	}
	slices.Sort(names)
	fmt.Println("Each standalone applet, in MB:")
	fmt.Println()
	fmt.Println("| Applet | Go | Go without symbols | TinyGo | TinyGo without symbols | Reference | Reference size |")
	fmt.Println("| --- | ---: | ---: | ---: | ---: | --- | ---: |")
	for _, name := range names {
		g, t := per[name]["Go"], per[name]["TinyGo"]
		ref, refSize := "-", "-"
		if p := refs[name]; p != "" {
			ref = "`" + p + "`"
			refSize = megabytes(measureFiles(name, []string{p}, tmp).size)
		}
		fmt.Printf("| %s | %s | %s | %s | %s | %s | %s |\n", name, megabytes(g.size), megabytes(g.stripped),
			megabytes(t.size), megabytes(t.stripped), ref, refSize)
	}
	fmt.Println()
}

// firstLineOf returns the first line of b, at most 80 bytes.
func firstLineOf(b []byte) string {
	line, _, _ := bytes.Cut(b, []byte("\n"))
	return truncate(string(line), 80)
}

// truncate returns s cut to at most n bytes, with "..." when it was cut.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
