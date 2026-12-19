package jq

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/itchyny/gojq"
	"github.com/xo/hail/applet"
)

// chunkSize is the most bytes of one read of the input. jq reads its input
// with fgets into a buffer of 4096 bytes, of which it keeps four for a
// character of UTF-8, so a read ends at a newline or after 4091 bytes.
const chunkSize = 4091

// readSize is the size of the buffer of each file of the input.
const readSize = 64 << 10

// source is the input of jq: the files of the command line, or the
// standard input, read as one stream, one line at a time. jq gives its
// parser the files one after another, so that a value can start in one
// file and end in the next. source counts the lines of the current file, as
// jq does, for the place of an error and for input_line_number.
type source struct {
	inv   *applet.Invocation
	files []string
	// seq turns each record separator of --seq into a space.
	seq bool

	rd     *bufio.Reader
	closer io.Closer
	// name is the name of the current file, or "" before the first.
	name string
	// line counts the reads of the current file that ended at a newline.
	line int
	// failures counts the files that did not open.
	failures int
	// pending holds the rest of the last line that was read, which the
	// next reads give.
	pending []byte
	buf     []byte
}

// newSource returns the source of the files files, or of the standard input
// when files is empty.
func newSource(inv *applet.Invocation, files []string, seq bool) *source {
	if len(files) == 0 {
		files = []string{"-"}
	}
	return &source{inv: inv, files: files, seq: seq}
}

// chunk returns the next read of the input: a line with its newline, or at
// most chunkSize bytes. It returns io.EOF after the last file.
func (s *source) chunk() ([]byte, error) {
	for {
		if s.rd == nil {
			if len(s.files) == 0 {
				return nil, io.EOF
			}
			f := s.files[0]
			s.files = s.files[1:]
			s.line = 0
			if f == "-" {
				s.name, s.rd = "<stdin>", bufio.NewReaderSize(s.inv.Stdin, readSize)
			} else {
				s.name = f
				file, err := s.inv.Open(f)
				if err != nil {
					fmt.Fprintf(s.inv.Stderr, "jq: error: Could not open file %s: %s\n", f, applet.ErrorText(err))
					s.failures++
					continue
				}
				s.rd, s.closer = bufio.NewReaderSize(file, readSize), file
			}
		}
		if len(s.pending) == 0 {
			// ReadSlice returns at a newline, as fgets does, and does not
			// wait for more of a pipe.
			line, err := s.rd.ReadSlice('\n')
			s.buf = append(s.buf[:0], line...)
			s.pending = s.buf
			if len(line) == 0 {
				if err != nil && err != io.EOF {
					fmt.Fprintf(s.inv.Stderr, "jq: error: %s\n", applet.ErrorText(err))
					s.failures++
				}
				if s.closer != nil {
					_ = s.closer.Close()
				}
				s.rd, s.closer = nil, nil
				continue
			}
		}
		n := min(len(s.pending), chunkSize)
		p := s.pending[:n]
		s.pending = s.pending[n:]
		if p[n-1] == '\n' {
			s.line++
		}
		if s.seq {
			for i, c := range p {
				if c == 0x1e {
					p[i] = ' '
				}
			}
		}
		return p, nil
	}
}

// position returns the place of the input for a message, as
// "<stdin>:3", or "<unknown>" before the first file.
func (s *source) position() string {
	if s.name == "" {
		return "<unknown>"
	}
	return fmt.Sprintf("%s:%d", s.name, s.line)
}

// filename returns the name of the current file for input_filename, or nil
// before the first.
func (s *source) filename() any {
	if s.name == "" {
		return nil
	}
	return s.name
}

// reader gives the chunks of a source to a decoder of JSON. It counts the
// newlines that it gave, so that a syntax error can name its line and
// column.
type reader struct {
	src  *source
	rest []byte
	// bom is true until the first byte, which jq skips when it is the start
	// of a byte order mark.
	bom bool
	// given counts the bytes given, and lines the newlines among them.
	given int64
	lines int
	// nls holds the offsets of the newlines that an error can still name,
	// and lastNL the offset of the last newline before them, or -1.
	nls    []int64
	lastNL int64
}

func (r *reader) Read(p []byte) (int, error) {
	for len(r.rest) == 0 {
		c, err := r.src.chunk()
		if err != nil {
			return 0, err
		}
		if r.bom {
			r.bom = false
			c = bytes.TrimPrefix(c, []byte("\xef\xbb\xbf"))
		}
		r.rest = c
	}
	n := copy(p, r.rest)
	for i, c := range r.rest[:n] {
		if c == '\n' {
			r.nls = append(r.nls, r.given+int64(i))
			r.lines++
		}
	}
	r.rest = r.rest[n:]
	r.given += int64(n)
	return n, nil
}

// forget drops the newlines before the offset off, which no error can
// name again.
func (r *reader) forget(off int64) {
	i := 0
	for i < len(r.nls) && r.nls[i] < off {
		i++
	}
	if i > 0 {
		r.lastNL = r.nls[i-1]
	}
	r.nls = r.nls[i:]
}

// place returns the line and the column of the offset off, as jq names
// the place of a syntax error: the line from 1, and the bytes of that line
// up to off.
func (r *reader) place(off int64) (int, int64) {
	after := 0
	last := r.lastNL
	for _, nl := range r.nls {
		if nl < off {
			last = nl
		} else {
			after++
		}
	}
	return r.lines - after + 1, off - last - 1
}

// values gives the values of the input of jq, one at a time. next returns
// io.EOF after the last, and an *inputError for a text that is not JSON.
type values interface {
	next() (any, error)
}

// inputError is an error in the text of the input.
type inputError struct {
	msg string
}

func (e *inputError) Error() string {
	return e.msg
}

// jsonValues reads the JSON texts of a source.
type jsonValues struct {
	r   *reader
	dec *json.Decoder
	err error
}

func newJSONValues(src *source) *jsonValues {
	r := &reader{src: src, bom: true, lastNL: -1}
	dec := json.NewDecoder(r)
	dec.UseNumber()
	return &jsonValues{r: r, dec: dec}
}

func (v *jsonValues) next() (any, error) {
	if v.err != nil {
		return nil, v.err
	}
	var x any
	err := v.dec.Decode(&x)
	if err == nil {
		v.r.forget(v.dec.InputOffset())
		return x, nil
	}
	if err == io.EOF {
		v.err = io.EOF
		return nil, err
	}
	off := v.r.given
	var se *json.SyntaxError
	if errors.As(err, &se) {
		off = se.Offset
	}
	line, col := v.r.place(off)
	v.err = &inputError{fmt.Sprintf("%s at line %d, column %d", syntaxText(err), line, col)}
	return nil, v.err
}

// syntaxText returns the text of the error err of the decoder of JSON.
func syntaxText(err error) string {
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return "Unfinished JSON term at EOF"
	}
	return err.Error()
}

// rawValues reads the lines of a source as strings, for -R.
type rawValues struct {
	src *source
}

func (v *rawValues) next() (any, error) {
	var line []byte
	for {
		c, err := v.src.chunk()
		if err != nil {
			if line != nil {
				return string(line), nil
			}
			return nil, err
		}
		if c[len(c)-1] == '\n' {
			return string(append(line, c[:len(c)-1]...)), nil
		}
		line = append(line, c...)
	}
}

// slurpValues gives the values of vals as one array, for -s.
type slurpValues struct {
	vals values
	done bool
}

func (v *slurpValues) next() (any, error) {
	if v.done {
		return nil, io.EOF
	}
	all := []any{}
	for {
		x, err := v.vals.next()
		if err == io.EOF {
			break
		}
		if err != nil {
			v.done = true
			return nil, err
		}
		all = append(all, x)
	}
	v.done = true
	return all, nil
}

// slurpRaw gives the whole text of a source as one string, for -R -s.
type slurpRaw struct {
	src  *source
	done bool
}

func (v *slurpRaw) next() (any, error) {
	if v.done {
		return nil, io.EOF
	}
	v.done = true
	var all []byte
	for {
		c, err := v.src.chunk()
		if err != nil {
			return string(all), nil
		}
		all = append(all, c...)
	}
}

// streamValues gives the events of --stream for each value of vals: a pair
// of a path and a leaf, and a path alone after the last member of an array
// or an object. It reads whole values, and so gives no event for a value
// that does not end.
type streamValues struct {
	vals    values
	code    *gojq.Code
	pending gojq.Iter
}

func newStreamValues(vals values) (*streamValues, error) {
	q, err := gojq.Parse("tostream")
	if err != nil {
		return nil, err
	}
	code, err := gojq.Compile(q)
	if err != nil {
		return nil, err
	}
	return &streamValues{vals: vals, code: code}, nil
}

func (v *streamValues) next() (any, error) {
	for {
		if v.pending != nil {
			if x, ok := v.pending.Next(); ok {
				if err, ok := x.(error); ok {
					return nil, err
				}
				return x, nil
			}
			v.pending = nil
		}
		x, err := v.vals.next()
		if err != nil {
			return nil, err
		}
		v.pending = v.code.Run(x)
	}
}

// inputIter gives the values of vals to the functions input and inputs of
// the program. A text that is not JSON is an error of the program there.
type inputIter struct {
	vals values
}

func (it *inputIter) Next() (any, bool) {
	x, err := it.vals.next()
	if err == io.EOF {
		return nil, false
	}
	if err != nil {
		return err, true
	}
	return x, true
}
