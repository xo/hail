//go:build !tinygo && !js && !wasip1

package rsync

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// optionLines holds command lines whose output, status and trees are the same
// as those of the reference. SRC is the source with a slash at its end, TOP is
// the source without one, and DST is the target.
var optionLines = []string{
	"-ai SRC DST",
	"-av SRC DST",
	"-avv SRC DST",
	"-aii SRC DST",
	"-r SRC DST",
	"-rlv TOP DST",
	"-dv SRC DST",
	"-v TOP DST",
	"-avn --delete SRC DST",
	"-aui SRC DST",
	"-aci SRC DST",
	"-aIi SRC DST",
	"-ai --size-only SRC DST",
	"-aHi --no-i-r SRC DST",
	"-aHXAi --no-i-r --delete SRC DST",
	"-aSi SRC DST",
	"-aRi TOP/a/b DST",
	"-aRi --no-implied-dirs TOP/a/b DST",
	"-aRi TOP/./a/b DST",
	"-ai TOP/a/two DST/new",
	"-ai TOP/nothing TOP/a DST",
	"-ai --mkpath SRC DST/x/y",
	"-ai SRC DST/x/y",
	"-ai --delete-before SRC DST",
	"-ai --delete-during SRC DST",
	"-ai --delete-delay SRC DST",
	"-ai --delete-after SRC DST",
	"-av --delete --max-delete=1 SRC DST",
	"-ai --exclude=two --delete SRC DST",
	"-ai --exclude=two --delete-excluded SRC DST",
	"-ai --include=*/ --include=two --exclude=* --prune-empty-dirs SRC DST",
	"-ai --filter=-_b/*** SRC DST",
	"-ai --filter=P_gone --delete SRC DST",
	"-ai --filter=H_two --delete SRC DST",
	"-aiF --delete SRC DST",
	"-aiFF --delete SRC DST",
	"-aiC --delete SRC DST",
	"-ai --exclude-from=list SRC DST",
	"-ai --files-from=list SRC DST",
	"-air --no-R --files-from=list SRC DST",
	"-ai --max-size=1k SRC DST",
	"-ai --min-size=1k SRC DST",
	"-ai --existing SRC DST",
	"-ai --ignore-existing SRC DST",
	"-aib --delete SRC DST",
	"-aib --suffix=.old SRC DST",
	"-ai --backup-dir=../bak --delete SRC DST",
	"-ai --inplace --no-W SRC DST",
	"-ai --append SRC DST",
	"-ai --append-verify SRC DST",
	"-ai --partial-dir=.pd SRC DST",
	"-ai --delay-updates SRC DST",
	"-ai --chmod=Dg-s,ugo=rwX,F600 SRC DST",
	"-riE --chmod=a+x SRC DST",
	"-aiO SRC DST",
	"-aiJ SRC DST",
	"-ai --remove-source-files SRC DST",
	"-a --stats --delete SRC DST",
	"-ah --stats SRC DST",
	"-az --no-W --stats SRC DST",
	"-ai --link-dest=../alt SRC DST/n",
	"-ai --copy-dest=../../alt SRC DST/n",
	"-ai --compare-dest=../../alt SRC DST/n",
	"-avL SRC DST",
	"-avk SRC DST",
	"-av --safe-links SRC DST",
	"-av --copy-unsafe-links SRC DST",
	"-a --out-format=%n|%f|%l|%b|%c|%o|%M|%B|%i|%L|%% SRC DST",
	"-a --out-format=%C|%n SRC DST",
	"-acI --cc=xxh64,md5 --out-format=%C|%n SRC DST",
	"-ac --protocol=29 --out-format=%C|%n SRC DST",
	"-a --protocol=29 --out-format=%C|%n SRC DST",
	"-aI --cc=xxh3 --out-format=%C|%n SRC DST",
	"-aI --cc=none --out-format=%C|%n SRC DST",
	"-aq SRC DST",
	"-a --info=name2,del,stats1 --delete SRC DST",
	"-ai --protocol=30 --delete SRC DST",
	"-aHi --protocol=29 --delete SRC DST",
	"-aiz --protocol=29 --no-W --append SRC DST",
	"-ai --protocol=29 -U SRC DST",
	"-ai --protocol=31 --stats SRC DST",
	"-ais SRC DST",
	"-a --list-only SRC DST",
	"-r SRC",
	"-ai --timeout=30 --bwlimit=100000 SRC DST",
	"-a --progress --no-W SRC DST",
}

// plot makes the trees of a command line.
func (l *lab) plot() {
	l.t.Helper()
	check := func(err error) {
		if err != nil {
			l.t.Helper()
			l.t.Fatal(err)
		}
	}
	old := time.Date(2020, 2, 3, 4, 5, 6, 123456789, time.UTC)
	older := old.AddDate(-1, 0, 0)
	for _, d := range []string{"src", "dst", "alt", "bak"} {
		check(os.RemoveAll(filepath.Join(l.dir, d)))
	}
	put := func(name, data string, mode os.FileMode, when time.Time) {
		p := filepath.Join(l.dir, name)
		check(os.MkdirAll(filepath.Dir(p), 0o755))
		check(os.WriteFile(p, []byte(data), 0o600))
		check(os.Chmod(p, mode))
		check(os.Chtimes(p, when, when))
	}
	var b strings.Builder
	for i := range 40000 {
		b.WriteByte("0123456789abcdef"[(i*i>>3^i*7)&15])
	}
	big := b.String()
	put("src/f1", "hello\n", 0o640, old)
	put("src/a/two", big, 0o644, old)
	put("src/a/b/three", "3\n", 0o755, old)
	put("src/a/b/x.o", "object\n", 0o644, old)
	put("src/a.z", "z\n", 0o644, old)
	put("src/none", "", 0o644, old)
	put("src/same", "same\n", 0o644, old)
	put("src/.rsync-filter", "- /a.z\n", 0o644, old)
	put("src/grown", "one\ntwo\n", 0o644, old)
	put("src/zeros", "a"+strings.Repeat("\x00", 200000)+"b", 0o644, old)
	put("dst/f1", "HELLO\n", 0o644, old.AddDate(1, 0, 0))
	put("dst/a/two", big[:9000]+"insert"+big[9100:], 0o644, older)
	put("dst/same", "same\n", 0o600, old)
	put("dst/gone", "x\n", 0o644, older)
	put("dst/old/deep/file", "x\n", 0o644, older)
	put("dst/grown", "one\n", 0o644, older)
	put("alt/f1", "hello\n", 0o640, old)
	put("alt/a/two", big, 0o600, old)
	put("alt/a.z", "other\n", 0o644, older)
	put("list", "a/two\na/b/\nf1\n", 0o644, old)
	check(os.Mkdir(filepath.Join(l.dir, "src/empty"), 0o755))
	if runtime.GOOS != "windows" {
		check(os.Symlink("f1", filepath.Join(l.dir, "src/link")))
		check(os.Symlink("a", filepath.Join(l.dir, "src/linkdir")))
		check(os.Symlink("../list", filepath.Join(l.dir, "src/outside")))
		check(os.Link(filepath.Join(l.dir, "src/same"), filepath.Join(l.dir, "src/a/twin")))
	}
	if setXattr(filepath.Join(l.dir, "src/f1"), "user.long", []byte(strings.Repeat("v", 100))) == nil {
		check(setXattr(filepath.Join(l.dir, "dst/same"), "user.old", []byte("v")))
	}
	for _, p := range []string{"src/a/b", "src/a", "src/empty", "src", "dst/a", "dst/old/deep", "dst/old", "dst", "alt/a", "alt"} {
		check(os.Chtimes(filepath.Join(l.dir, p), older, older))
	}
}

var numbers = []struct {
	re   *regexp.Regexp
	text string
}{
	{regexp.MustCompile(`sent [\d,.KMG]+ bytes +received [\d,.KMG]+ bytes +[\d,.KMG]+ bytes/sec`), "SENT"},
	{regexp.MustCompile(`speedup is [\d,.]+`), "SPEEDUP"},
	{regexp.MustCompile(` at \w+\.c\(\d+\)`), ""},
	{regexp.MustCompile(`\[(Receiver|generator|receiver|sender)(=\d[\w.-]*)?\]`), "[SIDE]"},
	{regexp.MustCompile(`(Total bytes sent|Total bytes received|File list size|File list generation time|File list transfer time):.*`), "$1"},
	{regexp.MustCompile(`[\d.,]+[KMG]?B/s +\d+:\d\d:\d\d`), "RATE"},
	{regexp.MustCompile(`Number of 4 KiB logical blocks touched.*\n`), ""},
	{regexp.MustCompile(`hash_hits=\d+`), "HITS"},
	{regexp.MustCompile(`rsync: \[SIDE\] (read|write) error: [^\n]*\n`), ""},
	// The time of a symbolic link, which is that of the run.
	{regexp.MustCompile(`\b(202[6-9]|20[3-9]\d)/\d\d/\d\d[ -]\d\d:\d\d:\d\d`), "NOW"},
	// The lines of --progress before the last one depend on the time.
	{regexp.MustCompile(`\r[^\r\n]*(\r)`), "$1"},
	{regexp.MustCompile(` +RATE`), " RATE"},
	{regexp.MustCompile(`opening connection using:.*`), "OPEN"},
}

// noName matches the names of deleted files. Before version 29, a server of the
// reference sends the line of -i without the name, and one of hail sends the
// name.
var noName = regexp.MustCompile(`(?m)^\*deleting  .*`)

// plain takes out of an output what changes from run to run.
func (l *lab) plain(a answer) string {
	text := strings.ReplaceAll(a.out+a.err, l.dir, "/T")
	for _, n := range numbers {
		text = n.re.ReplaceAllString(text, n.text)
	}
	return text
}

// line runs a line of optionLines with p.
func (l *lab) line(p pair, line string) answer {
	src, dst := "src", "dst"
	switch p.way {
	case "push":
		dst = "host:" + l.path("dst")
	case "pull":
		src = "host:" + l.path("src")
	}
	args := strings.Fields(line)
	for i, a := range args {
		args[i] = strings.NewReplacer("SRC", src+"/", "TOP", src, "DST", dst).Replace(a)
	}
	if p.way != "local" {
		args = append([]string{"-e", l.shell, "--rsync-path=" + filepath.ToSlash(p.other)}, args...)
	}
	return l.run(p.client, args...)
}

// TestOptions compares hail with the reference on command lines. The output
// is that of one version of the reference, so the test needs it.
func TestOptions(t *testing.T) { compareLines(t, optionLines) }

// notOld holds the lines of optionLines that TestOldOptions leaves out.
var notOld = []string{
	// TestRefused has these.
	"-aHXAi --no-i-r --delete SRC DST",
	"-ai --include=*/ --include=two --exclude=* --prune-empty-dirs SRC DST",
	"-aiF --delete SRC DST",
	"-aiFF --delete SRC DST",
	// The reference refuses its own rule or its own name in a local copy, and
	// hail copies.
	"-aiC --delete SRC DST",
	"-aRi --no-implied-dirs TOP/a/b DST",
	// The status of the reference in a local copy is that of the side that sees
	// the other one end.
	"-ai SRC DST/x/y",
	// The reference ends the line about the list later.
	"-av --copy-unsafe-links SRC DST",
	"-a --progress --no-W SRC DST",
}

// TestOldOptions does the same with the versions 27 and 28 of the protocol,
// which rsync before 2.6.4 and openrsync speak. The reference refuses some of
// the options there, and hail has to refuse them too.
func TestOldOptions(t *testing.T) {
	for _, version := range []string{"27", "28"} {
		t.Run(version, func(t *testing.T) {
			var lines []string
			for _, line := range optionLines {
				if !strings.Contains(line, "--protocol") && !slices.Contains(notOld, line) {
					lines = append(lines, "--protocol="+version+" "+line)
				}
			}
			compareLines(t, lines)
		})
	}
}

// compareLines runs each of the lines with every pair of programs.
func compareLines(t *testing.T, lines []string) {
	t.Helper()
	l := newLab(t)
	if l.reference == "" {
		t.Skip("the host has no rsync 3")
	}
	if a := l.run(l.reference, "--version"); !strings.HasPrefix(a.out, "rsync  version 3.5.") {
		t.Skipf("the output is that of rsync 3.5, and the host has %.40s", a.out)
	} else if strings.Contains(a.out, "file-flags") {
		t.Skip("the rsync of the host has the patch for the flags of files, which adds a column to -i")
	}
	for _, line := range lines {
		t.Run(strings.ReplaceAll(line, "/", "_"), func(t *testing.T) {
			t.Parallel()
			if (runtime.GOOS == "netbsd" || runtime.GOOS == "openbsd") && strings.HasPrefix(line, "-aHXA") {
				t.Skip("the system has no ACLs, and the two programs say so in other words")
			}
			l := newLab(t)
			type result struct {
				answer
				src, dst map[string]shot
			}
			look := func(p pair) result {
				l.plot()
				r := result{answer: l.line(p, line)}
				r.src = l.snapshot("src")
				if _, err := os.Stat(filepath.Join(l.dir, "dst")); err == nil {
					r.dst = l.snapshot("dst")
				}
				return r
			}
			recent := func(_ string, s *shot) {
				if time.Since(s.mtime) < 24*time.Hour {
					s.mtime = time.Time{}
				}
			}
			want := map[string]result{}
			for _, p := range l.pairs() {
				ref, ok := want[p.way]
				if !ok {
					ref = look(pair{way: p.way, client: l.reference, other: l.reference})
					want[p.way] = ref
				}
				got := look(p)
				if got.status != ref.status {
					t.Errorf("%s: the status is %d, and that of the reference is %d", p.name, got.status, ref.status)
				}
				g, w := l.plain(got.answer), l.plain(ref.answer)
				if strings.HasPrefix(line, "--protocol") && p.way == "push" {
					g, w = noName.ReplaceAllString(g, "*deleting"), noName.ReplaceAllString(w, "*deleting")
				}
				if sorted(g) != sorted(w) {
					t.Errorf("%s prints\n%s\nand the reference prints\n%s", p.name, g, w)
				}
				same(t, ref.src, got.src, recent)
				same(t, ref.dst, got.dst, recent)
				if t.Failed() {
					t.Fatalf("with %s", p.name)
				}
			}
		})
	}
}

// sorted returns the lines of text in order. The goroutines and the processes
// of the two sides do not always take turns in the same way.
func sorted(text string) string {
	lines := strings.Split(text, "\n")
	slices.Sort(lines)
	return strings.Join(lines, "\n")
}
