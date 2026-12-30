package parallel

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// defaultBlock is the size of a block when --block does not give one.
const defaultBlock = 1 << 20

// pipeBuffer is what a pipe holds. A job that reads less than its input, and
// leaves more than this, ends the writer of its input with SIGPIPE.
const pipeBuffer = 64 * 1024

// block is the input of a job of --pipe or --pipe-part.
type block struct {
	header []byte
	data   []byte
	// file holds the part of length bytes from off, for --pipe-part.
	file     vfs.File
	off, len int64
	// name is the temporary file or the named pipe of --cat and --fifo.
	name string
}

// reader returns a reader of the block, and its length.
func (b *block) reader() (io.Reader, int64) {
	var body io.Reader = bytes.NewReader(b.data)
	n := int64(len(b.data))
	if b.file != nil {
		body, n = io.NewSectionReader(b.file.(io.ReaderAt), b.off, b.len), b.len
	}
	if len(b.header) == 0 {
		return body, n
	}
	return io.MultiReader(bytes.NewReader(b.header), body), n + int64(len(b.header))
}

// records finds the borders between records.
type records struct {
	// end and start are the texts at the border, both the two together,
	// and re the regular expression of --regexp, whose first group is the end of a record.
	end, start []byte
	both       []byte
	re         *regexp.Regexp
	// lines is the number of lines of a record, or 0.
	lines int
}

// newRecords returns the borders that the options o give.
func newRecords(o *options) (*records, error) {
	r := &records{}
	end := o.recEnd
	if !o.recEndSet && !o.recStartSet {
		end = "\n"
	}
	r.end, r.start, r.both = []byte(end), []byte(o.recStart), []byte(end+o.recStart)
	if o.maxLinesSet {
		r.lines = max(o.maxLines, 1)
	}
	if o.recRegexp && end+o.recStart != "" {
		re, err := userRegexp("(" + end + ")(?:" + o.recStart + ")")
		if err != nil {
			return nil, err
		}
		r.re = re
	}
	return r, nil
}

// none reports whether there are no borders, as after an empty --recend.
func (r *records) none() bool {
	return r.re == nil && len(r.end)+len(r.start) == 0
}

// one returns the first border in b after the position from, or -1.
func (r *records) one(b []byte, from int) int {
	if r.none() {
		if from+1 > len(b) {
			return -1
		}
		return from + 1
	}
	if r.re != nil {
		for at := max(from, 0); at <= len(b); {
			m := r.re.FindSubmatchIndex(b[at:])
			if m == nil {
				return -1
			}
			if at+m[3] > from {
				return at + m[3]
			}
			at += max(m[1], 1)
		}
		return -1
	}
	at := max(from, 0)
	for {
		i := bytes.Index(b[at:], r.both)
		if i < 0 {
			return -1
		}
		if at+i+len(r.end) > from {
			return at + i + len(r.end)
		}
		at += i + 1
	}
}

// next returns the border at the end of the record that starts at from, or
// -1.
func (r *records) next(b []byte, from int) int {
	for range max(r.lines, 1) {
		if from = r.one(b, from); from < 0 {
			return -1
		}
	}
	return from
}

// last returns the last border in b, or 0.
func (r *records) last(b []byte) int {
	if r.none() {
		return len(b)
	}
	if r.lines <= 1 && r.re == nil {
		i := bytes.LastIndex(b, r.both)
		if i < 0 {
			return 0
		}
		return i + len(r.end)
	}
	at := 0
	for {
		n := r.next(b, at)
		if n < 0 {
			return at
		}
		at = n
	}
}

// strip removes the borders in b, for --rrs.
func (r *records) strip(b []byte) []byte {
	if r.none() {
		return b
	}
	if r.re != nil {
		return r.re.ReplaceAll(b, nil)
	}
	b = bytes.TrimPrefix(b, r.start)
	b = bytes.TrimSuffix(b, r.end)
	return bytes.ReplaceAll(b, r.both, nil)
}

// splitter gives the blocks of --pipe.
type splitter struct {
	p   *run
	rec *records
	// size is the size of a block, or 0 for the whole input in parts
	// blocks. count is the number of the records of -N, or 0.
	size  int64
	parts int
	count int
	wait  time.Duration

	header []byte
	buf    []byte
	end    bool
	begun  bool
}

// blockSize reads the value of --block. A negative number is the number of
// the blocks of each slot.
func blockSize(v string) (size int64, parts int, err error) {
	if v == "" {
		return defaultBlock, 0, nil
	}
	n, err := parseSize(v)
	if err != nil || n == 0 || n < -maxInt || n > maxBlock {
		return 0, 0, &usageError{fmt.Sprintf("the value %q of --block is not a size", v)}
	}
	if n < 0 {
		return 0, int(-n), nil
	}
	return n, 0, nil
}

// maxBlock is the largest block.
const maxBlock = 1 << 40

// newSplitter returns the splitter of the standard input.
func (p *run) newSplitter() (*splitter, error) {
	s := &splitter{p: p}
	var err error
	if s.rec, err = newRecords(p.o); err != nil {
		return nil, err
	}
	if s.size, s.parts, err = blockSize(p.o.block); err != nil {
		return nil, err
	}
	if p.o.maxArgsSet {
		s.count = max(p.o.maxArgs, 1)
	}
	if p.o.blockTimeout != "" {
		if s.wait, err = durationValue("--block-timeout", p.o.blockTimeout); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// fill reads until the buffer holds n bytes or the input ends. It can read up
// to more bytes above n. It returns false when --block-timeout ended the
// wait.
func (s *splitter) fill(n, more int64) (bool, error) {
	if s.p.in == nil {
		s.end = true
	}
	var stop chan struct{}
	if s.wait > 0 && !s.end {
		stop = make(chan struct{})
		ctx, cancel := context.WithCancel(s.p.ctx)
		t := applet.Go(func() {
			if s.p.inv.Sleep(ctx, s.wait) == nil {
				close(stop)
			}
		})
		defer func() {
			cancel()
			_ = t.Wait()
		}()
	}
	for int64(len(s.buf)) < n && !s.end {
		// The buffer grows with what comes, and not at once to n.
		want := min(n-int64(len(s.buf)), max(int64(len(s.buf)), pipeBuffer)) + more
		s.buf = append(s.buf, make([]byte, want)...)
		at := len(s.buf) - int(want)
		var got int
		var err error
		stopped := false
		if stop != nil {
			got, stopped, err = s.p.inv.ReadInput(s.buf[at:], stop)
		} else {
			got, err = s.p.in.Read(s.buf[at:])
		}
		s.buf = s.buf[:at+got]
		switch {
		case stopped:
			return false, nil
		case errors.Is(err, io.EOF):
			s.end = true
		case err != nil:
			return false, fmt.Errorf("reading the standard input: %w", plainError{err})
		}
	}
	return true, nil
}

// readHeader takes the header of --header off the start of the input.
func (s *splitter) readHeader() error {
	if !s.p.o.headerSet {
		return nil
	}
	size := int64(pipeBuffer)
	for {
		if _, err := s.fill(size, 0); err != nil {
			return err
		}
		n, err := headerEnd(s.p.o.header, s.buf)
		if err != nil {
			return err
		}
		if n >= 0 && (n < len(s.buf) || s.end) || s.end {
			n = max(n, 0)
			s.header = append([]byte{}, s.buf[:n]...)
			s.buf = s.buf[n:]
			return nil
		}
		if size *= 2; size > maxRecord {
			return errors.New("the header is too long")
		}
	}
}

// headerEnd returns the length of the header h at the start of b, or -1.
func headerEnd(h string, b []byte) (int, error) {
	if h == ":" {
		h = "1"
	}
	if n, err := strconv.Atoi(h); err == nil {
		at := 0
		for range n {
			i := bytes.IndexByte(b[at:], '\n')
			if i < 0 {
				return -1, nil
			}
			at += i + 1
		}
		return at, nil
	}
	re, err := userRegexp("^(?:" + h + ")")
	if err != nil {
		return 0, err
	}
	m := re.FindIndex(b)
	if m == nil {
		return -1, nil
	}
	return m[1], nil
}

// next returns the next block, or nil at the end.
func (s *splitter) next() (*block, error) {
	if !s.begun {
		s.begun = true
		if err := s.readHeader(); err != nil {
			return nil, err
		}
		if s.parts > 0 {
			if _, err := s.fill(math.MaxInt64, 0); err != nil {
				return nil, err
			}
			n := int64(s.parts) * int64(max(s.p.slotCount(), 1))
			s.size = max((int64(len(s.buf))+n-1)/n, 1)
		}
	}
	for {
		data, err := s.cut()
		if err != nil || data == nil {
			return nil, err
		}
		if s.p.o.skipEmpty && len(bytes.Trim(data, blanks)) == 0 {
			continue
		}
		if s.p.o.removeSep {
			data = s.rec.strip(data)
		}
		return &block{header: s.header, data: data}, nil
	}
}

// take takes n bytes off the start of the buffer.
func (s *splitter) take(n int) []byte {
	data := bytes.Clone(s.buf[:n])
	s.buf = append(s.buf[:0], s.buf[n:]...)
	return data
}

// cut returns the data of the next block, or nil at the end.
func (s *splitter) cut() ([]byte, error) {
	if s.count > 0 {
		return s.cutCount()
	}
	for {
		full, err := s.fill(s.size, 0)
		if err != nil {
			return nil, err
		}
		if len(s.buf) == 0 {
			if s.end {
				return nil, nil
			}
			continue // --block-timeout with nothing to give
		}
		part := s.buf[:min(int64(len(s.buf)), s.size)]
		atEnd := s.end && len(part) == len(s.buf)
		if atEnd && s.rec.lines <= 1 {
			return s.take(len(part)), nil
		}
		if n := s.rec.last(part); n > 0 {
			return s.take(n), nil
		}
		if atEnd {
			return s.take(len(part)), nil
		}
		if !full {
			continue
		}
		size := min(int64(math.Ceil(float64(s.size)*1.3+1)), maxBlock)
		if size == s.size {
			return nil, errors.New("a record is too long")
		}
		s.p.warn("A record was longer than %d. Increasing to --blocksize %d.", s.size, size)
		s.size = size
	}
}

// cutCount returns the data of the next records of -N.
func (s *splitter) cutCount() ([]byte, error) {
	at, seen := 0, 0
	for {
		for seen < s.count {
			n := s.rec.next(s.buf, at)
			if n < 0 || n == len(s.buf) && !s.end && len(s.rec.start) > 0 {
				break
			}
			at = n
			seen++
		}
		if seen == s.count {
			return s.take(at), nil
		}
		if s.end {
			if len(s.buf) == 0 {
				return nil, nil
			}
			return s.take(len(s.buf)), nil
		}
		before := len(s.buf)
		if _, err := s.fill(int64(len(s.buf))+1, pipeBuffer); err != nil {
			return nil, err
		}
		if len(s.buf) == before && !s.end && at > 0 {
			return s.take(at), nil // --block-timeout with some records
		}
	}
}

// parter gives the blocks of --pipe-part.
type parter struct {
	p      *run
	rec    *records
	files  []string
	size   int64
	parts  int
	header []byte
	file   vfs.File
	at     int64
	length int64
	block  int64
}

// newParter returns the parter of the files.
func (p *run) newParter(files []string) (*parter, error) {
	s := &parter{p: p, files: files}
	var err error
	if s.rec, err = newRecords(p.o); err != nil {
		return nil, err
	}
	s.size, s.parts, err = blockSize(p.o.block)
	return s, err
}

// open opens the next file, and returns false when there is none.
func (s *parter) open() (bool, error) {
	if len(s.files) == 0 {
		return false, nil
	}
	name := s.files[0]
	s.files = s.files[1:]
	f, err := s.p.inv.Open(name)
	if err != nil {
		return false, cannotOpen(name, err)
	}
	s.p.closers = append(s.p.closers, f)
	fi, err := f.Stat()
	_, ok := f.(io.ReaderAt)
	if err != nil || !fi.Mode().IsRegular() || !ok {
		return false, fmt.Errorf("--pipe-part needs a regular file, and %q is not one", name)
	}
	s.file, s.length, s.at, s.header = f, fi.Size(), 0, nil
	if s.p.o.headerSet {
		b, err := s.read(0, 1<<20)
		if err != nil {
			return false, err
		}
		n, err := headerEnd(s.p.o.header, b)
		if err != nil {
			return false, err
		}
		s.header = b[:max(n, 0)]
		s.at = int64(len(s.header))
	}
	s.block = s.size
	if s.parts > 0 {
		n := int64(s.parts) * int64(max(s.p.slotCount(), 1))
		s.block = max((s.length-s.at+n-1)/n, 1)
	}
	return true, nil
}

// read reads up to n bytes of the file at the position at.
func (s *parter) read(at, n int64) ([]byte, error) {
	b := make([]byte, max(min(n, s.length-at), 0))
	got, err := io.ReadFull(io.NewSectionReader(s.file.(io.ReaderAt), at, int64(len(b))), b)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, fmt.Errorf("reading the file of --pipe-part: %w", plainError{err})
	}
	return b[:got], nil
}

// next returns the next block, or nil at the end.
func (s *parter) next() (*block, error) {
	for s.file == nil || s.at >= s.length {
		if ok, err := s.open(); err != nil || !ok {
			return nil, err
		}
	}
	end, err := s.border(s.at + s.block)
	if err != nil {
		return nil, err
	}
	b := &block{header: s.header, file: s.file, off: s.at, len: end - s.at}
	s.at = end
	if s.p.o.removeSep {
		if b.len > maxRecord {
			return nil, errors.New("--rrs needs a block of at most 64M")
		}
		data, err := s.read(b.off, b.len)
		if err != nil {
			return nil, err
		}
		return &block{header: s.header, data: s.rec.strip(data)}, nil
	}
	return b, nil
}

// border returns the first border at or after the position at, or the end of
// the file.
func (s *parter) border(at int64) (int64, error) {
	if at >= s.length || s.rec.none() {
		return min(at, s.length), nil
	}
	for size := int64(pipeBuffer); ; size *= 4 {
		b, err := s.read(at, size)
		if err != nil {
			return 0, err
		}
		if n := s.rec.one(b, -1); n >= 0 {
			return at + int64(n), nil
		}
		if int64(len(b)) < size {
			return s.length, nil
		}
		if size > maxRecord {
			return 0, errors.New("a record is too long")
		}
	}
}

// feeder is what gives a job its block.
type feeder struct {
	size int64
	// task writes to the named pipe, or is nil. jobEnded tells it that the job
	// ended.
	task     *applet.Task
	jobEnded context.CancelFunc
	in       io.Reader
}

// feed gives the job j its block through child.
func (p *run) feed(j *job, child *applet.Invocation) (*feeder, error) {
	in, n := j.block.reader()
	f := &feeder{size: n}
	switch {
	case p.o.cat:
		c, err := p.tempCapture("", false)
		if err != nil {
			return nil, err
		}
		j.block.name, j.extra = c.name, c
		if _, err := io.Copy(c.file, in); err != nil {
			return nil, fmt.Errorf("writing a temporary file: %w", plainError{err})
		}
		_ = c.file.Close()
		c.file = nil
	case p.o.fifo:
		name, err := p.makeFifo()
		if err != nil {
			return nil, err
		}
		j.block.name, j.extra = name, &capture{inv: p.inv, name: name, done: func() {}}
		p.temps.add(j.extra)
		ctx, cancel := context.WithCancel(context.WithoutCancel(p.ctx))
		f.jobEnded = cancel
		f.task = applet.Go(func() {
			w, err := p.openFifo(ctx, name)
			if err != nil {
				return
			}
			_, _ = io.Copy(&fifoWriter{w: w, inv: p.inv}, in)
			_ = w.Close()
		})
	default:
		f.in = in
		child.Stdin = in
	}
	child.Env = p.jobEnv(j)
	return f, nil
}

// fed ends the input of the job j after its end.
func (p *run) fed(j *job, f *feeder, child *applet.Invocation) {
	j.sent = f.size
	switch {
	case f.task != nil:
		f.jobEnded()
		<-f.task.Done()
	case f.in != nil && j.startErr == nil:
		// The bytes that the job did not read are what its input still
		// holds.
		left, _ := io.CopyN(io.Discard, child.Stdin, pipeBuffer+1)
		if left > pipeBuffer && j.res.Status == 0 {
			j.res = applet.Killed(applet.SIGPIPE)
		}
	}
	j.extra.remove()
	j.extra = nil
}

// openFifo opens the named pipe name to write, when a job opened it to read, and
// gives up after the end of ctx. It does not wait in the open for the reader. On
// OpenBSD, a job then sometimes got no data, or the run never ended (W339).
func (p *run) openFifo(ctx context.Context, name string) (vfs.File, error) {
	for pause := time.Millisecond; ; pause = min(2*pause, 20*time.Millisecond) {
		w, err := p.inv.OpenFile(name, vfs.O_WRONLY|vfs.O_NONBLOCK, 0)
		if !errors.Is(err, syscall.ENXIO) {
			return w, err
		}
		if p.inv.Sleep(ctx, pause) != nil {
			return nil, err
		}
	}
}

// fifoWriter writes to a named pipe that openFifo opened. Without a poller, as
// on macOS and under TinyGo, a write to a full pipe fails with EAGAIN, and
// fifoWriter then tries again until the job reads or closes the pipe.
type fifoWriter struct {
	w   io.Writer
	inv *applet.Invocation
}

func (f *fifoWriter) Write(b []byte) (int, error) {
	const first, last = 100 * time.Microsecond, 5 * time.Millisecond
	done, pause := 0, first
	for {
		n, err := f.w.Write(b[done:])
		if n > 0 {
			done, pause = done+n, first
		}
		switch {
		case done == len(b):
			return done, err
		case err == nil && n > 0:
			// A file of TinyGo returns after a part of the bytes.
			continue
		case !errors.Is(err, syscall.EAGAIN):
			return done, cmp.Or(err, io.ErrShortWrite)
		}
		if err := f.inv.Sleep(context.Background(), pause); err != nil {
			return done, err
		}
		pause = min(2*pause, last)
	}
}

// makeFifo makes a named pipe for --fifo.
func (p *run) makeFifo() (string, error) {
	for range tempTries {
		name := p.temp + "/par" + randomText(8)
		fsys, rel, err := p.inv.Resolve(name)
		if err == nil {
			err = vfs.Mkfifo(fsys, rel, 0o600)
		}
		if err == nil {
			return name, nil
		}
		if !isExist(err) {
			return "", fmt.Errorf("making a named pipe in %q: %w", p.temp, plainError{err})
		}
	}
	return "", fmt.Errorf("making a named pipe in %q: no name is free", p.temp)
}

// nativeName returns the name in the form that a program gets. A program of
// Windows does not know a path of the shell, such as /tmp/x.
func (p *run) nativeName(name string) string {
	fsys, _, err := p.inv.Resolve(name)
	if !onWindows || err != nil || !vfs.IsOS(fsys) {
		return name
	}
	return strings.ReplaceAll(vfs.HostMSYS().Native(p.inv.Abs(name)), `\`, "/")
}
