package compress

import (
	"context"
	"errors"
	"fmt"
	"io"
)

// This file reads and writes the format .Z. A file starts with two magic
// bytes and a byte with the largest width of a code, whose top bit says that
// the code 256 clears the table. The codes of LZW follow, lowest bit first.
// They start with 9 bits and grow as the table fills. The codes of one width
// come in groups of eight, and a change of the width skips the rest of the
// group. compress/lzw of Go has no such groups and stops at 12 bits.

// The parts of the header.
const (
	magic1    = 0x1f
	magic2    = 0x9d
	bitMask   = 0x1f
	blockMode = 0x80
)

// The limits of the codes.
const (
	minBits = 9
	maxBits = 16
	// clearCode clears the table, and firstCode is the first code of an
	// entry of the table.
	clearCode = 256
	firstCode = 257
)

// checkGap is the number of input bytes between two looks at the ratio of
// compression, when the table is full.
const checkGap = 10000

// bufSize is the size of a read and of a write, BUFSIZ of glibc. slack is
// the room that the decoder keeps after a read.
const (
	bufSize = 8192
	slack   = 64
)

// readError is an error of a read of the input.
type readError struct {
	err error
}

func (e *readError) Error() string {
	return e.err.Error()
}

func (e *readError) Unwrap() error {
	return e.err
}

// writeError is an error of a write of the output.
type writeError struct {
	err error
}

func (e *writeError) Error() string {
	return e.err.Error()
}

func (e *writeError) Unwrap() error {
	return e.err
}

// corruptError is the error of damaged data. Its text is what ncompress
// writes for it.
type corruptError string

func (e corruptError) Error() string {
	return string(e)
}

// bitsError is the error of data whose codes are wider than 16 bits.
type bitsError int

func (e bitsError) Error() string {
	return fmt.Sprintf("compressed with %d bits, can only handle %d bits", int(e), maxBits)
}

// errFormat is the error of data without the magic bytes.
var errFormat = errors.New("not in compressed format")

// read reads r once into p. It returns 0 at the end of the input.
func read(ctx context.Context, r io.Reader, p []byte) (int, error) {
	// A reader can give no byte and no error, and must not do it forever.
	for range 100 {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		n, err := r.Read(p)
		switch {
		case n > 0 || errors.Is(err, io.EOF):
			return n, nil
		case err != nil:
			return 0, &readError{err}
		}
	}
	return 0, &readError{io.ErrNoProgress}
}

// tableBits is the base 2 logarithm of the size of the hash table of the
// encoder. The table holds at most 65536 entries, half of its size.
const tableBits = 17

// encoder compresses one stream.
type encoder struct {
	w io.Writer
	// out holds the bytes to write, and acc the bits after them.
	out  []byte
	acc  uint32
	nacc uint
	// written counts the bytes given to w, and codes the codes of the
	// width bits since that width started.
	written int64
	codes   int
	bits    uint
	// keys holds the string of each slot of the hash table, a code and
	// the byte after it, plus 1, and vals its code.
	keys []uint32
	vals []uint16
}

// put writes the code c.
func (e *encoder) put(c int) {
	e.acc |= uint32(c) << e.nacc
	e.nacc += e.bits
	for e.nacc >= 8 {
		e.out = append(e.out, byte(e.acc))
		e.acc >>= 8
		e.nacc -= 8
	}
	e.codes++
}

// width ends the group of codes, and starts codes of the width bits.
func (e *encoder) width(bits uint) {
	for e.codes%8 != 0 {
		e.put(0)
	}
	e.codes, e.bits = 0, bits
}

// size returns the number of whole bytes that the encoder made.
func (e *encoder) size() int64 {
	return e.written + int64(len(e.out))
}

// flush writes the whole buffers of e.out to w, or all of it at the end.
func (e *encoder) flush(end bool) error {
	n := len(e.out)
	if !end {
		n -= n % bufSize
	}
	if n == 0 {
		return nil
	}
	if _, err := e.w.Write(e.out[:n]); err != nil {
		return &writeError{err}
	}
	e.written += int64(n)
	e.out = append(e.out[:0], e.out[n:]...)
	return nil
}

// find returns the slot of the string key in the hash table, or the free
// slot where it goes.
func (e *encoder) find(key uint32) uint32 {
	h := key * 0x9e3779b1 >> (32 - tableBits)
	for e.keys[h] != 0 && e.keys[h] != key {
		h = (h + 1) & (1<<tableBits - 1)
	}
	return h
}

// encode compresses r into w with codes of at most limit bits. It returns
// the sizes of the input and of the output.
//
// It clears the table where ncompress clears it, so that the bytes are the
// same. When the table is full, it adds no entry, and it clears the table
// when the ratio of compression falls. The exception is a limit of 9 bits.
// ncompress then writes codes that no decoder reads, itself included,
// because a decoder goes on to 10 bits when the table of 9 bits is full. So
// encode clears the table before it is full.
func encode(ctx context.Context, w io.Writer, r io.Reader, limit int) (in, out int64, err error) {
	e := &encoder{
		w: w, bits: minBits,
		out:  make([]byte, 0, 3*bufSize),
		keys: make([]uint32, 1<<tableBits),
		vals: make([]uint16, 1<<tableBits),
	}
	e.out = append(e.out, magic1, magic2, byte(limit)|blockMode)
	var (
		next       = firstCode
		grow       = 1<<minBits + 1
		full       = false
		ratio      int64
		checkpoint = int64(checkGap)
		// ent is the code of the string that the input matches so far.
		ent = -1
	)
	reset := func() {
		clear(e.keys)
		e.put(clearCode)
		e.width(minBits)
		next, grow, full = firstCode, 1<<minBits+1, false
	}
	buf := make([]byte, bufSize)
	for {
		n, err := read(ctx, r, buf)
		if err != nil {
			return in, e.size(), err
		}
		if n == 0 {
			break
		}
		for _, c := range buf[:n] {
			if ent < 0 {
				ent = int(c)
				in++
				continue
			}
			if ent < clearCode {
				// The last code is out, and the next string starts.
				switch {
				case limit == minBits:
					if next == 1<<minBits {
						reset()
					}
				case next < grow:
				case int(e.bits) < limit:
					e.width(e.bits + 1)
					grow = 1 << e.bits
					if int(e.bits) < limit {
						grow++
					}
				default:
					full = true
				}
				if full && in >= checkpoint {
					checkpoint = in + checkGap
					if rat := ratioOf(in, e.size()); rat >= ratio {
						ratio = rat
					} else {
						ratio = 0
						reset()
					}
				}
			}
			in++
			key := uint32(c)<<16 | uint32(ent) + 1
			h := e.find(key)
			if e.keys[h] == key {
				ent = int(e.vals[h])
				continue
			}
			e.put(ent)
			ent = int(c)
			if !full {
				e.keys[h], e.vals[h] = key, uint16(next)
				next++
			}
		}
		if err := e.flush(false); err != nil {
			return in, e.size(), err
		}
	}
	if ent >= 0 {
		e.put(ent)
	}
	if e.nacc > 0 {
		e.out = append(e.out, byte(e.acc))
	}
	err = e.flush(true)
	return in, e.size(), err
}

// ratioOf returns the ratio of compression in 256ths, as ncompress counts
// it to decide when to clear the table.
func ratioOf(in, out int64) int64 {
	if in <= 0x007fffff {
		return in << 8 / out
	}
	if out >>= 8; out > 0 {
		return in / out
	}
	return 0x7fffffff
}

// decoder decompresses. ncompress shows the bytes of its input buffer when
// it finds damaged data, so the buffer moves and fills as the one of
// ncompress does. One decoder serves every file, because the bytes of the
// last file can show too.
type decoder struct {
	in [bufSize + slack]byte
	// size is the number of bytes in the buffer, and pos the place of
	// the next code, in bits.
	size, pos int
	out       [bufSize]byte
	// outLen is the number of bytes in out.
	outLen int
	w      io.Writer
	// prefix and suffix hold the string of each code: the code of the
	// string without its last byte, and its last byte.
	prefix [1 << maxBits]uint16
	suffix [1 << maxBits]byte
	// stack holds the string of a code, from its end.
	stack [1<<maxBits + 1]byte
}

// write writes p through the buffer. It writes the buffer when it is full,
// so that damaged data gives the same output as from ncompress.
func (d *decoder) write(p []byte) error {
	for len(p) > 0 {
		n := copy(d.out[d.outLen:], p)
		d.outLen += n
		p = p[n:]
		if d.outLen == len(d.out) {
			if err := d.flush(); err != nil {
				return err
			}
		}
	}
	return nil
}

// flush writes what the buffer holds.
func (d *decoder) flush() error {
	n := d.outLen
	d.outLen = 0
	if n == 0 {
		return nil
	}
	if _, err := d.w.Write(d.out[:n]); err != nil {
		return &writeError{err}
	}
	return nil
}

// align moves to the next group of eight codes of the width bits.
func (d *decoder) align(bits int) {
	group := bits * 8
	d.pos = (d.pos + group - 1) / group * group
}

// decode decompresses r into w. started is true when r had a header, so
// that ncompress takes the input as compressed data. The memory is that of
// the decoder, whatever the input holds.
func (d *decoder) decode(ctx context.Context, w io.Writer, r io.Reader) (started bool, err error) {
	d.w, d.outLen, d.size = w, 0, 0
	n := 0
	for d.size < 3 {
		if n, err = read(ctx, r, d.in[d.size:d.size+bufSize]); err != nil {
			return false, err
		}
		if n == 0 {
			break
		}
		d.size += n
	}
	switch {
	case d.size == 0:
		return false, nil
	case d.size < 3 || d.in[0] != magic1 || d.in[1] != magic2:
		return false, errFormat
	}
	limit := int(d.in[2] & bitMask)
	block := d.in[2]&blockMode != 0
	if limit > maxBits {
		return false, bitsError(limit)
	}
	var (
		bits    = minBits
		maxCode = 1<<minBits - 1
		next    = clearCode
		old     = -1
		first   byte
	)
	if block {
		next = firstCode
	}
	for c := range clearCode {
		d.suffix[c] = byte(c)
	}
	d.pos = 3 * 8
	for more := true; more; {
		// Move the rest of the data to the start of the buffer.
		start := min(d.pos/8, d.size)
		copy(d.in[:], d.in[start:d.size])
		d.size -= start
		d.pos = 0
		if d.size < slack {
			if n, err = read(ctx, r, d.in[d.size:d.size+bufSize]); err != nil {
				return true, err
			}
			d.size += n
			more = n > 0
		}
		// Until the end of the input, stop at the end of a group.
		end := d.size*8 - (bits - 1)
		if more {
			end = (d.size - d.size%bits) * 8
		}
		for d.pos < end {
			if next > maxCode {
				d.align(bits)
				bits++
				maxCode = 1<<bits - 1
				if bits == limit {
					maxCode = 1 << limit
				}
				// The data goes on, although the input may have ended.
				more = true
				break
			}
			i := d.pos / 8
			code := (int(d.in[i]) | int(d.in[i+1])<<8 | int(d.in[i+2])<<16) >> (d.pos % 8) & (1<<bits - 1)
			d.pos += bits
			if old < 0 {
				if code >= clearCode {
					return true, corruptError(fmt.Sprintf("oldcode:-1 code:%d\nuncompress: corrupt input\n", code))
				}
				old, first = code, byte(code)
				if err := d.write([]byte{first}); err != nil {
					return true, err
				}
				continue
			}
			if code == clearCode && block {
				d.align(bits)
				next, bits, maxCode = clearCode, minBits, 1<<minBits-1
				more = true
				break
			}
			if code > next {
				return true, d.corrupt(d.pos - bits)
			}
			top := len(d.stack)
			str := code
			if code == next {
				// The code of the entry that this code makes: the last
				// string, and its first byte again.
				top--
				d.stack[top] = first
				str = old
			}
			for str >= clearCode {
				top--
				d.stack[top] = d.suffix[str]
				str = int(d.prefix[str])
			}
			top--
			first = d.suffix[str]
			d.stack[top] = first
			if err := d.write(d.stack[top:]); err != nil {
				return true, err
			}
			if next < 1<<limit {
				d.prefix[next], d.suffix[next] = uint16(old), first
				next++
			}
			old = code
		}
	}
	return true, d.flush()
}

// corrupt returns the error of a code at the bit pos that the table does
// not hold yet.
func (d *decoder) corrupt(pos int) error {
	at := func(i int) byte {
		if i < 0 || i >= len(d.in) {
			return 0
		}
		return d.in[i]
	}
	i := pos / 8
	return corruptError(fmt.Sprintf("insize:%d posbits:%d inbuf:%02X %02X %02X %02X %02X (%d)\nuncompress: corrupt input\n",
		d.size, pos, at(i-1), at(i), at(i+1), at(i+2), at(i+3), pos%8))
}
