//go:build !tinygo && !js && !wasip1

package rsync

import (
	goflag "flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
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

// TestTrees copies random trees that change, in every pair of programs, and
// compares the copy with the source.
func TestTrees(t *testing.T) {
	l := newLab(t)
	for _, p := range l.pairs() {
		t.Run(p.name, func(t *testing.T) {
			for i := range *trees {
				seed := uint64(i)
				for _, b := range []byte(p.name) {
					seed = seed*31 + uint64(b)
				}
				t.Run(fmt.Sprint(i), func(t *testing.T) { l.tree(t, p, seed) })
			}
		})
	}
}

func (l *lab) tree(t *testing.T, p pair, seed uint64) {
	l = &lab{t: t, dir: l.dir, hail: l.hail, reference: l.reference, shell: l.shell}
	f := l.forest(seed)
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
		set := optionSets[f.IntN(len(optionSets))]
		args := slices.Concat(options, set)
		if slices.Contains(set, "--protocol=29") {
			// This version has no extended attributes. A run without it
			// follows, which must bring them.
			old := slices.Concat(bare, set)
			if round > 0 {
				old = append(old, "--delete")
			}
			l.copy(p, old, "src/", "dst")
			args = slices.Clone(options)
		}
		if round > 0 {
			args = append(args, "--delete")
		} else {
			args = slices.DeleteFunc(args, func(a string) bool { return strings.HasPrefix(a, "--delete") })
		}
		if slices.Contains(set, "--inplace") {
			// A file that changes in its place changes under each of its
			// names, also in the reference.
			f.unlink(filepath.Join(l.dir, "dst"))
		}
		l.copy(p, args, "src/", "dst")
		old = old || slices.Contains(set, "--protocol=30") || slices.Contains(set, "--protocol=29")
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
