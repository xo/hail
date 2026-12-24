package lzip

import (
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"

	"github.com/ulikunitz/xz/lzma"
)

// This file writes the members of a .lz file. The module
// github.com/ulikunitz/xz/lzma codes the data, with its own search for
// matches, so the bytes differ from those of lzip (D63).

// level is a level of compression: the largest dictionary and the length of
// a match that ends a search.
type level struct {
	dict, match int
}

// levels holds the levels from -0 to -9, as the manual of lzip gives them.
var levels = [10]level{
	{64 << 10, 16},
	{1 << 20, 5},
	{3 << 19, 6},
	{2 << 20, 8},
	{3 << 20, 12},
	{4 << 20, 20},
	{8 << 20, 36},
	{16 << 20, 68},
	{24 << 20, 132},
	{32 << 20, 273},
}

const (
	// lzmaHeader is the size of the header of the format .lzma, which the
	// module writes and a member does not have.
	lzmaHeader = 13
	// ahead is the most data that the encoder reads before it chooses the
	// size of the dictionary, when it does not know the size of the input.
	ahead = 32 << 20
	// step is the size of a write to the module. The module codes nothing
	// before it holds a dictionary and hold bytes more. From then on it
	// holds at most hold bytes that it did not code.
	step = 1 << 10
	hold = 4 << 10
	// smallest is the smallest limit that a member can have.
	smallest = 32 << 10
)

// dictByte returns the byte of a header for the smallest dictionary that
// holds size bytes, and the size of that dictionary.
func dictByte(size int) (byte, int) {
	size = min(max(size, minDictSize), maxDictSize)
	bits := minDictBits
	for 1<<bits < size {
		bits++
	}
	b, best := byte(bits), 1<<bits
	if bits > minDictBits {
		if n := (best - size) / (best / 16); n > 0 {
			n = min(n, 7)
			b |= byte(n) << 5
			best -= best / 16 * n
		}
	}
	return b, best
}

// tail passes on all but the first skip bytes, and counts the bytes.
type tail struct {
	w    io.Writer
	buf  []byte
	skip int
	n    int64
	err  error
}

// WriteByte writes the byte b. The module calls it for each byte.
func (t *tail) WriteByte(b byte) error {
	if t.skip > 0 {
		t.skip--
		return nil
	}
	if t.err != nil {
		return t.err
	}
	t.buf = append(t.buf, b)
	t.n++
	if len(t.buf) == cap(t.buf) {
		t.flush()
	}
	return t.err
}

// Write writes the bytes p.
func (t *tail) Write(p []byte) (int, error) {
	for _, b := range p {
		if err := t.WriteByte(b); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

// flush writes the bytes that the buffer holds.
func (t *tail) flush() {
	if t.err == nil && len(t.buf) > 0 {
		if _, err := t.w.Write(t.buf); err != nil {
			t.err = &writeError{err}
		}
	}
	t.buf = t.buf[:0]
}

// encoder writes the data of r as members.
type encoder struct {
	ctx context.Context
	r   io.Reader
	// size is the size of the input, or -1. in is the input that was read
	// ahead, and buf its memory.
	size    int64
	in, buf []byte
	eof     bool
	// dict is the limit of the dictionary, and member the limit of the
	// size of a member.
	dict   int
	member int64

	// read and written count the bytes.
	read, written int64
}

// fill reads until n bytes are ready or the input ends.
func (e *encoder) fill(n int) error {
	if e.eof || len(e.in) >= n {
		return nil
	}
	if cap(e.buf) < n {
		// Start small, because the input can be short.
		buf := make([]byte, 0, min(max(2*cap(e.buf), chunk), max(n, chunk)))
		e.buf = append(buf, e.in...)
	} else {
		e.buf = append(e.buf[:0], e.in...)
	}
	for len(e.buf) < n {
		if err := e.ctx.Err(); err != nil {
			return err
		}
		if len(e.buf) == cap(e.buf) {
			buf := make([]byte, 0, min(2*cap(e.buf), n))
			e.buf = append(buf, e.buf...)
		}
		k, err := e.r.Read(e.buf[len(e.buf):cap(e.buf)])
		e.buf = e.buf[:len(e.buf)+k]
		if err != nil {
			if !errors.Is(err, io.EOF) {
				return &readError{err}
			}
			e.eof = true
			break
		}
	}
	e.in = e.buf
	return nil
}

// done reports whether all of the input is coded.
func (e *encoder) done() (bool, error) {
	if len(e.in) > 0 {
		return false, nil
	}
	err := e.fill(chunk)
	return len(e.in) == 0, err
}

// left returns the size of the rest of the input, or the most that it can
// be.
func (e *encoder) left() (int64, error) {
	if e.size >= 0 {
		// The file can change, and then the dictionary is only small.
		return max(e.size-e.read, int64(len(e.in))), nil
	}
	if err := e.fill(min(e.dict, ahead)); err != nil {
		return 0, err
	}
	if e.eof {
		return int64(len(e.in)), nil
	}
	return maxDictSize, nil
}

// write writes a member to w. It ends when the input ends, or before the
// size of the member is more than limit.
func (e *encoder) write(w io.Writer, limit int64) error {
	left, err := e.left()
	if err != nil {
		return err
	}
	dict := min(left, int64(e.dict))
	if limit < 2*maxDictSize {
		// The first data that the module codes must fit in the member.
		dict = min(dict, limit/2)
	}
	db, size := dictByte(int(dict))
	t := &tail{w: w, buf: make([]byte, 0, chunk)}
	_, _ = t.Write([]byte{'L', 'Z', 'I', 'P', 1, db})
	t.skip = lzmaHeader
	z, err := lzma.WriterConfig{DictCap: size, BufSize: hold, EOSMarker: true}.NewWriter(t)
	if err != nil {
		return err
	}
	crc, data := uint32(0), int64(0)
	for t.n+worst(min(data, waiting(t.n, size))+step) <= limit {
		if err := e.ctx.Err(); err != nil {
			return err
		}
		if len(e.in) == 0 {
			if err := e.fill(chunk); err != nil {
				return err
			}
			if len(e.in) == 0 {
				break
			}
		}
		p := e.in[:min(step, len(e.in))]
		if _, err := z.Write(p); err != nil {
			return encodeError(t, err)
		}
		crc = crc32.Update(crc, crc32.IEEETable, p)
		data += int64(len(p))
		e.in = e.in[len(p):]
	}
	if err := z.Close(); err != nil {
		return encodeError(t, err)
	}
	b := binary.LittleEndian.AppendUint32(nil, crc)
	b = binary.LittleEndian.AppendUint64(b, uint64(data))
	b = binary.LittleEndian.AppendUint64(b, uint64(t.n)+trailerSize)
	_, _ = t.Write(b)
	t.flush()
	e.read += data
	e.written += t.n
	return t.err
}

// waiting returns the most data that the module holds after it wrote n bytes
// of the member, for a dictionary of size bytes.
func waiting(n int64, size int) int64 {
	if n > headerSize {
		return hold
	}
	return int64(size) + hold
}

// worst returns the most room that n bytes of data and the end of a member
// take. A byte takes at most 9 bits, and a little more for the tables that
// adapt.
func worst(n int64) int64 {
	return n + n/4 + minMemberSize
}

// encodeError returns the error of a write, if one stopped the encoder, or
// err.
func encodeError(t *tail, err error) error {
	if t.err != nil {
		return t.err
	}
	return err
}
