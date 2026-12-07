//go:build unix

package main

import (
	"bufio"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// inputSeed is the seed of every generated input, so that each run of
// --applets reads the same bytes.
const inputSeed = 20261207

// inputVersion names the folder of the inputs. Change it when a generator
// changes, so that old inputs are not read.
const inputVersion = "v1"

// inputTime is the time of every generated file, so that the output of ls
// -l and of tar does not change between two runs of the generator.
var inputTime = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

// input is a file or a folder that the cases of the applets read. Its name
// is its name in the folder of the inputs, and in the arguments of a case,
// as {name}.
type input struct {
	name string
	// deps names the inputs that make reads.
	deps []string
	// make writes the input to path.
	make func(g *generator, path string) error
}

// generator makes the inputs in a folder, at a scale.
type generator struct {
	// dir is the folder of the inputs.
	dir string
	// scale multiplies every size and count, such as 0.1 for a quick run.
	scale float64
	// made holds the inputs that exist.
	made map[string]bool
}

// newGenerator returns a generator of the inputs at scale, in a folder
// under data.
func newGenerator(data string, scale float64) *generator {
	name := "inputs-" + inputVersion
	if scale != 1 {
		name += "-x" + strconv.FormatFloat(scale, 'g', -1, 64)
	}
	return &generator{dir: filepath.Join(data, name), scale: scale, made: make(map[string]bool)}
}

// path returns the path of the input name.
func (g *generator) path(name string) string {
	return filepath.Join(g.dir, name)
}

// size returns n times the scale, and at least 1.
func (g *generator) size(n int) int {
	return max(1, int(float64(n)*g.scale))
}

// ensure makes the input name and its dependencies, where they do not
// exist yet. An input is written to a temporary name first, so that an
// input that exists is whole.
func (g *generator) ensure(name string) error {
	if g.made[name] {
		return nil
	}
	in, ok := inputByName(name)
	if !ok {
		return fmt.Errorf("finding the input %q: no such input", name)
	}
	for _, d := range in.deps {
		if err := g.ensure(d); err != nil {
			return err
		}
	}
	path := g.path(name)
	if _, err := os.Lstat(path); err == nil {
		g.made[name] = true
		return nil
	}
	if err := os.MkdirAll(g.dir, 0o755); err != nil {
		return fmt.Errorf("making %s: %w", g.dir, err)
	}
	fmt.Fprintf(os.Stderr, "making the input %s\n", name)
	part := path + ".part"
	if err := os.RemoveAll(part); err != nil {
		return fmt.Errorf("removing %s: %w", part, err)
	}
	if err := in.make(g, part); err != nil {
		_ = os.RemoveAll(part)
		return fmt.Errorf("making the input %s: %w", name, err)
	}
	if err := os.Rename(part, path); err != nil {
		return fmt.Errorf("renaming %s: %w", part, err)
	}
	g.made[name] = true
	return nil
}

// inputByName returns the input name.
func inputByName(name string) (input, bool) {
	for _, in := range inputs {
		if in.name == name {
			return in, true
		}
	}
	return input{}, false
}

// inputs are the inputs of the cases. The sizes are those at scale 1.
var inputs = []input{
	{name: "words", make: func(g *generator, path string) error {
		return writeLines(path, g.size(100<<20), func(r *rand.Rand, w *bufio.Writer) { wordLine(r, w) })
	}},
	{name: "words-10m", make: func(g *generator, path string) error {
		return writeLines(path, g.size(10<<20), func(r *rand.Rand, w *bufio.Writer) { wordLine(r, w) })
	}},
	{name: "words-1m", make: func(g *generator, path string) error {
		return writeLines(path, g.size(1<<20), func(r *rand.Rand, w *bufio.Writer) { wordLine(r, w) })
	}},
	{name: "table", make: func(g *generator, path string) error {
		return writeLines(path, g.size(100<<20), tableLine)
	}},
	{name: "table-10m", make: func(g *generator, path string) error {
		return writeLines(path, g.size(10<<20), tableLine)
	}},
	{name: "random", make: func(g *generator, path string) error {
		return writeRandom(path, g.size(100<<20))
	}},
	{name: "random-10m", make: func(g *generator, path string) error {
		return writeRandom(path, g.size(10<<20))
	}},
	{name: "numbers", make: func(g *generator, path string) error {
		return writeCount(path, g.size(200000), func(r *rand.Rand, w *bufio.Writer, _ int) {
			w.WriteString(strconv.FormatUint(r.Uint64N(1e12)+2, 10))
			w.WriteByte('\n')
		})
	}},
	{name: "sizes", make: func(g *generator, path string) error {
		return writeCount(path, g.size(2000000), func(r *rand.Rand, w *bufio.Writer, _ int) {
			w.WriteString(strconv.FormatUint(r.Uint64N(1<<uint(r.IntN(50)+1)), 10))
			w.WriteByte('\n')
		})
	}},
	{name: "keys-a", make: func(g *generator, path string) error { return writeKeys(path, g.size(3000000), 1) }},
	{name: "keys-b", make: func(g *generator, path string) error { return writeKeys(path, g.size(3000000), 2) }},
	{name: "edges", make: func(g *generator, path string) error {
		nodes := g.size(50000)
		return writeCount(path, g.size(200000), func(r *rand.Rand, w *bufio.Writer, _ int) {
			a := r.IntN(nodes)
			b := a + 1 + r.IntN(max(1, nodes-a))
			fmt.Fprintf(w, "n%d n%d\n", a, b)
		})
	}},
	{name: "patterns", make: func(g *generator, path string) error {
		r := rand.New(rand.NewPCG(inputSeed, 9))
		var b strings.Builder
		for range 100 {
			b.WriteString(vocabulary[r.IntN(len(vocabulary))])
			b.WriteByte('\n')
		}
		return writeFile(path, b.String())
	}},
	{name: "words-mod", deps: []string{"words"}, make: func(g *generator, path string) error {
		return modifyLines(g.path("words"), path, 200000, false)
	}},
	{name: "random-mod", deps: []string{"random"}, make: func(g *generator, path string) error {
		return changeEnd(g.path("random"), path)
	}},
	{name: "crlf", deps: []string{"words"}, make: func(g *generator, path string) error {
		return modifyLines(g.path("words"), path, 0, true)
	}},
	{name: "sorted", deps: []string{"words"}, make: func(g *generator, path string) error {
		return runTo(path, "sort", g.path("words"))
	}},
	{name: "expanded", deps: []string{"table"}, make: func(g *generator, path string) error {
		return runTo(path, "expand", g.path("table"))
	}},
	{name: "words.gz", deps: []string{"words"}, make: func(g *generator, path string) error {
		return runTo(path, "gzip", "-6", "-c", g.path("words"))
	}},
	{name: "words.bz2", deps: []string{"words"}, make: func(g *generator, path string) error {
		return runTo(path, "bzip2", "-9", "-c", g.path("words"))
	}},
	{name: "words.xz", deps: []string{"words"}, make: func(g *generator, path string) error {
		return runTo(path, "xz", "-3", "-T1", "-c", g.path("words"))
	}},
	{name: "words.lzma", deps: []string{"words"}, make: func(g *generator, path string) error {
		return runTo(path, "xz", "--format=lzma", "-3", "-c", g.path("words"))
	}},
	{name: "words.udiff", deps: []string{"words", "words-mod"}, make: func(g *generator, path string) error {
		return runTo(path, "diff", "-u", g.path("words"), g.path("words-mod"))
	}},
	{name: "random.b64", deps: []string{"random"}, make: func(g *generator, path string) error {
		return runTo(path, "base64", g.path("random"))
	}},
	{name: "random.b32", deps: []string{"random"}, make: func(g *generator, path string) error {
		return runTo(path, "base32", g.path("random"))
	}},
	{name: "random-10m.xxd", deps: []string{"random-10m"}, make: func(g *generator, path string) error {
		return runTo(path, "xxd", g.path("random-10m"))
	}},
	{name: "tree", make: func(g *generator, path string) error { return writeTree(path, g.size(100000)) }},
	{name: "flat", make: func(g *generator, path string) error { return writeFlat(path, g.size(20000)) }},
	{name: "tree.tar", deps: []string{"tree"}, make: func(g *generator, path string) error {
		return runTo(path, "tar", "--sort=name", "--owner=0", "--group=0", "--numeric-owner",
			"-cf", "-", "-C", g.dir, "tree")
	}},
	{name: "tree.md5", deps: []string{"tree"}, make: func(g *generator, path string) error {
		return writeSums(g.path("tree"), path)
	}},
	{name: "tree.list", deps: []string{"tree"}, make: func(g *generator, path string) error {
		return writeList(g.path("tree"), path)
	}},
}

// vocabulary is a fixed list of words, made from the seed.
var vocabulary = func() []string {
	r := rand.New(rand.NewPCG(inputSeed, 1))
	words := make([]string, 5000)
	for i := range words {
		n := 2 + r.IntN(9)
		b := make([]byte, n)
		for j := range b {
			b[j] = byte('a' + r.IntN(26))
		}
		words[i] = string(b)
	}
	return words
}()

// wordLine writes a line of 1 to 16 words of the vocabulary, picked with a
// Zipf distribution, with a number or a capital now and then.
func wordLine(r *rand.Rand, w *bufio.Writer) {
	n := 1 + r.IntN(16)
	for i := range n {
		if i > 0 {
			w.WriteByte(' ')
		}
		switch k := r.IntN(20); {
		case k == 0:
			w.WriteString(strconv.Itoa(r.IntN(100000)))
		case k == 1:
			word := vocabulary[zipf(r)]
			w.WriteString(strings.ToUpper(word[:1]) + word[1:])
		default:
			w.WriteString(vocabulary[zipf(r)])
		}
	}
	w.WriteByte('\n')
}

// zipf returns an index of the vocabulary, the small ones more often.
func zipf(r *rand.Rand) int {
	// The square of a uniform number puts most picks on the first words.
	f := r.Float64()
	return int(f * f * float64(len(vocabulary)))
}

// tableLine writes a line of six fields separated by tabs: an ID, a word,
// a decimal number, a word, a small integer and a date.
func tableLine(r *rand.Rand, w *bufio.Writer) {
	fmt.Fprintf(w, "%d\t%s\t%.2f\t%s\t%d\t2026-%02d-%02d\n",
		r.IntN(1e9), vocabulary[zipf(r)], r.Float64()*1e6-5e5, vocabulary[r.IntN(len(vocabulary))],
		r.IntN(1000), 1+r.IntN(12), 1+r.IntN(28))
}

// writeLines writes lines with line to path until it holds size bytes.
func writeLines(path string, size int, line func(r *rand.Rand, w *bufio.Writer)) error {
	f, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("creating %s: %w", path, err)
	}
	r := rand.New(rand.NewPCG(inputSeed, uint64(size)))
	c := &counter{w: f}
	w := bufio.NewWriterSize(c, 1<<20)
	for c.n+w.Buffered() < size {
		line(r, w)
	}
	return closeFile(f, w)
}

// counter counts the bytes that it writes to w.
type counter struct {
	w io.Writer
	n int
}

// Write writes p to the writer of c, and counts the bytes.
func (c *counter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += n
	return n, err
}

// writeCount writes n lines with line to path.
func writeCount(path string, n int, line func(r *rand.Rand, w *bufio.Writer, i int)) error {
	f, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("creating %s: %w", path, err)
	}
	r := rand.New(rand.NewPCG(inputSeed, uint64(n)))
	w := bufio.NewWriterSize(f, 1<<20)
	for i := range n {
		line(r, w, i)
	}
	return closeFile(f, w)
}

// writeKeys writes the sorted keys of about n numbers to path, each with a
// word, for join and comm. stream picks which numbers are kept, so that
// two files share about a third of their keys.
func writeKeys(path string, n int, stream uint64) error {
	f, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("creating %s: %w", path, err)
	}
	r := rand.New(rand.NewPCG(inputSeed, 100+stream))
	w := bufio.NewWriterSize(f, 1<<20)
	for i := range n {
		if r.IntN(10) < 6 {
			fmt.Fprintf(w, "%010d %s\n", i, vocabulary[i%len(vocabulary)])
		}
	}
	return closeFile(f, w)
}

// writeRandom writes size random bytes to path.
func writeRandom(path string, size int) error {
	f, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("creating %s: %w", path, err)
	}
	r := rand.NewChaCha8([32]byte{2, 0, 2, 6, 1, 2, 0, 7})
	if _, err := io.CopyN(f, r, int64(size)); err != nil {
		f.Close()
		return fmt.Errorf("writing %s: %w", path, err)
	}
	return closeFile(f, nil)
}

// changeEnd copies src to dst, and changes three bytes near the end of
// dst, so that cmp reads the whole of both files.
func changeEnd(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return fmt.Errorf("reading %s: %w", src, err)
	}
	for _, back := range []int{100, 50, 1} {
		if back <= len(data) {
			data[len(data)-back] ^= 0xff
		}
	}
	if err := os.WriteFile(dst, data, 0o644); err != nil {
		return fmt.Errorf("writing %s: %w", dst, err)
	}
	return nil
}

// modifyLines copies the lines of src to dst. It changes every line whose
// number divides by every, where every is not 0, and ends each line with
// CR LF when crlf is set.
func modifyLines(src, dst string, every int, crlf bool) error {
	in, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("opening %s: %w", src, err)
	}
	defer in.Close()
	f, err := os.Create(dst)
	if err != nil {
		return fmt.Errorf("creating %s: %w", dst, err)
	}
	w := bufio.NewWriterSize(f, 1<<20)
	s := bufio.NewScanner(in)
	s.Buffer(make([]byte, 1<<16), 1<<20)
	for n := 1; s.Scan(); n++ {
		line := s.Bytes()
		if every != 0 && n%every == 0 {
			w.WriteString("a changed line ")
		}
		w.Write(line)
		if crlf {
			w.WriteByte('\r')
		}
		w.WriteByte('\n')
	}
	if err := s.Err(); err != nil {
		f.Close()
		return fmt.Errorf("reading %s: %w", src, err)
	}
	return closeFile(f, w)
}

// writeTree writes n files of 0 to 2047 bytes of text to the folder path,
// in 10 folders of 100 folders, with 100 files in each.
func writeTree(path string, n int) error {
	r := rand.New(rand.NewPCG(inputSeed, 7))
	text := make([]byte, 0, 4096)
	var dirs []string
	for i := range n {
		dir := filepath.Join(path, fmt.Sprintf("d%d", i/10000), fmt.Sprintf("s%02d", i/100%100))
		if i%100 == 0 {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return fmt.Errorf("making %s: %w", dir, err)
			}
			dirs = append(dirs, dir, filepath.Dir(dir))
		}
		text = text[:0]
		size := r.IntN(2048)
		for len(text) < size {
			text = append(text, vocabulary[zipf(r)]...)
			text = append(text, ' ')
		}
		text = append(text[:size], '\n')
		name := filepath.Join(dir, fmt.Sprintf("f%03d.txt", i%100))
		if err := os.WriteFile(name, text, 0o644); err != nil {
			return fmt.Errorf("writing %s: %w", name, err)
		}
		if err := os.Chtimes(name, inputTime, inputTime); err != nil {
			return fmt.Errorf("setting the time of %s: %w", name, err)
		}
	}
	// A folder gets its time after its files, which change it.
	for _, dir := range append(dirs, path) {
		if err := os.Chtimes(dir, inputTime, inputTime); err != nil {
			return fmt.Errorf("setting the time of %s: %w", dir, err)
		}
	}
	return nil
}

// writeFlat writes n small files with names of words to the folder path.
func writeFlat(path string, n int) error {
	if err := os.MkdirAll(path, 0o755); err != nil {
		return fmt.Errorf("making %s: %w", path, err)
	}
	r := rand.New(rand.NewPCG(inputSeed, 8))
	for i := range n {
		name := filepath.Join(path, fmt.Sprintf("%s-%d", vocabulary[r.IntN(len(vocabulary))], i))
		if err := os.WriteFile(name, []byte(strings.Repeat("x", r.IntN(100))), 0o644); err != nil {
			return fmt.Errorf("writing %s: %w", name, err)
		}
		if err := os.Chtimes(name, inputTime, inputTime); err != nil {
			return fmt.Errorf("setting the time of %s: %w", name, err)
		}
	}
	if err := os.Chtimes(path, inputTime, inputTime); err != nil {
		return fmt.Errorf("setting the time of %s: %w", path, err)
	}
	return nil
}

// writeSums writes the MD5 sum and the absolute path of each file under
// the folder tree to path, as md5sum writes them.
func writeSums(tree, path string) error {
	f, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("creating %s: %w", path, err)
	}
	w := bufio.NewWriterSize(f, 1<<20)
	err = walkFiles(tree, func(name string) error {
		data, err := os.ReadFile(name)
		if err != nil {
			return fmt.Errorf("reading %s: %w", name, err)
		}
		sum := md5.Sum(data)
		fmt.Fprintf(w, "%s  %s\n", hex.EncodeToString(sum[:]), name)
		return nil
	})
	if err != nil {
		f.Close()
		return err
	}
	return closeFile(f, w)
}

// writeList writes the absolute path of each file under the folder tree
// to path, one on a line.
func writeList(tree, path string) error {
	f, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("creating %s: %w", path, err)
	}
	w := bufio.NewWriterSize(f, 1<<20)
	err = walkFiles(tree, func(name string) error {
		_, err := fmt.Fprintln(w, name)
		return err
	})
	if err != nil {
		f.Close()
		return err
	}
	return closeFile(f, w)
}

// walkFiles calls fn with the path of each regular file under dir, in the
// order of their names.
func walkFiles(dir string, fn func(name string) error) error {
	return filepath.WalkDir(dir, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() {
			return fn(name)
		}
		return nil
	})
}

// runTo runs the program name with args in the C locale, and writes its
// standard output to path. An exit status of 1 from diff is not an error.
func runTo(path, name string, args ...string) error {
	f, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("creating %s: %w", path, err)
	}
	cmd := exec.Command(name, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	cmd.Stdout = f
	cmd.Stderr = os.Stderr
	err = cmd.Run()
	var exit *exec.ExitError
	if name == "diff" && errors.As(err, &exit) && exit.ExitCode() == 1 {
		err = nil
	}
	if err != nil {
		f.Close()
		return fmt.Errorf("running %s: %w", name, err)
	}
	return closeFile(f, nil)
}

// writeFile writes text to path.
func writeFile(path, text string) error {
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	return nil
}

// closeFile flushes w, where it is not nil, and closes f.
func closeFile(f *os.File, w *bufio.Writer) error {
	if w != nil {
		if err := w.Flush(); err != nil {
			f.Close()
			return fmt.Errorf("writing %s: %w", f.Name(), err)
		}
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("closing %s: %w", f.Name(), err)
	}
	return nil
}
