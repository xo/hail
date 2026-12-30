// Package objfile reads object files, programs and libraries: ELF, Mach-O and
// PE. The applets nm, size and readelf share it. A file can come from anyone
// and can be broken in any place. So each read is checked against the size of
// the file, each count against the bytes that hold it, and no number of the
// file decides how much memory the reader takes.
package objfile

import (
	"bytes"
	"errors"
	"io"
	"strings"
)

// The errors of a file that cannot be read.
var (
	// ErrFormat is the error of a file in another format.
	ErrFormat = errors.New("file format not recognized")
	// ErrCut is the error of a part that lies outside the file.
	ErrCut = errors.New("file truncated")
	// ErrBad is the error of a file whose parts do not fit together.
	ErrBad = errors.New("bad value")
)

// maxPart bounds one part that the reader holds in memory.
const maxPart = 1 << 30

// maxName bounds the length of a name.
const maxName = 1 << 20

// Source is a file, or a part of one.
type Source struct {
	r    io.ReaderAt
	size uint64
}

// NewSource returns the source of the first size bytes of r.
func NewSource(r io.ReaderAt, size int64) Source {
	return Source{r: r, size: uint64(max(size, 0))}
}

// Size returns the number of bytes.
func (s Source) Size() uint64 {
	return s.size
}

// Bytes returns n bytes at the place off, or an error when the file does not
// hold them.
func (s Source) Bytes(off, n uint64) ([]byte, error) {
	if off > s.size || n > s.size-off || n > maxPart {
		return nil, ErrCut
	}
	b := make([]byte, n)
	// ReadAt can return io.EOF with the last bytes of the file.
	if k, err := s.r.ReadAt(b, int64(off)); uint64(k) != n {
		if err == nil || err == io.EOF {
			err = ErrCut
		}
		return nil, err
	}
	return b, nil
}

// Upto returns at most n bytes at the place off, and less at the end of the
// file.
func (s Source) Upto(off, n uint64) []byte {
	if off >= s.size {
		return nil
	}
	b, err := s.Bytes(off, min(n, s.size-off))
	if err != nil {
		return nil
	}
	return b
}

// cString returns the string that starts at the place off of the table b and
// ends before a zero byte. ok is false when off is outside b. The string
// shares the memory of b, so that many names in one place cost nothing.
func cString(b string, off uint64) (s string, ok bool) {
	if off >= uint64(len(b)) {
		return "", false
	}
	b = b[off:]
	b = b[:min(len(b), maxName)]
	if i := strings.IndexByte(b, 0); i >= 0 {
		b = b[:i]
	}
	return b, true
}

// fixed returns the text of a field of a fixed size, which ends at its first
// zero byte.
func fixed(b []byte) string {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		b = b[:i]
	}
	return string(b)
}

// Part returns the n bytes at the place off as a source of its own. The
// caller checks that s holds them.
func (s Source) Part(off, n uint64) Source {
	return Source{r: io.NewSectionReader(s.r, int64(off), int64(n)), size: n}
}
