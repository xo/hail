//go:build !tinygo && !js && !wasip1

package rsync

import (
	goflag "flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/vfs"
)

// trees is the number of random trees for each way to copy.
var trees = goflag.Int("trees", 3, "the number of random trees of TestTrees")

// optionSets holds options that keep a tree whole.
var optionSets = [][]string{
	{}, {"-z"}, {"-z", "--compress-choice=zlib"}, {"-z", "--compress-choice=zlibx"}, {"-z", "--compress-choice=lz4"},
	{"-z", "--compress-choice=zstd"}, {"-W"}, {"--no-whole-file"}, {"--no-whole-file", "-B", "700"}, {"-c"}, {"-S"},
	{"--inplace"}, {"--inplace", "--no-whole-file"}, {"--partial-dir=.part"}, {"--delay-updates"}, {"--no-inc-recursive"},
	{"--protocol=29"}, {"--protocol=29", "-c", "-z"}, {"--protocol=29", "--no-whole-file"}, {"--protocol=30"}, {"--protocol=31"}, {"--protocol=30", "-z", "--no-whole-file"}, {"--checksum-choice=md4"},
	{"--checksum-choice=md5"}, {"--checksum-choice=sha1"}, {"--checksum-choice=xxh64"}, {"--checksum-choice=xxh3"},
	{"--checksum-choice=xxh128", "--no-whole-file"}, {"-s"}, {"--numeric-ids"}, {"-I"}, {"-vv"}, {"-ii", "--stats"},
	{"--checksum-seed=7", "--no-whole-file"}, {"--bwlimit=900000"}, {"--timeout=60"}, {"--delete-before"}, {"--delete-after"},
	{"--delete-delay"}, {"--no-whole-file", "--compress-choice=zlib", "-z", "-B", "701"},
}

// oldSets holds options for the versions 27 and 28 of the protocol.
var oldSets = func() [][]string {
	var out [][]string
	for _, version := range []string{"--protocol=27", "--protocol=28"} {
		for _, set := range [][]string{
			{}, {"-c"}, {"-z"}, {"-z", "--compress-choice=zstd"}, {"--no-whole-file"}, {"--no-whole-file", "-B", "700", "-z"}, {"-c", "-z", "--no-whole-file"},
			{"--inplace"}, {"--inplace", "--no-whole-file"}, {"--partial-dir=.part"}, {"--delay-updates"}, {"-S"}, {"-s"}, {"--numeric-ids"}, {"-I"},
			{"-vv"}, {"-ii", "--stats"}, {"--checksum-choice=md5"}, {"--checksum-choice=xxh64", "-c"}, {"--checksum-seed=7", "--no-whole-file"},
			{"--timeout=60"}, {"--delete-during"}, {"--delete-after"}, {"--delete-delay"},
		} {
			out = append(out, append([]string{version}, set...))
		}
	}
	return out
}()

// TestTrees copies random trees that change, in every pair of programs, and
// compares the copy with the source.
func TestTrees(t *testing.T) { allTrees(t, optionSets) }

// TestOldTrees does the same with the versions 27 and 28 of the protocol.
func TestOldTrees(t *testing.T) { allTrees(t, oldSets) }

func allTrees(t *testing.T, sets [][]string) {
	t.Helper()
	l := newLab(t)
	for _, p := range l.pairs() {
		t.Run(p.name, func(t *testing.T) {
			for i := range *trees {
				seed := uint64(i)
				for _, b := range []byte(p.name) {
					seed = seed*31 + uint64(b)
				}
				t.Run(fmt.Sprint(i), func(t *testing.T) { l.tree(t, p, seed, sets) })
			}
		})
	}
}

func (l *lab) tree(t *testing.T, p pair, seed uint64, sets [][]string) {
	l = &lab{t: t, dir: l.dir, hail: l.hail, reference: l.reference, shell: l.shell}
	f := l.forest(seed)
	if runtime.GOOS == "netbsd" && slices.Contains([]string{p.client, p.other}, l.reference) {
		// The rsync of pkgsrc does not find the attributes that it lists.
		f.attrs = false
	}
	for _, d := range []string{"src", "dst"} {
		f.check(os.RemoveAll(filepath.Join(l.dir, d)))
		f.check(os.Mkdir(filepath.Join(l.dir, d), 0o755))
	}
	src := filepath.Join(l.dir, "src")
	f.grow(src, 3)
	f.settleTimes(src)
	options := []string{"-aH", "--modify-window=0"}
	if f.attrs {
		options = append(options, "-X")
	}
	old := false
	bare := options[:2]
	for round := range 4 {
		set := sets[f.IntN(len(sets))]
		oldest := slices.ContainsFunc(set, func(a string) bool { return a == "--protocol=27" || a == "--protocol=28" || a == "--protocol=29" })
		args := slices.Concat(options, set)
		if oldest {
			// These versions have no extended attributes. A run without it
			// follows, which must bring them.
			old := slices.Concat(bare, set)
			if round > 0 {
				old = append(old, "--delete")
			}
			if shared(set) {
				f.unlink(filepath.Join(l.dir, "dst"))
			}
			l.copy(p, old, "src/", "dst")
			same(t, l.snapshot("src"), l.snapshot("dst"), func(p string, s *shot) {
				trim(p, s)
				s.mtime, s.xattrs = s.mtime.Truncate(time.Second), ""
			})
			if t.Failed() {
				t.Fatalf("round %d with %q, seed %d", round, old, seed)
			}
			args = slices.Clone(options)
		}
		if round > 0 {
			args = append(args, "--delete")
		} else {
			args = slices.DeleteFunc(args, func(a string) bool { return strings.HasPrefix(a, "--delete") })
		}
		if shared(set) {
			f.unlink(filepath.Join(l.dir, "dst"))
		}
		l.copy(p, args, "src/", "dst")
		old = old || slices.Contains(set, "--protocol=30") || oldest
		same(t, l.snapshot("src"), l.snapshot("dst"), func(p string, s *shot) {
			trim(p, s)
			if old || s.mode&fs.ModeSymlink != 0 {
				// The protocols before 31 have no nanoseconds, and a link of the same
				// second is not new.
				s.mtime = s.mtime.Truncate(time.Second)
			}
		})
		if t.Failed() {
			t.Fatalf("round %d with %q, seed %d", round, args, seed)
		}
		// Nothing is left to do.
		if out := l.copy(p, append(slices.Clone(options), "-ni", "--delete"), "src/", "dst"); out != "" && f.unixy {
			t.Fatalf("after round %d with %q, seed %d, there is more to do:\n%s", round, args, seed, out)
		}
		f.change(src)
		if round == 1 {
			// The target changes too.
			f.links = false
			f.change(filepath.Join(l.dir, "dst"))
			f.links = true
		}
		f.settleTimes(src)
	}
}

// shared reports whether the options in set change a file of the target under each
// of its names, when the source has two files there now. The reference does the
// same with them: --inplace writes into the old file, and -c finds the same data
// in both and changes only the time and the mode.
func shared(set []string) bool {
	return slices.Contains(set, "--inplace") || slices.Contains(set, "-c")
}

// trim takes away what the system cannot keep.
func trim(p string, s *shot) {
	if runtime.GOOS == "windows" {
		s.mode &= fs.ModeType
		s.owner = ""
		s.mtime = s.mtime.Truncate(time.Microsecond)
	}
	if runtime.GOOS == "darwin" || runtime.GOOS == "openbsd" || runtime.GOOS == "netbsd" {
		s.mtime = s.mtime.Truncate(time.Microsecond)
	}
}

// TestDryTarget checks that a dry run with --delete to a directory that is not
// there ends well and makes nothing.
func TestDryTarget(t *testing.T) {
	l := newLab(t)
	if err := os.Mkdir(filepath.Join(l.dir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(l.dir, "src", "f"), []byte("f\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, p := range l.pairs() {
		for _, option := range []string{"--delete", "--delete-after", "--delete-delay"} {
			if out := l.copy(p, []string{"-ain", option}, "src/", "none"); !strings.Contains(out, "+ f\n") {
				t.Errorf("%s: %s prints %q", p.name, option, out)
			}
			if _, err := os.Lstat(filepath.Join(l.dir, "none")); err == nil {
				t.Fatalf("%s: a dry run with %s made the target", p.name, option)
			}
		}
	}
}

// TestLinkMode checks that a symbolic link keeps its mode where the system has
// one, also when the target has the link already.
func TestLinkMode(t *testing.T) {
	if !vfs.LinkModes {
		t.Skip("this system keeps no mode of a symbolic link")
	}
	l := newLab(t)
	if err := os.Mkdir(filepath.Join(l.dir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(l.dir, "src", "link")
	if err := os.Symlink("nowhere", link); err != nil {
		t.Fatal(err)
	}
	for _, p := range l.pairs() {
		if err := os.RemoveAll(filepath.Join(l.dir, "dst")); err != nil {
			t.Fatal(err)
		}
		for _, mode := range []string{"700", "755", "777"} {
			if out, err := exec.Command("chmod", "-h", mode, link).CombinedOutput(); err != nil {
				t.Skipf("chmod -h: %v: %s", err, out)
			}
			l.copy(p, []string{"-a"}, "src/", "dst")
			if src, dst := l.snapshot("src")["link"].mode, l.snapshot("dst")["link"].mode; src != dst {
				t.Errorf("%s: the mode of the link is %v, want %v", p.name, dst, src)
			}
		}
	}
}
