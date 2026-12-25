package sed

import (
	"io"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/sed/internal/gosed"
)

// errRead stops sed after a read error, which source has reported. GNU sed
// ends with the status 4 after such an error.
var errRead = gosed.ErrRead

// source is the input of one run of the engine: the files of names, read
// one after another as one stream. "-" is the standard input. GNU sed
// starts each file on a new line, so source adds a newline after a file
// that does not end with one, when more input comes after it.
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
	// read is true when cur gave a byte, and last is the last byte.
	read bool
	last byte
	// newline is true when the file before cur did not end with a newline.
	newline bool
	// pending holds bytes to give before the next read, and buf holds them.
	pending, buf []byte
	// err is the error to give after pending.
	err error
	// total is the count of the bytes that source gave, and starts holds
	// where each file that gave a byte starts in them, for F.
	total  int64
	starts []fileStart
	// unread holds the files that did not open, and that source has not
	// reported.
	unread []unreadFile
}

// unreadFile is a file that did not open, with the error and the offset in
// the stream of the bytes after it.
type unreadFile struct {
	off  int64
	name string
	err  error
}

// report writes the errors of the files that did not open, up to the offset
// off. sed reads one line ahead, so that it knows the last line, and a file
// after the line where q ends the script gets no error.
func (s *source) report(off int64) {
	for len(s.unread) > 0 && s.unread[0].off <= off {
		u := s.unread[0]
		s.unread = s.unread[1:]
		s.c.inv.Errorf("can't read %s: %s", u.name, applet.ErrorText(u.err))
		s.c.status = max(s.c.status, statusMissing)
	}
}

// fileStart is where the file name starts in the stream of a source.
type fileStart struct {
	off  int64
	name string
}

// FileName returns the name of the file that holds the byte at the offset
// off of the stream, for the command F. It is "-" for the standard input,
// as in GNU sed.
func (s *source) FileName(off int64) string {
	name := "-"
	for _, f := range s.starts {
		if f.off > off {
			break
		}
		name = f.name
	}
	return name
}

// Read reads the next bytes of the stream.
func (s *source) Read(p []byte) (int, error) {
	if s.flush != nil {
		if err := s.flush(); err != nil {
			return 0, err
		}
	}
	s.report(s.total)
	for {
		if len(s.pending) > 0 {
			n := copy(p, s.pending)
			s.pending = s.pending[n:]
			s.total += int64(n)
			return n, nil
		}
		if s.err != nil {
			return 0, s.err
		}
		if s.cur == nil && !s.next() {
			return 0, io.EOF
		}
		n, err := s.cur.Read(p)
		if n > 0 {
			if !s.read {
				// the first byte of the file, after the newline that
				// ends the file before
				start := s.total
				if s.newline {
					start++
				}
				s.starts = append(s.starts, fileStart{start, s.name})
			}
			s.read, s.last = true, p[n-1]
			if s.newline {
				// the newline comes first, and the bytes after it wait
				s.newline = false
				s.buf = append(s.buf[:0], p[:n]...)
				s.pending = s.buf
				p[0] = s.c.delim()
				n = 1
			}
		}
		switch {
		case err == io.EOF:
			s.close()
		case err != nil:
			s.c.inv.Errorf("read error on %s: %s", s.label(), applet.ErrorText(err))
			s.close()
			s.err = errRead
		}
		if n > 0 {
			s.total += int64(n)
			return n, nil
		}
	}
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
			s.unread = append(s.unread, unreadFile{s.total, name, err})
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
	if s.read && s.last != s.c.delim() {
		s.newline = true
	}
	s.cur, s.file, s.read = nil, nil, false
}
