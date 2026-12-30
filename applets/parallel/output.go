package parallel

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// capture is a file that holds one output of a job. The job writes to the
// file itself, so a process that the job left behind does not hold parallel,
// and what that process writes after the end of the job goes nowhere.
type capture struct {
	inv  *applet.Invocation
	name string
	// file is the open file, or nil after rest.
	file vfs.File
	// done says that a signal no longer removes the file.
	done func()
	// keep is true for a file that stays, as for --results.
	keep bool
	// gone is true when the file has no name any more.
	gone bool
	// size is the number of bytes of the output, after end.
	size int64
	// text holds a small output after rest.
	text []byte
	// temps lists the file while it has a name.
	temps *tempFiles
}

// tempFiles lists the temporary files that have a name, so that an end after
// a signal removes them.
type tempFiles struct {
	mu    sync.Mutex
	files map[*capture]struct{}
}

// add adds c to the list.
func (t *tempFiles) add(c *capture) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.files == nil {
		t.files = map[*capture]struct{}{}
	}
	t.files[c], c.temps = struct{}{}, t
}

// drop takes c off the list, and reports whether it was there.
func (t *tempFiles) drop(c *capture) bool {
	if t == nil {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	_, ok := t.files[c]
	delete(t.files, c)
	return ok
}

// clear removes every file of the list.
func (t *tempFiles) clear() {
	t.mu.Lock()
	defer t.mu.Unlock()
	for c := range t.files {
		_ = removeFile(c.inv, c.name)
		c.done()
	}
	clear(t.files)
}

// tempDir returns the folder of the temporary files.
func (p *run) tempDir() string {
	if p.o.tmpDir != "" {
		return strings.TrimRight(p.o.tmpDir, "/")
	}
	dir := strings.TrimRight(p.inv.Env.Get("TMPDIR"), "/")
	if fi, err := p.inv.Stat(dir); dir == "" || err != nil || !fi.IsDir() {
		return "/tmp"
	}
	return dir
}

// tempTries is the most names that tempCapture tries.
const tempTries = 100

// tempCapture makes a temporary file. nameless says that nothing needs the
// name of the file, so that it goes away with the process.
func (p *run) tempCapture(end string, nameless bool) (*capture, error) {
	for range tempTries {
		name := p.temp + "/par" + randomText(8) + end
		f, done, err := p.inv.OpenUnfinished(name, vfs.O_RDWR|vfs.O_CREATE|vfs.O_EXCL|vfs.O_APPEND, 0o600)
		if err == nil {
			c := &capture{inv: p.inv, name: name, file: f, done: done}
			if nameless && removeFile(p.inv, name) == nil {
				c.gone = true
				done()
				return c, nil
			}
			p.temps.add(c)
			return c, nil
		}
		if !isExist(err) {
			return nil, fmt.Errorf("making a temporary file in %q: %w", p.temp, plainError{err})
		}
	}
	return nil, fmt.Errorf("making a temporary file in %q: no name is free", p.temp)
}

// randomText returns n random letters and digits.
func randomText(n int) string {
	const letters = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	b := make([]byte, n)
	for i := range b {
		b[i] = letters[rand.IntN(len(letters))]
	}
	return string(b)
}

// fileCapture makes the file name, which stays.
func (p *run) fileCapture(name string) (*capture, error) {
	f, err := p.inv.OpenFile(name, vfs.O_RDWR|vfs.O_CREATE|vfs.O_TRUNC, 0o666)
	if err != nil {
		return nil, cannotOpen(name, err)
	}
	return &capture{inv: p.inv, name: name, file: f, done: func() {}, keep: true}, nil
}

// removeFile removes the file name.
func removeFile(inv *applet.Invocation, name string) error {
	fsys, rel, err := inv.Resolve(name)
	if err != nil {
		return err
	}
	return vfs.Remove(fsys, rel)
}

// end reads the size of the output after the end of the job.
func (c *capture) end() {
	if fi, err := c.file.Stat(); err == nil {
		c.size = fi.Size()
	}
}

// restText is the longest output that rest keeps in memory.
const restText = 4096

// rest closes the file until parallel writes the output, so that a job that
// ends before its turn holds no descriptor.
func (c *capture) rest() {
	if c == nil || c.file == nil || c.gone {
		return
	}
	if c.size <= restText && !c.keep {
		var b bytes.Buffer
		if c.writeTo(&b) == nil {
			c.text = b.Bytes()
			c.remove()
			return
		}
	}
	_ = c.file.Close()
	c.file = nil
}

// remove closes the file and removes it, unless it stays.
func (c *capture) remove() {
	if c == nil {
		return
	}
	if c.file != nil {
		_ = c.file.Close()
		c.file = nil
	}
	if c.temps.drop(c) && !c.keep {
		_ = removeFile(c.inv, c.name)
		c.gone = true
	}
	c.done()
}

// writeTo writes the output to w. It reads each part at its place, because
// the job and the processes that it left behind share the position of the
// open file.
func (c *capture) writeTo(w io.Writer) error {
	if c.text != nil {
		_, err := w.Write(c.text)
		return err
	}
	if c.size == 0 {
		return nil
	}
	if c.file == nil {
		f, err := c.inv.Open(c.name)
		if err != nil {
			return fmt.Errorf("reading the output of a job: %w", plainError{err})
		}
		c.file = f
	}
	r, ok := c.file.(io.ReaderAt)
	if !ok {
		return errors.New("reading the output of a job: the file system cannot do it")
	}
	b := make([]byte, min(c.size, 64*1024))
	for at := int64(0); at < c.size; {
		n, err := r.ReadAt(b[:min(int64(len(b)), c.size-at)], at)
		if n > 0 {
			if _, err := w.Write(b[:n]); err != nil {
				return err
			}
			at += int64(n)
		}
		if n == 0 || err != nil && !errors.Is(err, io.EOF) {
			return fmt.Errorf("reading the output of a job: %w", plainError{err})
		}
	}
	return nil
}

// printer writes the outputs of the jobs. The tasks of the jobs call it, so
// that a reader that is slow does not hold the loop of parallel.
type printer struct {
	inv *applet.Invocation
	o   *options

	mu sync.Mutex
	// turn is the number of the next job of -k, and wait holds the jobs
	// that ended before their turn. A nil job writes nothing. live holds the
	// jobs of --line-buffer that run.
	turn int
	wait map[int]*job
	live map[int]*job
	// owner is the job whose line is longer than maxPart, or nil. free
	// tells that it ended.
	owner *liner
	free  *sync.Cond
	// table is the file of --results that holds every job, or nil.
	table *table

	// errMu orders the writes to the standard error. The loop of parallel
	// takes only this lock, and never waits for the standard output.
	errMu sync.Mutex
	// err is the first error of a write.
	err atomic.Pointer[error]
	// off is true after the end of parallel, when no job writes any more.
	off atomic.Bool
}

// newPrinter returns the printer of p.
func newPrinter(inv *applet.Invocation, o *options) *printer {
	out := &printer{inv: inv, o: o, turn: 1, wait: map[int]*job{}, live: map[int]*job{}}
	out.free = sync.NewCond(&out.mu)
	return out
}

// writeError is the error of a write to the standard output.
type writeError struct {
	err error
}

// Error satisfies error.
func (e *writeError) Error() string {
	return e.err.Error()
}

// Unwrap returns the error inside e.
func (e *writeError) Unwrap() error {
	return e.err
}

// stdout is the standard output of parallel. It keeps the first error.
type stdout struct {
	p *printer
}

// Write satisfies io.Writer. The caller holds the lock.
func (w stdout) Write(b []byte) (int, error) {
	if err := w.p.failed(); err != nil {
		return 0, err
	}
	n, err := w.p.inv.Stdout.Write(b)
	if err != nil {
		err = &writeError{err}
		w.p.fail(err)
	}
	return n, err
}

// stderr is the standard error of parallel. An error of a write does not
// stop parallel.
type stderr struct {
	p *printer
}

// Write satisfies io.Writer.
func (w stderr) Write(b []byte) (int, error) {
	w.p.errMu.Lock()
	defer w.p.errMu.Unlock()
	_, _ = w.p.inv.Stderr.Write(b)
	return len(b), nil
}

// failed returns the first error of a write.
func (p *printer) failed() error {
	if e := p.err.Load(); e != nil {
		return *e
	}
	return nil
}

// fail keeps the error err when it is the first.
func (p *printer) fail(err error) {
	if err != nil {
		p.err.CompareAndSwap(nil, &err)
	}
}

// writer returns the output fd.
func (p *printer) writer(fd int) io.Writer {
	if fd == 1 {
		return stdout{p}
	}
	return stderr{p}
}

// text writes s to the standard output.
func (p *printer) text(s string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	_, _ = io.WriteString(stdout{p}, s)
}

// finish writes what the job j left to write. With -k, it writes when all
// jobs before j wrote.
func (p *printer) finish(j *job) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.live, j.seq)
	for _, l := range j.lines {
		if l != nil {
			l.late = true
		}
	}
	if !p.o.keepOrder {
		p.write(j)
		return
	}
	if j.seq != p.turn {
		j.rest()
		p.wait[j.seq] = j
		return
	}
	p.write(j)
	p.advance()
}

// skip says that the job with the number seq writes nothing.
func (p *printer) skip(seq int) {
	if !p.o.keepOrder {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if seq != p.turn {
		p.wait[seq] = nil
		return
	}
	p.advance()
}

// advance gives the turn to the next jobs that ended. The caller holds the
// lock.
func (p *printer) advance() {
	for {
		p.turn++
		j, ok := p.wait[p.turn]
		if !ok {
			break
		}
		delete(p.wait, p.turn)
		if j != nil {
			p.write(j)
		}
	}
	// The job of --line-buffer that has the turn now writes what it kept.
	if j := p.live[p.turn]; j != nil {
		for _, l := range j.lines {
			_ = l.unspill()
		}
	}
}

// flush writes the jobs that ended, though a job before them did not. It
// runs once, after the last job.
func (p *printer) flush() {
	p.mu.Lock()
	defer p.mu.Unlock()
	var seqs []int
	for n, j := range p.wait {
		if j != nil {
			seqs = append(seqs, n)
		}
	}
	slices.Sort(seqs)
	for _, n := range seqs {
		p.write(p.wait[n])
		delete(p.wait, n)
	}
}

// stop ends every write. It takes no lock, because a write that waits for a
// slow reader can hold it.
func (p *printer) stop() {
	p.off.Store(true)
	p.free.Broadcast()
}

// write writes the outputs of j. The caller holds the lock.
func (p *printer) write(j *job) {
	defer j.out.remove()
	defer j.err.remove()
	if j.lines[0] != nil {
		j.lines[0].end()
		j.lines[1].end()
		return
	}
	if p.off.Load() || j.mute {
		return
	}
	if p.table != nil {
		p.fail(p.table.write(stdout{p}, j, p.o))
		return
	}
	line := p.line(j)
	if p.o.verbose > 0 && !j.shown && p.o.results == "" {
		_, _ = io.WriteString(stdout{p}, line.wrap(j.cmd+"\n"))
	}
	switch {
	case p.o.files:
		if j.out != nil {
			_, _ = io.WriteString(stdout{p}, line.prefix+j.out.name+p.o.filesEnd)
		}
	case p.o.results != "":
	case j.text != "":
		_, _ = io.WriteString(stdout{p}, line.wrap(j.text))
	default:
		if j.out != nil {
			p.fail(j.out.writeTo(line.writer(stdout{p})))
		}
		if j.err != nil {
			p.fail(j.err.writeTo(line.writer(stderr{p})))
		}
	}
}

// decor holds what parallel writes at the start and the end of a line.
type decor struct {
	prefix, suffix string
}

// line returns the decoration of the lines of j.
func (p *printer) line(j *job) decor {
	var d decor
	if p.o.tag {
		d.prefix = j.tag + "\t"
	}
	switch {
	case p.o.colorFailed && j.failed():
		d.prefix, d.suffix = "\x1b[48;5;196;38;5;231m\x1b[K"+d.prefix, "\x1b[m"
	case p.o.color:
		d.prefix, d.suffix = jobColor(j.seq)+"\x1b[K"+d.prefix, "\x1b[m"
	}
	return d
}

// jobColor returns the sequence of the colors of the job n. The background is
// a color of the cube of 6x6x6 colors, and the text is black or white.
func jobColor(n int) string {
	c := (n*89 + 40) % 216 // 89 has no factor in common with 216
	r, g, b := c/36, c/6%6, c%6
	text := 231
	if 2*r+5*g+b > 20 {
		text = 16
	}
	return fmt.Sprintf("\x1b[48;5;%d;38;5;%dm", 16+c, text)
}

// wrap returns the text s with the decoration on each line.
func (d decor) wrap(s string) string {
	var b strings.Builder
	_, _ = io.WriteString(d.writer(&b), s)
	return b.String()
}

// writer returns a writer that decorates each line that goes to w.
func (d decor) writer(w io.Writer) io.Writer {
	if d == (decor{}) {
		return w
	}
	return &decorWriter{d: d, w: w}
}

// decorWriter writes the decoration of each line.
type decorWriter struct {
	d  decor
	w  io.Writer
	in bool // inside a line
}

// Write satisfies io.Writer.
func (w *decorWriter) Write(b []byte) (int, error) {
	var out bytes.Buffer
	for rest := b; len(rest) > 0; {
		if !w.in {
			out.WriteString(w.d.prefix)
			w.in = true
		}
		n := bytes.IndexByte(rest, '\n')
		if n < 0 {
			out.Write(rest)
			break
		}
		out.Write(rest[:n])
		out.WriteString(w.d.suffix)
		out.WriteByte('\n')
		rest, w.in = rest[n+1:], false
	}
	if _, err := w.w.Write(out.Bytes()); err != nil {
		return 0, err
	}
	return len(b), nil
}

// maxPart is the longest part of a line that a job of --line-buffer keeps in
// memory. A longer line goes out at once, and the other jobs wait for its
// end.
const maxPart = 1 << 20

// liner is an output of a job of --line-buffer. It writes each full line.
type liner struct {
	p *printer
	j *job
	// part holds the start of a line.
	part []byte
	n    int64
	w    io.Writer
	// spill holds what the job wrote before its turn, for -k.
	spill *capture
	open  func() (*capture, error)
	// late is true after the end of the job.
	late bool
}

// liners gives j the outputs of --line-buffer.
func (p *run) liners(j *job) {
	for i := range j.lines {
		j.lines[i] = &liner{
			p: p.out, j: j, w: p.out.line(j).writer(p.out.writer(i + 1)),
			open: func() (*capture, error) { return p.tempCapture("", false) },
		}
	}
	p.out.mu.Lock()
	defer p.out.mu.Unlock()
	p.out.live[j.seq] = j
}

// Write satisfies io.Writer.
func (l *liner) Write(b []byte) (int, error) {
	p := l.p
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.off.Load() || l.late {
		return 0, io.ErrClosedPipe
	}
	l.n += int64(len(b))
	if p.o.keepOrder && l.j.seq != p.turn {
		if l.spill == nil {
			c, err := l.open()
			if err != nil {
				p.fail(err)
				return 0, err
			}
			l.spill = c
		}
		n, err := l.spill.file.Write(b)
		p.fail(err)
		return n, err
	}
	if err := l.unspill(); err != nil {
		return 0, err
	}
	return len(b), l.emit(b)
}

// unspill writes what the job wrote before its turn. The caller holds the
// lock.
func (l *liner) unspill() error {
	if l.spill == nil {
		return nil
	}
	c := l.spill
	l.spill = nil
	defer c.remove()
	if c.file != nil {
		c.end()
	}
	err := c.writeTo(writerFunc(l.emit))
	l.p.fail(err)
	return err
}

// writerFunc is a function that writes.
type writerFunc func(b []byte) error

// Write satisfies io.Writer.
func (f writerFunc) Write(b []byte) (int, error) {
	if err := f(b); err != nil {
		return 0, err
	}
	return len(b), nil
}

// own waits until no other output writes a long line. The caller holds the
// lock, which own gives up while it waits.
func (l *liner) own() {
	for l.p.owner != nil && l.p.owner != l && !l.p.off.Load() {
		l.p.free.Wait()
	}
}

// release lets the other outputs write after a long line.
func (l *liner) release() {
	if l.p.owner == l {
		l.p.owner = nil
		l.p.free.Broadcast()
	}
}

// emit writes the full lines of b and keeps the rest. The caller holds the
// lock.
func (l *liner) emit(b []byte) error {
	n := bytes.LastIndexByte(b, '\n') + 1
	if n == 0 && l.p.owner != l && len(l.part)+len(b) <= maxPart {
		l.part = append(l.part, b...)
		return nil
	}
	l.own()
	if len(l.part) > 0 {
		if _, err := l.w.Write(l.part); err != nil {
			return err
		}
		l.part = l.part[:0]
	}
	if n == 0 {
		// The line is long. It goes out, and no other line comes before
		// its end.
		l.p.owner = l
		_, err := l.w.Write(b)
		return err
	}
	if _, err := l.w.Write(b[:n]); err != nil {
		return err
	}
	l.part = append(l.part, b[n:]...)
	l.release()
	return nil
}

// end writes the last line of the job, which can lack its newline. The caller
// holds the lock.
func (l *liner) end() {
	if !l.p.off.Load() {
		_ = l.unspill()
		if len(l.part) > 0 {
			l.own()
			_, _ = l.w.Write(l.part)
			l.part = nil
		}
	}
	l.spill.remove()
	l.release()
}
