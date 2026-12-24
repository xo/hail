package lzip

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
)

// This file reads the members of a .lz file. A member is a header of 6
// bytes, an LZMA stream that ends with a marker, and a trailer of 20 bytes.
// The properties of LZMA are always lc=3, lp=0 and pb=2, so the decoder has
// tables of a fixed size. The manual of lzip describes the format.

// The sizes of the parts of a member.
const (
	headerSize  = 6
	trailerSize = 20
	// minMemberSize is the size of a member without data.
	minMemberSize = 36
)

// magic starts each member.
const magic = "LZIP"

// The limits of the size of the dictionary.
const (
	minDictBits = 12
	maxDictBits = 29
	minDictSize = 1 << minDictBits
	maxDictSize = 1 << maxDictBits
)

// header is the header of a member.
type header [headerSize]byte

// goodMagic reports whether h starts with the magic bytes.
func (h *header) goodMagic() bool {
	return string(h[:4]) == magic
}

// version returns the version of the format.
func (h *header) version() int {
	return int(h[4])
}

// dictSize returns the size of the dictionary, or 0 for a bad size.
func (h *header) dictSize() int {
	bits := h[5] & 0x1f
	if bits < minDictBits || bits > maxDictBits {
		return 0
	}
	size := 1 << bits
	// lzip takes the smallest dictionary with a fraction, and ignores it.
	return max(size-size/16*int(h[5]>>5), minDictSize)
}

// check returns the error of the version or the dictionary, or nil.
func (h *header) check() error {
	switch {
	case h.version() != 1:
		return formatError(fmt.Sprintf("Version %d member format not supported.", h.version()))
	case h.dictSize() == 0:
		return errDict
	}
	return nil
}

// isPrefix reports whether the bytes p, which end the file, can be the start
// of a header.
func isPrefix(p []byte) bool {
	n := min(len(p), len(magic))
	return n > 0 && string(p[:n]) == magic[:n]
}

// isCorrupt reports whether h looks like a header with one or two bad bytes
// in its magic bytes.
func (h *header) isCorrupt() bool {
	n := 0
	for i := range len(magic) {
		if h[i] == magic[i] {
			n++
		}
	}
	return n == 2 || n == 3
}

// formatError is an error in the data of a file. Its text is the message of
// lzip, which can have more than one line.
type formatError string

func (e formatError) Error() string {
	return string(e)
}

// The errors in the data that have a fixed text.
const (
	errDict  = formatError("Invalid dictionary size in member header.")
	errMagic = formatError("Bad magic number (file not in lzip format).")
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

// writeError is an error of a write to the output.
type writeError struct {
	err error
}

func (e *writeError) Error() string {
	return e.err.Error()
}

func (e *writeError) Unwrap() error {
	return e.err
}

// member holds what the decoder knows of a member after its end.
type member struct {
	dict int
	crc  uint32
	// data is the size of the data, and size the size of the member.
	data, size int64
}

// The numbers of the states and the probabilities of LZMA.
const (
	numStates  = 12
	posStates  = 4
	lenStates  = 4
	litContext = 8
	// probInit is the first value of a probability, one half.
	probInit = 1 << 10
	// numSpecial is the number of probabilities for the low bits of the
	// distances from 4 to 127.
	numSpecial = 128
	marker     = 0xffffffff
)

// lenModel holds the probabilities of a length.
type lenModel struct {
	choice, choice2 uint16
	low, mid        [posStates][8]uint16
	high            [256]uint16
}

// model holds the probabilities of a stream.
type model struct {
	match                  [numStates][posStates]uint16
	rep, rep0, rep1, rep2  [numStates]uint16
	long                   [numStates][posStates]uint16
	literal                [litContext][0x300]uint16
	slot                   [lenStates][64]uint16
	special                [numSpecial]uint16
	align                  [16]uint16
	matchLength, repLength lenModel
}

// fill sets each probability in p to one half.
func fill(p []uint16) {
	for i := range p {
		p[i] = probInit
	}
}

func (l *lenModel) reset() {
	l.choice, l.choice2 = probInit, probInit
	for i := range posStates {
		fill(l.low[i][:])
		fill(l.mid[i][:])
	}
	fill(l.high[:])
}

func (m *model) reset() {
	for i := range numStates {
		fill(m.match[i][:])
		fill(m.long[i][:])
	}
	fill(m.rep[:])
	fill(m.rep0[:])
	fill(m.rep1[:])
	fill(m.rep2[:])
	for i := range litContext {
		fill(m.literal[i][:])
	}
	for i := range lenStates {
		fill(m.slot[i][:])
	}
	fill(m.special[:])
	fill(m.align[:])
	m.matchLength.reset()
	m.repLength.reset()
}

// chunk is the size of the buffer of the input, the first size of the
// dictionary, and the size of a write.
const chunk = 64 << 10

// decoder reads members from r and writes their data to w. Its memory grows
// with the data of a member up to the size of the dictionary, so that a
// short file cannot take much memory with a large dictionary in its header.
type decoder struct {
	ctx context.Context
	r   io.Reader
	w   io.Writer
	// err is the first error of a read, a write or the context.
	err error

	// in[pos:end] is the input that is not used, and base the offset of
	// in[0] in the file.
	in       []byte
	pos, end int
	base     int64
	eof      bool

	// code and width are the state of the range decoder.
	code, width uint32

	// win is the dictionary, a ring once it has its full size. next is
	// the place of the next byte, limit the place to write the output,
	// and flushed the start of what was not written.
	win                  []byte
	next, limit, flushed int
	full                 int
	total                int64
	crc                  uint32

	m model
}

// newDecoder returns a decoder.
func newDecoder(ctx context.Context, w io.Writer, r io.Reader) *decoder {
	return &decoder{ctx: ctx, r: r, w: w, in: make([]byte, chunk)}
}

// offset returns the offset of the next byte in the file.
func (d *decoder) offset() int64 {
	return d.base + int64(d.pos)
}

// more reads more of the input. It returns false at its end.
func (d *decoder) more() bool {
	if d.pos < d.end {
		return true
	}
	if d.eof {
		return false
	}
	d.base += int64(d.end)
	d.pos, d.end = 0, 0
	for d.end == 0 {
		n, err := d.r.Read(d.in)
		d.end = n
		if err != nil {
			d.eof = true
			if !errors.Is(err, io.EOF) && d.err == nil {
				d.err = &readError{err}
			}
			break
		}
	}
	return d.end > 0
}

// read copies the next bytes to p, and returns how many there were.
func (d *decoder) read(p []byte) int {
	n := 0
	for n < len(p) && d.more() {
		k := copy(p[n:], d.in[d.pos:d.end])
		d.pos += k
		n += k
	}
	return n
}

// nextByte returns the next byte. After the end it returns pad, and the
// caller finds the end later.
func (d *decoder) nextByte() uint32 {
	if d.pos >= d.end && !d.more() {
		return pad
	}
	b := d.in[d.pos]
	d.pos++
	return uint32(b)
}

// pad is the byte that the range decoder reads after the end of the file. A
// marker has only bits that are set, so with this byte lzip finds the marker
// of a file that ends inside it, and says that the trailer is missing.
const pad = 0xff

// normalize keeps the width of the range decoder above 24 bits.
func (d *decoder) normalize() {
	if d.width < 1<<24 {
		d.width <<= 8
		d.code = d.code<<8 | d.nextByte()
	}
}

// bit reads a bit with the probability p.
func (d *decoder) bit(p *uint16) uint32 {
	if d.width < 1<<24 {
		d.width <<= 8
		d.code = d.code<<8 | d.nextByte()
	}
	v := *p
	bound := d.width >> 11 * uint32(v)
	if d.code < bound {
		d.width = bound
		*p = v + (1<<11-v)>>5
		return 0
	}
	d.width -= bound
	d.code -= bound
	*p = v - v>>5
	return 1
}

// tree reads n bits with a tree of probabilities, the high bit first.
func (d *decoder) tree(p []uint16, n int) uint32 {
	i := uint32(1)
	for range n {
		i = i<<1 | d.bit(&p[i])
	}
	return i - 1<<n
}

// reverseTree reads n bits, the low bit first.
func (d *decoder) reverseTree(p []uint16, n int) uint32 {
	i, v := uint32(1), uint32(0)
	for k := range n {
		b := d.bit(&p[i])
		i = i<<1 | b
		v |= b << k
	}
	return v
}

// direct reads n bits that have no probability.
func (d *decoder) direct(n int) uint32 {
	v := uint32(0)
	for range n {
		d.normalize()
		d.width >>= 1
		v <<= 1
		if d.code >= d.width {
			d.code -= d.width
			v |= 1
		}
	}
	return v
}

// length reads a length, from 2 to 273.
func (d *decoder) length(l *lenModel, pos int) int {
	if d.bit(&l.choice) == 0 {
		return 2 + int(d.tree(l.low[pos][:], 3))
	}
	if d.bit(&l.choice2) == 0 {
		return 10 + int(d.tree(l.mid[pos][:], 3))
	}
	return 18 + int(d.tree(l.high[:], 8))
}

// distance reads the distance of a match of the length n, less one.
func (d *decoder) distance(n int) uint32 {
	slot := d.tree(d.m.slot[min(n-2, lenStates-1)][:], 6)
	if slot < 4 {
		return slot
	}
	bits := int(slot>>1) - 1
	dist := (2 | slot&1) << bits
	if slot < 14 {
		return dist + d.reverseTree(d.m.special[dist-slot:], bits)
	}
	return dist + d.direct(bits-4)<<4 + d.reverseTree(d.m.align[:], 4)
}

// flush writes the data that was not written.
func (d *decoder) flush() {
	p := d.win[d.flushed:d.next]
	d.flushed = d.next
	if len(p) == 0 {
		return
	}
	d.total += int64(len(p))
	d.crc = crc32.Update(d.crc, crc32.IEEETable, p)
	if d.err != nil {
		return
	}
	if err := d.ctx.Err(); err != nil {
		d.err = err
		return
	}
	if _, err := d.w.Write(p); err != nil {
		d.err = &writeError{err}
	}
}

// advance makes a place for the next byte, after next came to limit.
func (d *decoder) advance() {
	d.flush()
	if d.next == len(d.win) {
		if len(d.win) < d.full {
			win := make([]byte, min(2*len(d.win), d.full))
			copy(win, d.win)
			d.win = win
		} else {
			d.next, d.flushed = 0, 0
		}
	}
	d.limit = min(d.next+chunk, len(d.win))
}

// put adds the byte b to the data.
func (d *decoder) put(b byte) {
	if d.next == d.limit {
		d.advance()
	}
	d.win[d.next] = b
	d.next++
}

// back returns the byte that is dist+1 bytes back. Before the start of the
// data each byte is 0.
func (d *decoder) back(dist uint32) byte {
	i := d.next - 1 - int(dist)
	if i < 0 {
		if d.size() == 0 {
			return 0
		}
		i += len(d.win)
	}
	return d.win[i]
}

// size returns the size of the data of the member.
func (d *decoder) size() int64 {
	return d.total + int64(d.next-d.flushed)
}

// repeat copies n bytes from dist+1 bytes back.
func (d *decoder) repeat(dist uint32, n int) {
	from := d.next - 1 - int(dist)
	if from >= 0 && d.next+n <= d.limit {
		// The two parts can overlap, so copy cannot do it.
		p := d.win[from : d.next+n]
		for i := int(dist) + 1; i < len(p); i++ {
			p[i] = p[i-int(dist)-1]
		}
		d.next += n
		return
	}
	for range n {
		d.put(d.back(dist))
	}
}

// member decodes a member after its header h. An error in the data is a
// formatError.
func (d *decoder) member(h *header) (member, error) {
	start := d.offset() - headerSize
	info := member{dict: h.dictSize()}
	d.full = max(info.dict, chunk)
	if len(d.win) == 0 {
		d.win = make([]byte, chunk)
	}
	if len(d.win) > d.full {
		d.win = d.win[:d.full]
	}
	d.next, d.flushed, d.total, d.crc = 0, 0, 0, 0
	d.limit = min(chunk, len(d.win))
	d.m.reset()
	err := d.stream(uint32(info.dict))
	d.flush()
	if d.err != nil {
		return info, d.err
	}
	if err != nil {
		return info, err
	}
	// The call changes info, so it cannot be in the return statement. Go does
	// not say which of the two values such a statement reads first.
	err = d.trailer(&info, start)
	return info, err
}

// stream decodes an LZMA stream up to its marker.
func (d *decoder) stream(dict uint32) error {
	first := d.nextByte()
	d.code, d.width = 0, 0xffffffff
	for range 4 {
		d.code = d.code<<8 | d.nextByte()
	}
	if first != 0 {
		return formatError("Nonzero first LZMA byte.")
	}
	m := &d.m
	state := 0
	var rep [4]uint32
	for d.pos < d.end || d.more() {
		if d.err != nil {
			return d.err
		}
		// The size of each write is a multiple of 4 bytes, so the place in
		// the dictionary gives the state of the position.
		pos := d.next % posStates
		if d.bit(&m.match[state][pos]) == 0 {
			lit := &m.literal[d.back(0)>>5]
			if state < 7 {
				d.put(byte(d.tree(lit[:], 8)))
			} else {
				d.put(d.matched(lit, d.back(rep[0])))
			}
			switch {
			case state < 4:
				state = 0
			case state < 10:
				state -= 3
			default:
				state -= 6
			}
			continue
		}
		var n int
		if d.bit(&m.rep[state]) != 0 {
			if d.bit(&m.rep0[state]) == 0 {
				if d.bit(&m.long[state][pos]) == 0 {
					d.put(d.back(rep[0]))
					state = after(state, 9)
					continue
				}
			} else {
				i := 1
				if d.bit(&m.rep1[state]) != 0 {
					i = 2 + int(d.bit(&m.rep2[state]))
				}
				dist := rep[i]
				copy(rep[1:i+1], rep[:i])
				rep[0] = dist
			}
			n = d.length(&m.repLength, pos)
			state = after(state, 8)
		} else {
			n = d.length(&m.matchLength, pos)
			dist := d.distance(n)
			if dist == marker {
				d.normalize()
				if n != 2 {
					return formatError(fmt.Sprintf("Unsupported marker code '%d'", n))
				}
				return nil
			}
			if dist >= dict || int64(dist) >= d.size() {
				return formatError("Decoder error at pos " + number(d.offset()))
			}
			rep[3], rep[2], rep[1], rep[0] = rep[2], rep[1], rep[0], dist
			state = after(state, 7)
		}
		d.repeat(rep[0], n)
	}
	return formatError("File ends unexpectedly at pos " + number(d.offset()))
}

// after returns the state after a match, where s is the state after a match
// that follows a literal.
func after(state, s int) int {
	switch {
	case state < 7:
		return s
	case s == 7:
		return 10
	}
	return 11
}

// matched reads a literal after a match. b is the byte that would follow the
// match, and it chooses the probabilities while its bits are the same.
func (d *decoder) matched(p *[0x300]uint16, b byte) byte {
	i, m := uint32(1), uint32(b)
	for i < 0x100 {
		m <<= 1
		want := m & 0x100
		bit := d.bit(&p[0x100+want+i])
		i = i<<1 | bit
		if want>>8 != bit {
			for i < 0x100 {
				i = i<<1 | d.bit(&p[i])
			}
		}
	}
	return byte(i)
}

// trailer reads the trailer of the member that starts at the offset start,
// and compares it with the data.
func (d *decoder) trailer(info *member, start int64) error {
	var t [trailerSize]byte
	text := ""
	if n := d.read(t[:]); n < len(t) {
		text = fmt.Sprintf("Trailer truncated at trailer position %d; some checks may fail.\n", n)
	}
	if d.err != nil {
		return d.err
	}
	info.crc, info.data, info.size = d.crc, d.total, d.offset()-start
	if crc := binary.LittleEndian.Uint32(t[:]); crc != info.crc {
		text += fmt.Sprintf("CRC mismatch; stored %08X, computed %08X\n", crc, info.crc)
	}
	if n := binary.LittleEndian.Uint64(t[4:]); n != uint64(info.data) {
		text += fmt.Sprintf("Data size mismatch; stored %s (0x%X), computed %s (0x%X)\n",
			numberOf(n), n, number(info.data), info.data)
	}
	if n := binary.LittleEndian.Uint64(t[12:]); n != uint64(info.size) {
		text += fmt.Sprintf("Member size mismatch; stored %s (0x%X), computed %s (0x%X)\n",
			numberOf(n), n, number(info.size), info.size)
	}
	if text != "" {
		return formatError(text[:len(text)-1])
	}
	return nil
}
