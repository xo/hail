package bc

import (
	"bufio"
	"io"
	"strings"

	"github.com/xo/hail/applet"
)

// input reads a file, or the standard input. It never reads past what it
// needs when no more bytes are there, so that bc answers each line of a
// terminal or of a pipe.
type input struct {
	r   io.Reader
	buf []byte
	pos int
	// err is the error that ended the reads, such as io.EOF.
	err error
	// before runs before each read, which can wait.
	before func()
}

// inputSize is the size of a read. GNU bc reads as much for read(), and a
// program on the standard input starts after that part, as moveOn says.
const inputSize = 4096

// peek returns the byte i places on, or -1 after the end.
func (in *input) peek(i int) int {
	for in.pos+i >= len(in.buf) {
		if in.err != nil {
			return -1
		}
		in.fill()
	}
	return int(in.buf[in.pos+i])
}

// fill reads more bytes.
func (in *input) fill() {
	if in.pos > 0 && in.pos >= len(in.buf)/2 {
		in.buf = in.buf[:copy(in.buf, in.buf[in.pos:])]
		in.pos = 0
	}
	if in.before != nil {
		in.before()
	}
	n := len(in.buf)
	if cap(in.buf)-n < inputSize {
		b := make([]byte, n, 2*cap(in.buf)+inputSize)
		copy(b, in.buf)
		in.buf = b
	}
	k, err := in.r.Read(in.buf[n : n+inputSize])
	in.buf, in.err = in.buf[:n+k], err
}

// skip drops n bytes that peek returned.
func (in *input) skip(n int) {
	in.pos += n
}

// take returns the next n bytes, which peek returned before.
func (in *input) take(n int) string {
	s := string(in.buf[in.pos : in.pos+n])
	in.pos += n
	return s
}

// readByte returns the next byte, or -1 at the end.
func (in *input) readByte() int {
	c := in.peek(0)
	if c >= 0 {
		in.pos++
	}
	return c
}

// source gives the text of the program: each file, and then the standard
// input.
type source struct {
	*input
	// name and line are the place that the parser reached, for a message.
	name string
	line int

	inv   *applet.Invocation
	files []string
	stdin *input
	file  io.Closer
	// missing is the name of a file that the applet cannot read, which
	// ends the program.
	missing string
	bad     bool
}

// newSource returns the program in files and in the standard input.
func newSource(inv *applet.Invocation, files []string, flush func()) *source {
	return &source{
		input: &input{err: io.EOF},
		inv:   inv,
		files: files,
		stdin: &input{r: inv.Stdin, before: flush},
	}
}

// next goes on with the next file. It returns false at the end of the
// program.
func (s *source) next() bool {
	failed := s.err != nil && s.err != io.EOF
	s.close()
	switch {
	case s.bad:
		return false
	case failed && s.input != s.stdin:
		s.missing, s.bad = s.name, true
		return false
	case s.input == s.stdin:
		// GNU bc counts from 1 again for a message about the end.
		s.line = 1
		return false
	case len(s.files) == 0:
		// What read() did not take is not a part of the program: GNU bc
		// loses the bytes that it holds then.
		s.stdin.buf, s.stdin.pos = nil, 0
		s.input, s.name, s.line = s.stdin, "(standard_in)", 1
		return true
	}
	name := s.files[0]
	s.files = s.files[1:]
	f, err := s.inv.Open(name)
	if err != nil {
		s.missing, s.bad = name, true
		return false
	}
	s.file = f
	s.input, s.name, s.line = &input{r: f}, name, 1
	return true
}

// close closes the open file.
func (s *source) close() {
	if s.file != nil {
		_ = s.file.Close()
		s.file = nil
	}
}

// writer writes the output of bc. It breaks a long line with a backslash,
// as POSIX says.
type writer struct {
	w      *bufio.Writer
	stderr io.Writer
	// width is the length of a line with its backslash and its newline,
	// or 0 for no limit, and col is the number of characters on the line.
	width, col int
	// err is the first error of a write.
	err error
	// row is memory for the text of a number.
	row []byte
}

// flush writes what the writer holds.
func (w *writer) flush() {
	if err := w.w.Flush(); err != nil && w.err == nil {
		w.err = err
	}
}

// put writes b as it is.
func (w *writer) put(b []byte) {
	if _, err := w.w.Write(b); err != nil && w.err == nil {
		w.err = err
	}
}

// raw writes the lines s, with no limit of their length.
func (w *writer) raw(s string) {
	w.put([]byte(s))
	w.col = 0
}

// newline ends the line.
func (w *writer) newline() {
	w.put([]byte{'\n'})
	w.col = 0
}

// number writes b, which holds no newline.
func (w *writer) number(b []byte) {
	for w.width > 0 && w.col+len(b) > w.width-2 {
		n := w.width - 2 - w.col
		w.put(b[:n])
		b = b[n:]
		w.put([]byte("\\\n"))
		w.col = 0
	}
	w.put(b)
	w.col += len(b)
}

// text writes the string s.
func (w *writer) text(s string) {
	for {
		line, rest, more := strings.Cut(s, "\n")
		w.number([]byte(line))
		if !more {
			return
		}
		w.newline()
		s = rest
	}
}

// escaped writes the string s of a print statement. A backslash before a
// character that has no meaning is dropped with the character.
func (w *writer) escaped(s string) {
	b := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' {
			b = append(b, s[i])
			continue
		}
		i++
		if i == len(s) {
			break
		}
		if k := strings.IndexByte("abfnrqt\\", s[i]); k >= 0 {
			b = append(b, "\a\b\f\n\r\"\t\\"[k])
		}
	}
	w.text(string(b))
}

// message writes s to the standard error, after what the program wrote
// before it.
func (w *writer) message(s string) {
	w.flush()
	_, _ = io.WriteString(w.stderr, s)
}
