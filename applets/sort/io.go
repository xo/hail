package sort

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// errFatal ends sort after an error that it wrote.
var errFatal = errors.New("fatal")

// lineReader reads the lines of one input, each without its end.
type lineReader struct {
	br  *bufio.Reader
	eol byte
	// name is the name of the input in a message.
	name string
	// long holds a line longer than the buffer.
	long []byte
}

// newLineReader returns a reader of the lines of r.
func newLineReader(r io.Reader, eol byte, name string) *lineReader {
	return &lineReader{br: bufio.NewReaderSize(r, 64*1024), eol: eol, name: name}
}

// next returns the next line, which is valid until the next call, and
// false at the end of the input.
func (lr *lineReader) next() ([]byte, bool, error) {
	lr.long = lr.long[:0]
	for {
		p, err := lr.br.ReadSlice(lr.eol)
		switch {
		case err == nil:
			if len(lr.long) > 0 {
				lr.long = append(lr.long, p[:len(p)-1]...)
				return lr.long, true, nil
			}
			return p[:len(p)-1], true, nil
		case errors.Is(err, bufio.ErrBufferFull):
			lr.long = append(lr.long, p...)
		case err == io.EOF:
			lr.long = append(lr.long, p...)
			if len(lr.long) == 0 {
				return nil, false, nil
			}
			return lr.long, true, nil
		default:
			return nil, false, err
		}
	}
}

// tempFile is a temporary file of sort.
type tempFile struct {
	fsys fs.FS
	rel  string
	name string
	// done is that of [applet.Invocation.OpenUnfinished].
	done func()
}

// sorter holds the state of one sort or merge.
type sorter struct {
	inv *applet.Invocation
	o   *options
	cmp *comparer
	// temps holds the temporary files that are not yet removed.
	temps []tempFile
	// nextDir is the index of the next directory of -T.
	nextDir int
	// result is set when sort must end with it.
	result *applet.Result
	// workers is the most goroutines that a sort of a batch uses.
	workers int
}

// newSorter returns the sorter of the options o.
func newSorter(_ context.Context, inv *applet.Invocation, o *options) *sorter {
	cpus := 1
	if inv.Host.System != nil {
		if usable, _, err := inv.Host.System.NumCPU(); err == nil {
			cpus = usable
		}
	}
	return &sorter{inv: inv, o: o, cmp: &comparer{o: o}, workers: o.workers(cpus)}
}

// fail writes an error, and makes sort end with the status 2.
func (s *sorter) fail(format string, a ...any) error {
	s.inv.Errorf(format, a...)
	if s.result == nil {
		r := applet.Exit(usage)
		s.result = &r
	}
	return errFatal
}

// salt reads the salt of -R from the random source, or makes one.
func (s *sorter) salt() error {
	random := false
	for _, k := range s.o.keys {
		random = random || k.random
	}
	if !random {
		return nil
	}
	salt := make([]byte, 16)
	if s.o.random == "" {
		_, _ = rand.Read(salt)
		s.cmp.salt = salt
		return nil
	}
	f, err := s.inv.Open(s.o.random)
	if err != nil {
		return s.fail("open failed: %s: %s", s.inv.QuoteFile(s.o.random), applet.ErrorText(err))
	}
	defer f.Close()
	// GNU sort takes 16 bytes, and fails on a source that holds fewer.
	if _, err := io.ReadFull(f, salt); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return s.fail("%s: end of file", s.inv.QuoteAlways(s.o.random))
		}
		return s.fail("%s: read error: %s", s.inv.QuoteAlways(s.o.random), applet.ErrorText(err))
	}
	s.cmp.salt = salt
	return nil
}

// run sorts or merges the files, and writes the result.
func (s *sorter) run(ctx context.Context, files []string) applet.Result {
	err := s.salt()
	if err == nil {
		if s.o.merge {
			err = s.mergeFiles(ctx, files)
		} else {
			err = s.sortFiles(ctx, files)
		}
	}
	s.removeTemps()
	switch {
	case s.result != nil:
		return *s.result
	case ctx.Err() != nil:
		return applet.Canceled(ctx)
	case err != nil:
		return applet.Exit(usage)
	}
	return applet.Exit(0)
}

// open opens the input name, or the standard input for "-".
func (s *sorter) open(name string) (io.Reader, func(), error) {
	if name == "-" {
		return s.inv.Stdin, func() {}, nil
	}
	f, err := s.inv.Open(name)
	if err != nil {
		text := "cannot read: %s: %s"
		if s.o.check != checkNone {
			text = "open failed: %s: %s"
		}
		return nil, nil, s.fail(text, s.inv.QuoteFile(name), applet.ErrorText(err))
	}
	return f, func() { _ = f.Close() }, nil
}

// readErr writes the error err of a read of the input name.
func (s *sorter) readErr(name string, err error) error {
	return s.fail("read failed: %s: %s", s.inv.QuoteFile(name), applet.ErrorText(err))
}

// batch holds lines in memory.
type batch struct {
	lines [][]byte
	// arena is the block that holds the bytes of the last lines.
	arena []byte
	// size counts the bytes of the lines, and overhead bytes more for each
	// line, for the limit of -S.
	size     int64
	overhead int64
}

// The bytes that sort holds for each line besides its text: the slice of
// the line, and the entry of sortBatch. A sort on more than one goroutine
// holds a second entry for each line, to merge the parts.
const (
	lineOverhead  = 24 + 48
	mergeOverhead = 48
)

// newBatch returns an empty batch for the sorter s.
func (s *sorter) newBatch() *batch {
	b := &batch{overhead: lineOverhead}
	if s.workers > 1 {
		b.overhead += mergeOverhead
	}
	return b
}

// add copies line into the batch.
func (b *batch) add(line []byte) {
	if len(b.arena)+len(line) > cap(b.arena) {
		b.arena = make([]byte, 0, max(1<<20, len(line)))
	}
	start := len(b.arena)
	b.arena = append(b.arena, line...)
	b.lines = append(b.lines, b.arena[start:len(b.arena):len(b.arena)])
	b.size += int64(len(line)) + b.overhead
}

// sortFiles reads every line of the files, sorts them, and writes them.
func (s *sorter) sortFiles(ctx context.Context, files []string) error {
	b := s.newBatch()
	var runs []tempFile
	for _, name := range files {
		r, done, err := s.open(name)
		if err != nil {
			return err
		}
		lr := newLineReader(r, s.o.eol, name)
		for {
			if err := ctx.Err(); err != nil {
				done()
				return err
			}
			line, ok, err := lr.next()
			if err != nil {
				done()
				return s.readErr(name, err)
			}
			if !ok {
				break
			}
			b.add(line)
			if b.size >= s.o.memory {
				t, err := s.spill(ctx, b)
				if err != nil {
					done()
					return err
				}
				runs = append(runs, t)
				b = s.newBatch()
			}
		}
		done()
	}
	s.sortBatch(b)
	if len(runs) == 0 {
		w, finish, err := s.output()
		if err != nil {
			return err
		}
		u := s.uniq(w)
		for _, line := range b.lines {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := u(line); err != nil {
				return s.writeErr(err)
			}
		}
		return finish()
	}
	srcs := make([]source, 0, len(runs)+1)
	for _, t := range runs {
		srcs = append(srcs, &fileSource{t: t})
	}
	srcs = append(srcs, &memSource{lines: b.lines})
	return s.mergeSources(ctx, srcs, nil)
}

// sortBatch sorts the lines of b. Two lines compare equal only when they
// are the same bytes, unless -s or -u is given, so the sort needs to be
// stable only then. sortBatch finds where each key of each line starts and
// ends once, before the sort, and not in each comparison. It keeps the
// first 16 bytes of the first key, or its number for -n, as two numbers,
// so that most comparisons compare two numbers and do not read the lines.
// It sorts on up to s.workers goroutines.
func (s *sorter) sortBatch(b *batch) {
	stable := s.o.stable || s.o.unique
	keys := s.o.keys
	if len(keys) == 1 && keys[0].wholeLine() {
		plain := *keys[0]
		plain.reverse = false
		if !plain.hasOptions() {
			// The key is the line itself, compared as bytes. Equal keys
			// are the same bytes, so the order of equal lines does not
			// show, also for -s and -u.
			s.sortPlain(b, keys[0].reverse)
			return
		}
	}
	n := 2 * len(keys)
	spans := make([]int, 0, n*len(b.lines))
	// floats holds the number of each key of -g, which takes long to read,
	// so that it is read once for each line.
	var floats []floatKey
	if slices.ContainsFunc(keys, func(k *key) bool { return k.general && !k.random }) {
		floats = make([]floatKey, 0, len(keys)*len(b.lines))
	}
	first := keys[0]
	pfx := s.prefixer(first)
	ents := make([]entry, len(b.lines))
	for i, line := range b.lines {
		ents[i] = entry{line: line, at: len(spans)}
		for _, k := range keys {
			begin, end := k.begin(line, s.o.tab), k.end(line, s.o.tab)
			spans = append(spans, begin, max(begin, end))
			if floats != nil {
				var f floatKey
				if k.general && !k.random {
					f = s.o.float(line[begin:max(begin, end)])
				}
				floats = append(floats, f)
			}
		}
		if pfx != nil {
			e := &ents[i]
			e.p1, e.p2 = pfx(line[spans[e.at]:spans[e.at+1]])
		}
	}
	m := len(keys)
	full := func(x, y entry) int {
		var fx, fy []floatKey
		if floats != nil {
			fx, fy = floats[x.at/2:x.at/2+m], floats[y.at/2:y.at/2+m]
		}
		return s.cmp.compareSpans(x.line, spans[x.at:x.at+n], fx, y.line, spans[y.at:y.at+n], fy)
	}
	cmp := full
	if pfx != nil {
		sign := 1
		if first.reverse {
			sign = -1
		}
		cmp = func(x, y entry) int {
			switch {
			case x.p1 < y.p1:
				return -sign
			case x.p1 > y.p1:
				return sign
			case x.p2 < y.p2:
				return -sign
			case x.p2 > y.p2:
				return sign
			}
			return full(x, y)
		}
	}
	psort(ents, cmp, stable, s.workers)
	for i := range ents {
		b.lines[i] = ents[i].line
	}
}

// prefixer returns the function that gives the prefix of the key k, as
// two numbers that compare as the keys do when they differ, or nil when
// the kind of k has none.
func (s *sorter) prefixer(k *key) func([]byte) (uint64, uint64) {
	switch {
	case k.random:
		// The hash of the key orders the lines, and only lines with
		// the same hash compare their keys.
		return func(key []byte) (uint64, uint64) { return prefix(s.cmp.hash(k, key)) }
	case k.numeric:
		return func(key []byte) (uint64, uint64) { return numericPrefix(s.o.number(skipBlanks(key))) }
	case k.human:
		return func(key []byte) (uint64, uint64) { return humanPrefix(s.o.number(skipBlanks(key))) }
	case k.general || k.month || k.version || k.dictionary || k.printable:
		return nil
	case k.translate:
		return upperPrefix
	}
	return prefix
}

// sortPlain sorts the lines of b as bytes, in reverse order for reverse.
func (s *sorter) sortPlain(b *batch, reverse bool) {
	ents := make([]plainEntry, len(b.lines))
	for i, line := range b.lines {
		p1, p2 := prefix(line)
		ents[i] = plainEntry{p1: p1, p2: p2, line: line}
	}
	sign := 1
	if reverse {
		sign = -1
	}
	cmp := func(x, y plainEntry) int {
		switch {
		case x.p1 < y.p1:
			return -sign
		case x.p1 > y.p1:
			return sign
		case x.p2 < y.p2:
			return -sign
		case x.p2 > y.p2:
			return sign
		}
		return sign * bytes.Compare(x.line, y.line)
	}
	psort(ents, cmp, false, s.workers)
	for i := range ents {
		b.lines[i] = ents[i].line
	}
}

// entry is a line to sort, the index in a shared slice of where its keys
// start and end, and the prefix of its first key.
type entry struct {
	line   []byte
	at     int
	p1, p2 uint64
}

// plainEntry is a line to sort as bytes, and its first 16 bytes.
type plainEntry struct {
	p1, p2 uint64
	line   []byte
}

// spill sorts the lines of b and writes them to a temporary file.
func (s *sorter) spill(ctx context.Context, b *batch) (tempFile, error) {
	s.sortBatch(b)
	t, f, err := s.createTemp()
	if err != nil {
		return t, err
	}
	w := bufio.NewWriterSize(f, 64*1024)
	for _, line := range b.lines {
		if err := ctx.Err(); err != nil {
			_ = f.Close()
			return t, err
		}
		_, _ = w.Write(line)
		if err := w.WriteByte(s.o.eol); err != nil {
			break
		}
	}
	err = w.Flush()
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return t, s.fail("write failed: %s: %s", s.inv.QuoteFile(t.name), applet.ErrorText(err))
	}
	return t, nil
}

// createTemp makes a temporary file in the next directory of -T, or in
// TMPDIR, or in /tmp.
func (s *sorter) createTemp() (tempFile, vfs.File, error) {
	dirs := s.o.tmpDirs
	if len(dirs) == 0 {
		dir := s.inv.Env.Get("TMPDIR")
		if dir == "" {
			dir = "/tmp"
		}
		dirs = []string{dir}
	}
	dir := dirs[s.nextDir%len(dirs)]
	s.nextDir++
	var rnd [6]byte
	_, _ = rand.Read(rnd[:])
	name := path.Join(dir, "sort"+hex.EncodeToString(rnd[:]))
	f, done, err := s.inv.OpenUnfinished(name, vfs.O_RDWR|vfs.O_CREATE|vfs.O_EXCL, 0o600)
	if err != nil {
		return tempFile{}, nil, s.fail("cannot create temporary file in %s: %s", s.inv.QuoteAlways(dir), applet.ErrorText(err))
	}
	fsys, rel, _ := s.inv.Resolve(name)
	t := tempFile{fsys: fsys, rel: rel, name: name, done: done}
	s.temps = append(s.temps, t)
	return t, f, nil
}

// removeTemps removes the temporary files.
func (s *sorter) removeTemps() {
	for _, t := range s.temps {
		_ = vfs.Remove(t.fsys, t.rel)
		t.done()
	}
	s.temps = nil
}

// removeTemp removes the temporary file t.
func (s *sorter) removeTemp(t tempFile) {
	_ = vfs.Remove(t.fsys, t.rel)
	t.done()
	for i, u := range s.temps {
		if u.name == t.name {
			s.temps = append(s.temps[:i], s.temps[i+1:]...)
			break
		}
	}
}

// output opens the output. finish flushes and closes it.
func (s *sorter) output() (*bufio.Writer, func() error, error) {
	if !s.o.outSet {
		w := bufio.NewWriterSize(s.inv.Stdout, 64*1024)
		return w, func() error {
			if err := w.Flush(); err != nil {
				return s.writeErr(err)
			}
			return nil
		}, nil
	}
	f, err := s.inv.OpenFile(s.o.output, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, 0o666)
	if err != nil {
		return nil, nil, s.fail("open failed: %s: %s", s.inv.QuoteFile(s.o.output), applet.ErrorText(err))
	}
	w := bufio.NewWriterSize(f, 64*1024)
	return w, func() error {
		err := w.Flush()
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return s.fail("write failed: %s: %s", s.inv.QuoteFile(s.o.output), applet.ErrorText(err))
		}
		return nil
	}, nil
}

// writeErr ends sort after a failed write of the output.
func (s *sorter) writeErr(err error) error {
	if s.o.outSet {
		return s.fail("write failed: %s: %s", s.inv.QuoteFile(s.o.output), applet.ErrorText(err))
	}
	r := s.inv.WriteError(err)
	s.result = &r
	return errFatal
}

// uniq returns a function that writes a line to w, and with -u leaves out
// a line whose keys equal those of the line before it.
func (s *sorter) uniq(w *bufio.Writer) func([]byte) error {
	var prev []byte
	have := false
	same := func(a, b []byte) bool { return s.cmp.keys(a, b) == 0 }
	if keys := s.o.keys; len(keys) == 1 && keys[0].wholeLine() {
		plain := *keys[0]
		plain.reverse = false
		if !plain.hasOptions() {
			// The key is the line, compared as bytes.
			same = bytes.Equal
		}
	}
	return func(line []byte) error {
		if s.o.unique {
			if have && same(prev, line) {
				return nil
			}
			prev, have = append(prev[:0], line...), true
		}
		if _, err := w.Write(line); err != nil {
			return err
		}
		return w.WriteByte(s.o.eol)
	}
}

// source is a sorted run of lines that a merge reads.
type source interface {
	// next returns the next line, valid until the next call.
	next() ([]byte, bool, error)
	// close closes the run.
	close()
	// name names the run in a message.
	label() string
}

// memSource is a run in memory.
type memSource struct {
	lines [][]byte
	i     int
}

func (m *memSource) next() ([]byte, bool, error) {
	if m.i >= len(m.lines) {
		return nil, false, nil
	}
	m.i++
	return m.lines[m.i-1], true, nil
}

func (m *memSource) close()        {}
func (m *memSource) label() string { return "-" }

// fileSource is a run in a temporary file, or in an input of -m.
type fileSource struct {
	t    tempFile
	lr   *lineReader
	f    io.Closer
	done func()
	err  error
}

// start opens the file of a temporary run.
func (f *fileSource) start(s *sorter) error {
	if f.lr != nil {
		return nil
	}
	file, err := s.inv.OpenFile(f.t.name, vfs.O_RDONLY|vfs.O_SHARE_DELETE, 0)
	if err != nil {
		return s.readErr(f.t.name, err)
	}
	f.f = file
	f.lr = newLineReader(file, s.o.eol, f.t.name)
	return nil
}

func (f *fileSource) next() ([]byte, bool, error) {
	return f.lr.next()
}

func (f *fileSource) close() {
	if f.f != nil {
		_ = f.f.Close()
	}
	if f.done != nil {
		f.done()
	}
}

func (f *fileSource) label() string { return f.lr.name }

// mergeFiles merges the files, which are sorted, for -m.
func (s *sorter) mergeFiles(ctx context.Context, files []string) error {
	var outInfo fs.FileInfo
	if s.o.outSet {
		outInfo, _ = s.inv.Stat(s.o.output)
	}
	srcs := make([]source, 0, len(files))
	defer func() {
		for _, src := range srcs {
			src.close()
		}
	}()
	for _, name := range files {
		r, done, err := s.open(name)
		if err != nil {
			return err
		}
		// An input that is also the output is read first.
		if outInfo != nil && name != "-" {
			if fi, err := s.inv.Stat(name); err == nil && sameFile(fi, outInfo) {
				b := &batch{}
				lr := newLineReader(r, s.o.eol, name)
				for {
					line, ok, err := lr.next()
					if err != nil {
						done()
						return s.readErr(name, err)
					}
					if !ok {
						break
					}
					b.add(line)
				}
				done()
				srcs = append(srcs, &memSource{lines: b.lines})
				continue
			}
		}
		srcs = append(srcs, &fileSource{lr: newLineReader(r, s.o.eol, name), done: done})
	}
	err := s.mergeSources(ctx, srcs, nil)
	srcs = nil
	return err
}

// sameFile reports whether the two infos name one file.
func sameFile(a, b fs.FileInfo) bool {
	// vfs.SameFile also compares the files of Windows, which have no
	// device and inode in their information.
	return vfs.SameFile(a, b)
}

// mergeSources merges the runs srcs to the output, or to the writer to
// when it is not nil. It merges at most --batch-size runs at once, through
// temporary files.
func (s *sorter) mergeSources(ctx context.Context, srcs []source, to *bufio.Writer) error {
	for len(srcs) > s.o.batch {
		t, f, err := s.createTemp()
		if err != nil {
			return err
		}
		w := bufio.NewWriterSize(f, 64*1024)
		err = s.mergeSome(ctx, srcs[:s.o.batch], func(line []byte) error {
			_, _ = w.Write(line)
			return w.WriteByte(s.o.eol)
		})
		if ferr := w.Flush(); err == nil && ferr != nil {
			err = s.fail("write failed: %s: %s", s.inv.QuoteFile(t.name), applet.ErrorText(ferr))
		}
		_ = f.Close()
		if err != nil {
			return err
		}
		srcs = append(srcs[s.o.batch:], &fileSource{t: t})
	}
	w, finish, err := s.output()
	if err != nil {
		return err
	}
	u := s.uniq(w)
	if err := s.mergeSome(ctx, srcs, u); err != nil {
		return err
	}
	return finish()
}

// item is the line that a run of a merge holds now, with its keys.
type item struct {
	key lineKey
	src source
	idx int
}

// mergeHeap orders the items of a merge, the first run first on a tie.
type mergeHeap struct {
	items []*item
	k     *keyer
}

// less reports whether the item i comes before the item j.
func (h *mergeHeap) less(i, j int) bool {
	a, b := h.items[i], h.items[j]
	if r := h.k.compare(&a.key, &b.key); r != 0 {
		return r < 0
	}
	return a.idx < b.idx
}

// init orders the items.
func (h *mergeHeap) init() {
	for i := len(h.items)/2 - 1; i >= 0; i-- {
		h.down(i)
	}
}

// down moves the item i down to its place.
func (h *mergeHeap) down(i int) {
	n := len(h.items)
	for {
		c := 2*i + 1
		if c >= n {
			return
		}
		if r := c + 1; r < n && h.less(r, c) {
			c = r
		}
		if !h.less(c, i) {
			return
		}
		h.items[i], h.items[c] = h.items[c], h.items[i]
		i = c
	}
}

// pop takes the first item out.
func (h *mergeHeap) pop() {
	last := len(h.items) - 1
	h.items[0] = h.items[last]
	h.items = h.items[:last]
	h.down(0)
}

// mergeSome merges the runs srcs, and gives each line to emit. It closes
// the runs, and removes their temporary files.
func (s *sorter) mergeSome(ctx context.Context, srcs []source, emit func([]byte) error) error {
	defer func() {
		for _, src := range srcs {
			src.close()
			if f, ok := src.(*fileSource); ok && f.t.name != "" {
				s.removeTemp(f.t)
			}
		}
	}()
	h := &mergeHeap{k: s.newKeyer()}
	pull := func(it *item) (bool, error) {
		line, ok, err := it.src.next()
		if err != nil {
			return false, s.readErr(it.src.label(), err)
		}
		if ok {
			// A line of a reader is valid until its next call: keep a
			// copy.
			h.k.set(&it.key, line)
		}
		return ok, nil
	}
	for i, src := range srcs {
		if f, ok := src.(*fileSource); ok {
			if err := f.start(s); err != nil {
				return err
			}
		}
		it := &item{src: src, idx: i}
		ok, err := pull(it)
		if err != nil {
			return err
		}
		if ok {
			h.items = append(h.items, it)
		}
	}
	h.init()
	var out []byte
	for len(h.items) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		it := h.items[0]
		out = append(out[:0], it.key.line...)
		ok, err := pull(it)
		if err != nil {
			return err
		}
		if ok {
			h.down(0)
		} else {
			h.pop()
		}
		if err := emit(out); err != nil {
			if errors.Is(err, errFatal) {
				return err
			}
			return s.writeErr(err)
		}
	}
	return nil
}

// checkFile checks that the file name is sorted, for -c and -C.
func checkFile(ctx context.Context, inv *applet.Invocation, o *options, name string) applet.Result {
	s := newSorter(ctx, inv, o)
	if err := s.salt(); err != nil {
		return *s.result
	}
	r, done, err := s.open(name)
	if err != nil {
		return *s.result
	}
	defer done()
	lr := newLineReader(r, o.eol, name)
	k := s.newKeyer()
	prev, cur := &lineKey{}, &lineKey{}
	for n := 1; ; n++ {
		if ctx.Err() != nil {
			return applet.Canceled(ctx)
		}
		line, ok, err := lr.next()
		if err != nil {
			_ = s.readErr(name, err)
			return *s.result
		}
		if !ok {
			return applet.Exit(0)
		}
		k.set(cur, line)
		if n > 1 {
			r := k.compare(prev, cur)
			if r > 0 || o.unique && r == 0 {
				if o.check == checkDiagnose {
					var b bytes.Buffer
					fmt.Fprintf(&b, "%s: %s:%d: disorder: ", inv.ShortName(), name, n)
					b.Write(line)
					b.WriteByte(o.eol)
					_, _ = inv.Stderr.Write(b.Bytes())
				}
				return applet.Exit(1)
			}
		}
		prev, cur = cur, prev
	}
}
