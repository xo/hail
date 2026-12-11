package sed

import (
	"errors"
	"io"

	"github.com/xo/hail/applet"
)

// errRead stops sed after a read error, which source has reported. GNU sed
// ends with the status 4 after such an error.
var errRead = errors.New("read error")

// source is the input of one run of the engine: the files of names, read
// one after another as one stream. "-" is the standard input.
//
// source changes the stream in two ways for Go.Sed. Go.Sed reads lines with
// ReadLine of bufio, which drops a carriage return before a newline. GNU
// sed keeps it, so source writes each carriage return before a newline
// twice, and ReadLine drops one. And GNU sed starts each file on a new
// line, so source adds a newline after a file that does not end with one,
// when more input comes after it.
type source struct {
	c     *cmd
	names []string
	// flush writes the output that sed holds, before each read, for -u.
	// It is nil without -u.
	flush func() error

	// cur is the file that source reads, or nil before the next file.
	cur io.Reader
	// file closes cur, or is nil for the standard input.
	file io.Closer
	// name is the name of cur.
	name string
	// cr is true when the last byte read was a carriage return.
	cr bool
	// read is true when cur gave a byte, and last is the last byte.
	read bool
	last byte
	// newline is true when the file before cur did not end with a newline.
	newline bool
	buf     []byte
}

// Read reads the next bytes of the stream.
func (s *source) Read(p []byte) (int, error) {
	if s.flush != nil {
		if err := s.flush(); err != nil {
			return 0, err
		}
	}
	for {
		if s.cur == nil && !s.next() {
			return 0, io.EOF
		}
		// each byte can become two, and the newline after the file before
		// can come first, as two bytes too
		size := max((len(p)-2)/2, 1)
		if cap(s.buf) < size {
			s.buf = make([]byte, size)
		}
		n, err := s.cur.Read(s.buf[:size])
		out := 0
		if n > 0 && s.newline {
			out = s.put(p, out, '\n')
			s.newline = false
		}
		for _, b := range s.buf[:n] {
			out = s.put(p, out, b)
		}
		if n > 0 {
			s.read, s.last = true, s.buf[n-1]
		}
		switch {
		case err == io.EOF:
			s.close()
		case err != nil:
			s.c.inv.Errorf("read error on %s: %s", s.label(), applet.ErrorText(err))
			s.close()
			return out, errRead
		}
		if out > 0 {
			return out, nil
		}
	}
}

// put writes the byte b into p at out, after a second carriage return when
// b is a newline after a carriage return, and returns the next offset.
func (s *source) put(p []byte, out int, b byte) int {
	if b == '\n' && s.cr {
		p[out] = '\r'
		out++
	}
	p[out] = b
	s.cr = b == '\r'
	return out + 1
}

// label returns the name of the file of s in a message of GNU sed.
func (s *source) label() string {
	if s.name == "-" {
		return "stdin"
	}
	return s.name
}

// next opens the next file that it can open, and returns false when no file
// is left. It reports each file that it cannot open, as GNU sed does, and
// goes on.
func (s *source) next() bool {
	for len(s.names) > 0 {
		name := s.names[0]
		s.names = s.names[1:]
		if name == "-" {
			s.cur, s.name = s.c.inv.Stdin, name
			return true
		}
		f, err := s.c.inv.Open(name)
		if err != nil {
			s.c.inv.Errorf("can't read %s: %s", name, applet.ErrorText(err))
			s.c.status = max(s.c.status, statusMissing)
			continue
		}
		s.cur, s.file, s.name = f, f, name
		return true
	}
	return false
}

// close closes the file that s reads, and notes whether the next file
// starts a new line.
func (s *source) close() {
	if s.file != nil {
		_ = s.file.Close()
	}
	if s.read && s.last != '\n' {
		s.newline = true
	}
	s.cur, s.file, s.read = nil, nil, false
}
