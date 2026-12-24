package lzip

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"syscall"

	"github.com/xo/hail/applet"
)

// This file lists the members of a file for -l. It reads only the headers
// and the trailers, from the end of the file to its start.

// block is a member in a file: the place and the size of its data and of
// the member.
type block struct {
	data, dataSize, pos, size int64
}

// index holds the members of a file, the last one first, and the size of
// the data after them.
type index struct {
	blocks   []block
	dict     int
	trailing int64
}

// goodSizes reports whether a member of size bytes can hold data bytes with
// the checksum crc. A match of 273 bytes takes a part of a bit at the
// least, which gives 7090 bytes of data for a byte of the stream. A literal
// takes 9 bits at the most.
func goodSizes(crc uint32, data, size uint64) bool {
	const maxFile = 1 << 62
	switch {
	case size < minMemberSize || size > maxFile || data > maxFile:
		return false
	case data == 0:
		return crc == 0 && size == minMemberSize
	case crc == 0:
		return false
	}
	// size and data are at most 2^62, so none of this overflows, except the
	// first product.
	if n := size - headerSize - trailerSize; n < maxFile/8192 && data >= 7090*n {
		return false
	}
	return size-minMemberSize <= data+(data+7)/8
}

// errIndex says that the members do not fill the file.
const errIndex = formatError("Can't create file index.")

// indexer reads the headers and the trailers of a file.
type indexer struct {
	r io.ReaderAt
	// buf holds the part of the file from the offset base.
	buf  []byte
	base int64
	mem  [chunk]byte
}

// at returns n bytes at the offset off, which the file holds. The parts are
// read from the end of the file to its start.
func (x *indexer) at(off int64, n int) ([]byte, error) {
	if off < x.base || off+int64(n) > x.base+int64(len(x.buf)) {
		// Read so that the part before off is ready too.
		base := max(off+int64(n)-chunk, 0)
		x.base, x.buf = base, x.mem[:off+int64(n)-base]
		if k, err := x.r.ReadAt(x.buf, base); k < len(x.buf) {
			x.buf = nil
			if err == nil || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return nil, errIndex
			}
			return nil, &readError{err}
		}
	}
	return x.buf[off-x.base:][:n], nil
}

// header returns the header at the offset off.
func (x *indexer) header(off int64) (*header, error) {
	h := new(header)
	if k, err := x.r.ReadAt(h[:], off); k < len(h) {
		if err == nil || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, errIndex
		}
		return nil, &readError{err}
	}
	return h, nil
}

// trailer returns the member that ends at the offset end, without the place
// of its data. It returns false when no member can end there.
func (x *indexer) trailer(end int64) (block, bool, error) {
	t, err := x.at(end-trailerSize, trailerSize)
	if err != nil {
		return block{}, false, err
	}
	crc := binary.LittleEndian.Uint32(t)
	data, size := binary.LittleEndian.Uint64(t[4:]), binary.LittleEndian.Uint64(t[12:])
	if !goodSizes(crc, data, size) || size > uint64(end) {
		return block{}, false, nil
	}
	return block{dataSize: int64(data), pos: end - int64(size), size: int64(size)}, true, nil
}

// readIndex finds the members of the file r of size bytes. With loose, a
// header with bad magic bytes after the members is no error, and with strict
// any data there is one.
func readIndex(r io.ReaderAt, size int64, loose, strict bool) (*index, error) {
	switch {
	case size == 0:
		return nil, formatError("Input file is empty.")
	case size < headerSize:
		return nil, formatError("Input file is truncated.")
	}
	x := &indexer{r: r}
	h, err := x.header(0)
	switch {
	case err != nil:
		return nil, err
	case !h.goodMagic():
		return nil, errMagic
	case h.check() != nil:
		return nil, h.check()
	case size < minMemberSize:
		return nil, formatError("Input file is truncated.")
	}
	ix := new(index)
	for end := size; end > 0; {
		if end < minMemberSize {
			return nil, errIndex
		}
		b, ok, err := x.trailer(end)
		if err != nil {
			return nil, err
		}
		bad := formatError("Bad trailer at pos " + number(end-trailerSize))
		if ok {
			if h, err = x.header(b.pos); err != nil {
				return nil, err
			}
			if ok = h.goodMagic() && h.check() == nil; !ok {
				bad = formatError("Bad header at pos " + number(b.pos))
			}
		}
		if !ok && len(ix.blocks) > 0 {
			return nil, bad
		}
		if !ok {
			// The file has data after its last member.
			if b, h, err = x.last(size); err != nil {
				return nil, err
			}
			end = b.pos + b.size
			ix.trailing = size - end
			if err := x.trailing(end, size, loose); err != nil {
				return nil, err
			}
			if strict {
				return nil, formatError("Trailing data not allowed.")
			}
		}
		ix.blocks = append(ix.blocks, b)
		ix.dict = max(ix.dict, h.dictSize())
		end = b.pos
	}
	pos := int64(0)
	for i := len(ix.blocks) - 1; i >= 0; i-- {
		ix.blocks[i].data = pos
		if pos += ix.blocks[i].dataSize; pos < 0 {
			return nil, formatError("Data in input file is too long (2^63 bytes or more).")
		}
	}
	return ix, nil
}

// last finds the last member of a file of size bytes that has data after
// it.
func (x *indexer) last(size int64) (block, *header, error) {
	for end := size - 1; end >= minMemberSize; end-- {
		b, ok, err := x.trailer(end)
		if err != nil {
			return b, nil, err
		}
		if !ok {
			continue
		}
		h, err := x.header(b.pos)
		if err != nil {
			return b, nil, err
		}
		if h.goodMagic() && h.check() == nil {
			return b, h, nil
		}
	}
	return block{}, nil, formatError("Bad trailer at pos " + number(size-trailerSize))
}

// trailing returns an error when the data from pos to the end of the file at
// size looks like a member.
func (x *indexer) trailing(pos, size int64, loose bool) error {
	n := min(size-pos, headerSize)
	p, err := x.at(pos, int(n))
	if err != nil {
		return err
	}
	if n < headerSize {
		if isPrefix(p) {
			return formatError("Last member in input file is truncated.")
		}
		return nil
	}
	h := (*header)(p)
	switch {
	case h.goodMagic():
		if err := h.check(); err != nil {
			return err
		}
		return formatError("Last member in input file is truncated or corrupt.")
	case !loose && h.isCorrupt():
		return formatError("Corrupt header in multimember file.")
	}
	return nil
}

// seekReader gives io.ReaderAt for a file that can only seek.
type seekReader struct {
	r io.ReadSeeker
}

func (r seekReader) ReadAt(p []byte, off int64) (int, error) {
	if _, err := r.r.Seek(off, io.SeekStart); err != nil {
		return 0, err
	}
	return io.ReadFull(r.r, p)
}

// readerAt returns r as an io.ReaderAt, and the size of the file.
func readerAt(r io.Reader) (io.ReaderAt, int64, error) {
	s, ok := r.(io.ReadSeeker)
	if !ok {
		return nil, 0, syscall.ESPIPE
	}
	size, err := s.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, 0, err
	}
	if ra, ok := r.(io.ReaderAt); ok {
		return ra, size, nil
	}
	return seekReader{s}, size, nil
}

// saved returns the column "saved" for a file of size bytes with data bytes
// of data.
func saved(data, size int64) string {
	if data <= 0 {
		return "  -INF%"
	}
	return fmt.Sprintf("%6.2f%%", 100-100*float64(size)/float64(data))
}

// list lists the files names.
func (l *lzip) list(names []string) {
	var (
		usedStdin, headed bool
		files             int
		data, size        int64
	)
	for _, name := range names {
		var r io.Reader
		if name == "-" {
			if usedStdin {
				continue
			}
			usedStdin = true
			r, name = l.inv.Stdin, stdinName
		} else {
			f, _, ok := l.open(name)
			if !ok {
				continue
			}
			defer func() { _ = f.Close() }()
			r = f
		}
		ra, n, err := readerAt(r)
		if err != nil {
			l.fileError(name, "Input file is not seekable", err)
			l.fail(exitError)
			continue
		}
		ix, err := readIndex(ra, n, l.o.loose, l.o.strict)
		if err != nil {
			var re *readError
			if errors.As(err, &re) {
				l.fileError(name, "Error reading file", re.err)
				l.fail(exitError)
			} else {
				l.fileError(name, err.Error(), nil)
				l.fail(exitData)
			}
			continue
		}
		if len(ix.blocks) > 1 && name != stdinName {
			for _, b := range ix.blocks {
				if b.dataSize == 0 {
					l.fileError(name, emptyMember, nil)
					l.fail(exitData)
					break
				}
			}
		}
		if l.verbosity < 0 {
			continue
		}
		files++
		n -= ix.trailing
		last := ix.blocks[0]
		sum := last.data + last.dataSize
		data, size = data+sum, size+n
		if !headed {
			headed = true
			if l.verbosity >= 1 {
				l.print("   dict    memb  ")
			}
			l.print("  uncompressed     compressed   saved  name\n")
		}
		if l.verbosity >= 1 {
			more := "  "
			if ix.trailing > 0 {
				more = "+t"
			}
			l.print("%s %5d%s ", dictText(ix.dict), len(ix.blocks), more)
		}
		l.print("%14s %14s %s  %s\n", number(sum), number(n), saved(sum, n), name)
		if l.verbosity < 2 || len(ix.blocks) == 1 && ix.trailing == 0 {
			continue
		}
		l.print(" member      data_pos      data_size     member_pos    member_size\n")
		for j := len(ix.blocks) - 1; j >= 0; j-- {
			b := ix.blocks[j]
			l.print("%6d %14s %14s %14s %14s\n", len(ix.blocks)-j, number(b.data), number(b.dataSize), number(b.pos), number(b.size))
		}
		if ix.trailing > 0 {
			l.print(" tdata %14s %14s %14s %14s\n", "", "", number(n), number(ix.trailing))
		}
		if len(names) > 1 {
			l.print("\n")
			headed = false
		}
	}
	if files > 1 {
		if !headed {
			l.print("%17s  uncompressed     compressed   saved\n", "")
		}
		if l.verbosity >= 1 {
			l.print("%17s", "")
		}
		l.print("%14s %14s %s  (totals)\n", number(data), number(size), saved(data, size))
	}
}

// print writes to the standard output, and keeps the first error.
func (l *lzip) print(format string, args ...any) {
	if l.outErr == nil {
		_, l.outErr = fmt.Fprintf(l.inv.Stdout, format, args...)
	}
}

// fileError writes the message text and the error err for the file name.
func (l *lzip) fileError(name, text string, err error) {
	if err != nil {
		text += ": " + applet.ErrorText(err)
	}
	l.errorf("%s: %s", name, text)
}

// regular reports whether fi is a regular file.
func regular(fi fs.FileInfo) bool {
	return fi.Mode().IsRegular()
}
