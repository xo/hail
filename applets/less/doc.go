package less

import (
	"bytes"
	"errors"
	"io"
	"slices"

	"github.com/xo/hail/applet"
)

// chunk is the most bytes that one read of an input takes.
const chunk = 64 << 10

// doc is one input that less shows: a file or the standard input. It keeps
// every byte that it read, so that less can go back through a pipe, as less
// does by default without -B.
type doc struct {
	// name is the name of the file as the user gave it, or "" for the
	// standard input.
	name string
	r    io.Reader
	// closer closes a file that less opened, or is nil.
	closer io.Closer
	// filtered is the program whose output less shows, or nil.
	filtered Filtered
	data     []byte
	// eof is true after a read gave the end of the input, and err holds
	// an error of a read.
	eof bool
	err error
	// lines holds the offset of the start of each line found so far, and
	// scanned the count of bytes that were searched for newlines.
	lines   []int64
	scanned int64
	// top is the position of the top of the screen when less left the
	// file, or -1.
	top int64
	// known is the size of a regular file when less opened it, or -1.
	known int64
	// pipe is true for an input whose size is not known before its end,
	// such as the standard input.
	pipe bool
	// pending is a read of a pipe on a task of its own, so that less can
	// wait for a key or for the end of its context at the same time.
	pending *readTask
	// wait waits for the read t to end, and returns false when less must
	// stop to wait, for Ctrl-C or for the end of its context. A doc
	// without wait reads a pipe as a file.
	wait func(t *readTask) bool
}

// readTask is one read of a doc on a task of its own.
type readTask struct {
	task *applet.Task
	buf  []byte
	n    int
	err  error
}

// startRead starts a read of one chunk on a task of its own.
func (d *doc) startRead() {
	t := &readTask{buf: make([]byte, chunk)}
	r := d.r
	t.task = applet.Go(func() { t.n, t.err = r.Read(t.buf) })
	d.pending = t
}

// finishRead takes the result of the read that startRead started, after
// it ended. It reports whether the read gave bytes.
func (d *doc) finishRead() bool {
	t := d.pending
	d.pending = nil
	if err := t.task.Wait(); err != nil {
		// a panic of the read ends the applet, as a panic in Run does
		panic(err)
	}
	d.data = append(d.data, t.buf[:t.n]...)
	switch {
	case errors.Is(t.err, io.EOF):
		d.eof = true
	case t.err != nil:
		d.err = t.err
	}
	return t.n > 0
}

// endRead waits for the read of a pipe that less started, when it ended.
// A read that still waits for the pipe cannot be stopped, and its task
// ends when the pipe gives bytes or closes, after the applet (W83).
func (d *doc) endRead() {
	if d.pending == nil {
		return
	}
	select {
	case <-d.pending.task.Done():
		_ = d.pending.task.Wait()
	default:
	}
}

// newDoc returns a doc that reads r.
func newDoc(name string, r io.Reader, closer io.Closer, pipe bool) *doc {
	return &doc{name: name, r: r, closer: closer, lines: []int64{0}, top: -1, known: -1, pipe: pipe}
}

// close closes the file of d, when less opened it. It returns the status of
// the program that filters d, or 0.
func (d *doc) close() int {
	if d.closer != nil {
		_ = d.closer.Close()
		d.closer = nil
	}
	if d.filtered != nil {
		return d.filtered.Close()
	}
	return 0
}

// readMore reads one more chunk. It returns false at the end of the input
// or after an error.
func (d *doc) readMore() bool {
	if d.pipe && d.wait != nil && (d.pending != nil || !d.eof && d.err == nil) {
		if d.pending == nil {
			d.startRead()
		}
		if !d.wait(d.pending) {
			return false
		}
		return d.finishRead()
	}
	if d.pending != nil {
		return d.finishRead()
	}
	if d.eof || d.err != nil {
		return false
	}
	buf := make([]byte, chunk)
	n, err := d.r.Read(buf)
	d.data = append(d.data, buf[:n]...)
	switch {
	case errors.Is(err, io.EOF):
		d.eof = true
	case err != nil:
		d.err = err
	}
	// A reader that gives neither bytes nor an error is read again by a
	// later call, and not in a loop here.
	return n > 0
}

// fill reads until the data holds n bytes, or until the end.
func (d *doc) fill(n int64) {
	for int64(len(d.data)) < n && d.readMore() {
	}
}

// size returns the size of the input, and whether it is known: always for
// a regular file, and for another input only after its end.
func (d *doc) size() (int64, bool) {
	if d.eof || d.err != nil {
		return int64(len(d.data)), true
	}
	if d.known >= 0 {
		return max(d.known, int64(len(d.data))), true
	}
	return 0, false
}

// atEnd reports whether pos is at or past the end of the input. It reads
// as much as it needs to know.
func (d *doc) atEnd(pos int64) bool {
	d.fill(pos + 1)
	return pos >= int64(len(d.data))
}

// lineEnd returns the offset of the newline of the line that starts at
// start, or the end of the data when the last line has none, and the
// offset of the next line.
func (d *doc) lineEnd(start int64) (end, next int64) {
	for {
		if i := bytes.IndexByte(d.data[start:], '\n'); i >= 0 {
			return start + int64(i), start + int64(i) + 1
		}
		if !d.readMore() {
			n := int64(len(d.data))
			return n, n
		}
	}
}

// lineStart returns the start of the line that holds the offset pos.
func (d *doc) lineStart(pos int64) int64 {
	pos = min(pos, int64(len(d.data)))
	if pos == 0 {
		return 0
	}
	return int64(bytes.LastIndexByte(d.data[:pos], '\n') + 1)
}

// scan finds the starts of the lines up to the offset pos.
func (d *doc) scan(pos int64) {
	pos = min(pos, int64(len(d.data)))
	for d.scanned < pos {
		i := bytes.IndexByte(d.data[d.scanned:pos], '\n')
		if i < 0 {
			d.scanned = pos
			break
		}
		d.scanned += int64(i) + 1
		d.lines = append(d.lines, d.scanned)
	}
}

// lineNumber returns the number of the line that holds the offset pos,
// from 1.
func (d *doc) lineNumber(pos int64) int {
	d.scan(pos)
	i, found := slices.BinarySearch(d.lines, pos)
	if found {
		return i + 1
	}
	return i
}

// lineOffset returns the start of the line n, from 1, and false when the
// input has fewer lines. It reads as much as it needs.
func (d *doc) lineOffset(n int) (int64, bool) {
	for {
		d.scan(int64(len(d.data)))
		if n-1 < len(d.lines) {
			start := d.lines[n-1]
			if start < int64(len(d.data)) || n == 1 {
				return start, true
			}
		}
		if !d.readMore() {
			return 0, false
		}
	}
}

// lineCount returns the count of lines of the whole input. It reads the
// whole input.
func (d *doc) lineCount() int {
	for d.readMore() {
	}
	d.scan(int64(len(d.data)))
	n := len(d.lines)
	if d.lines[n-1] == int64(len(d.data)) {
		n--
	}
	return n
}

// lastLine returns the start of the last line, and false when the input is
// empty. It reads the whole input.
func (d *doc) lastLine() (int64, bool) {
	for d.readMore() {
	}
	return d.bufferedLastLine()
}

// bufferedLastLine returns the start of the last line that less read so
// far, and false when it read nothing.
func (d *doc) bufferedLastLine() (int64, bool) {
	n := int64(len(d.data))
	if n == 0 {
		return 0, false
	}
	return d.lineStart(n - 1), true
}

// blank reports whether the line that starts at start is empty.
func (d *doc) blank(start int64) bool {
	end, _ := d.lineEnd(start)
	return end == start || end == start+1 && d.data[start] == '\r'
}
