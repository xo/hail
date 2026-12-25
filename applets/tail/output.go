package tail

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"syscall"

	"github.com/xo/hail/applet"
)

// bufSize is the size of a read.
const bufSize = 64 * 1024

// tailer writes the parts of the files.
type tailer struct {
	inv *applet.Invocation
	o   *options
	out *bufio.Writer
	// first is true until tail writes its first header.
	first bool
	// result is how tail ends after a write error.
	result applet.Result
}

// writeError is an error of a write to the standard output, which ends
// tail.
type writeError struct {
	err error
}

func (e *writeError) Error() string {
	return e.err.Error()
}

// header writes the line that names a file.
func (t *tailer) header(display string) {
	if !t.first {
		t.out.WriteByte('\n')
	}
	t.first = false
	t.out.WriteString("==> " + t.inv.QuoteFile(display) + " <==\n")
}

// files writes the part of each file and follows them when asked. It
// returns the status, or -1 after a write error, with the result in
// t.result.
func (t *tailer) files(ctx context.Context, names []string) int {
	o := t.o
	if o.count == 0 && !o.fromStart && o.follow == followNone {
		return 0
	}
	status := 0
	var watched []*watch
	for _, name := range names {
		if ctx.Err() != nil {
			return status
		}
		w, err := t.file(ctx, name)
		var we *writeError
		switch {
		case errors.As(err, &we):
			t.result = t.inv.WriteError(we.err)
			return -1
		case err != nil:
			status = 1
		}
		if w != nil {
			watched = append(watched, w)
		}
	}
	if o.follow == followNone {
		return status
	}
	if err := t.out.Flush(); err != nil {
		t.result = t.inv.WriteError(err)
		return -1
	}
	st, err := t.followAll(ctx, watched)
	var we *writeError
	if errors.As(err, &we) {
		t.result = t.inv.WriteError(we.err)
		return -1
	}
	return max(status, st)
}

// display returns the name of the file name in messages and headers.
func display(name string) string {
	if name == "-" {
		return "standard input"
	}
	return name
}

// file writes the part of the file name, or of the standard input for
// "-". It writes each error that is not a write error itself. With -f it
// returns what tail follows of the file.
func (t *tailer) file(ctx context.Context, name string) (*watch, error) {
	inv := t.inv
	disp := display(name)
	var r io.Reader
	var f fs.File
	if name == "-" {
		r = inv.Stdin
		if c, ok := r.(fs.File); ok {
			f = c
		}
	} else {
		vf, err := inv.Open(name)
		if err != nil {
			_ = t.out.Flush()
			inv.Errorf("cannot open %s for reading: %s", inv.QuoteAlways(name), applet.ErrorText(err))
			if t.o.follow != followNone {
				return t.missing(name, err), err
			}
			return nil, err
		}
		f, r = vf, vf
	}
	var fi fs.FileInfo
	if f != nil {
		fi, _ = f.Stat()
	}
	if t.o.headers > 0 {
		t.header(disp)
	}
	if fi != nil && fi.IsDir() {
		err := &fs.PathError{Op: "read", Path: name, Err: syscall.EISDIR}
		inv.Errorf("error reading %s: %s", inv.QuoteAlways(disp), applet.ErrorText(err))
		if name != "-" {
			f.Close()
		}
		if t.o.follow != followNone {
			return t.dir(name, fi), err
		}
		return nil, err
	}
	pos, err := t.copy(ctx, r, fi)
	var we *writeError
	if err != nil && !errors.As(err, &we) {
		inv.Errorf("error reading %s: %s", inv.QuoteAlways(disp), applet.ErrorText(err))
	}
	if t.o.follow == followNone || err != nil {
		if name != "-" {
			f.Close()
		}
		return nil, err
	}
	return t.watching(name, f, r, fi, pos), nil
}

// copy writes the part of r that the options ask for, and returns the
// offset in r after the last byte that it read. fi describes r, or is nil.
func (t *tailer) copy(ctx context.Context, r io.Reader, fi fs.FileInfo) (int64, error) {
	o := t.o
	if s, ok := r.(io.ReadSeeker); ok && fi != nil && fi.Mode().IsRegular() && !o.pipe && !o.fromStart {
		if pos, err := s.Seek(0, io.SeekCurrent); err == nil && pos <= fi.Size() {
			if o.bytes {
				return t.lastBytesSeek(ctx, s, pos, fi.Size())
			}
			return t.lastLinesSeek(ctx, s, pos, fi.Size())
		}
	}
	cr := &countReader{r: r}
	var err error
	switch {
	case o.fromStart && o.bytes:
		err = t.skipBytes(ctx, cr, o.count)
	case o.fromStart:
		err = t.skipLines(ctx, cr, o.count)
	case o.bytes:
		err = t.lastBytes(ctx, cr, o.count)
	default:
		err = t.lastLines(ctx, cr, o.count)
	}
	return cr.n, err
}

// countReader counts the bytes that it reads.
type countReader struct {
	r io.Reader
	n int64
}

func (c *countReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

// write writes p to the standard output.
func (t *tailer) write(p []byte) error {
	if _, err := t.out.Write(p); err != nil {
		return &writeError{err}
	}
	return nil
}

// copyAll writes the rest of r.
func (t *tailer) copyAll(ctx context.Context, r io.Reader) error {
	buf := make([]byte, bufSize)
	for {
		if ctx.Err() != nil {
			return nil
		}
		n, err := r.Read(buf)
		if n > 0 {
			if werr := t.write(buf[:n]); werr != nil {
				return werr
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// skipBytes writes r from byte n on, where the first byte is 1.
func (t *tailer) skipBytes(ctx context.Context, r io.Reader, n uint64) error {
	if n > 0 {
		n--
	}
	buf := make([]byte, bufSize)
	for n > 0 {
		if ctx.Err() != nil {
			return nil
		}
		want := min(uint64(len(buf)), n)
		m, err := r.Read(buf[:want])
		n -= uint64(m)
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
	return t.copyAll(ctx, r)
}

// skipLines writes r from line n on, where the first line is 1.
func (t *tailer) skipLines(ctx context.Context, r io.Reader, n uint64) error {
	if n > 0 {
		n--
	}
	buf := make([]byte, bufSize)
	for n > 0 {
		if ctx.Err() != nil {
			return nil
		}
		m, err := r.Read(buf)
		chunk := buf[:m]
		for n > 0 {
			i := bytes.IndexByte(chunk, t.o.eol)
			if i < 0 {
				chunk = nil
				break
			}
			chunk = chunk[i+1:]
			n--
		}
		if len(chunk) > 0 {
			if werr := t.write(chunk); werr != nil {
				return werr
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
	return t.copyAll(ctx, r)
}

// lastBytes writes the last n bytes of r. It holds at most n bytes, and
// holds them only as they come.
func (t *tailer) lastBytes(ctx context.Context, r io.Reader, n uint64) error {
	var held []byte
	buf := make([]byte, bufSize)
	for {
		if ctx.Err() != nil {
			return nil
		}
		m, err := r.Read(buf)
		held = append(held, buf[:m]...)
		if uint64(len(held)) > n {
			held = append(held[:0], held[uint64(len(held))-n:]...)
		}
		if err == io.EOF {
			return t.write(held)
		}
		if err != nil {
			return err
		}
	}
}

// lastLines writes the last n lines of r. A last line without its end
// counts as a line.
func (t *tailer) lastLines(ctx context.Context, r io.Reader, n uint64) error {
	eol := t.o.eol
	// held holds the bytes from the start of the oldest line that it
	// keeps. starts holds the offset in held of each line that it keeps
	// after the first.
	var held []byte
	var starts []int
	buf := make([]byte, bufSize)
	for {
		if ctx.Err() != nil {
			return nil
		}
		m, err := r.Read(buf)
		base := len(held)
		held = append(held, buf[:m]...)
		for i, c := range buf[:m] {
			if c == eol {
				starts = append(starts, base+i+1)
			}
		}
		// Keep the last n whole lines and the part after them. starts
		// ends with the end of the last whole line.
		if uint64(len(starts)) > n {
			cut := starts[uint64(len(starts))-n-1]
			held = append(held[:0], held[cut:]...)
			k := uint64(len(starts)) - n
			starts = append(starts[:0], starts[k:]...)
			for i := range starts {
				starts[i] -= cut
			}
		}
		if err == io.EOF {
			// A last line without its end is a line, which takes the
			// place of the oldest one.
			if len(starts) > 0 && starts[len(starts)-1] != len(held) && uint64(len(starts)) == n {
				held = held[starts[0]:]
			}
			if n == 0 {
				return nil
			}
			return t.write(held)
		}
		if err != nil {
			return err
		}
	}
}

// lastBytesSeek writes the last n bytes of the file s of the size size,
// from the offset pos.
func (t *tailer) lastBytesSeek(ctx context.Context, s io.ReadSeeker, pos, size int64) (int64, error) {
	start := pos
	if uint64(size-pos) > t.o.count {
		start = size - int64(t.o.count)
	}
	if _, err := s.Seek(start, io.SeekStart); err != nil {
		return 0, err
	}
	cr := &countReader{r: s, n: start}
	err := t.copyAll(ctx, cr)
	return cr.n, err
}

// lastLinesSeek writes the last n lines of the file s of the size size,
// from the offset pos. It reads blocks back from the end until it finds
// the start of the lines.
func (t *tailer) lastLinesSeek(ctx context.Context, s io.ReadSeeker, pos, size int64) (int64, error) {
	eol := t.o.eol
	left := t.o.count
	start := pos
	if left == 0 {
		start = size
	}
	buf := make([]byte, bufSize)
	// The end of the last line is not the start of a line.
	last := true
	for end := size; end > pos && left > 0; {
		if ctx.Err() != nil {
			return 0, nil
		}
		from := max(pos, end-int64(len(buf)))
		chunk := buf[:end-from]
		if _, err := s.Seek(from, io.SeekStart); err != nil {
			return 0, err
		}
		if _, err := io.ReadFull(s, chunk); err != nil {
			return 0, err
		}
		i := len(chunk)
		if last {
			last = false
			if chunk[i-1] == eol {
				i--
			}
		}
		for left > 0 {
			j := bytes.LastIndexByte(chunk[:i], eol)
			if j < 0 {
				break
			}
			if left--; left == 0 {
				start = from + int64(j) + 1
			}
			i = j
		}
		end = from
	}
	if _, err := s.Seek(start, io.SeekStart); err != nil {
		return 0, err
	}
	cr := &countReader{r: s, n: start}
	err := t.copyAll(ctx, cr)
	return cr.n, err
}
