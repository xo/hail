package lzo

import (
	"bufio"
	"encoding/binary"
	"errors"
	"hash"
	"hash/adler32"
	"hash/crc32"
	"io"
	"strings"
)

// Encoder writes the members of a file.
type Encoder struct {
	w io.Writer
	c *Compressor
	h Header
	// buf holds the block to write, after room for its sizes and checksums.
	buf []byte
}

// NewEncoder returns an encoder that writes to w. The level is from 1 to 9.
func NewEncoder(w io.Writer, level int) *Encoder {
	return &Encoder{w: w, c: NewCompressor(level)}
}

// Header starts a member with the header h. The caller sets the method and
// the level with [Header.SetLevel].
func (e *Encoder) Header(h *Header) error {
	b := h.Append(nil)
	e.h = *h
	_, err := e.w.Write(b)
	return err
}

// Block writes the bytes of data, at least 1 and at most BlockSize, as one
// block. With a filter, it changes data.
func (e *Encoder) Block(data []byte) error {
	const room = 6 * 4
	var sums []byte
	add := func(flag uint32, b []byte, crc bool) {
		if e.h.Flags&flag != 0 {
			sums = binary.BigEndian.AppendUint32(sums, checksum(b, crc))
		}
	}
	add(AdlerData, data, false)
	add(CRCData, data, true)
	if e.h.Flags&Filtered != 0 && e.h.Filter > 0 {
		filter(data, int(e.h.Filter))
	}
	if cap(e.buf) < room {
		e.buf = make([]byte, room, room+len(data)+len(data)/8+64)
	}
	e.buf = e.c.Append(e.buf[:room], data)
	packed := e.buf[room:]
	if len(packed) < len(data) {
		add(AdlerPacked, packed, false)
		add(CRCPacked, packed, true)
	} else {
		// The block does not get smaller, so it goes in as it is.
		e.buf = append(e.buf[:room], data...)
		packed = e.buf[room:]
	}
	start := room - 8 - len(sums)
	binary.BigEndian.PutUint32(e.buf[start:], uint32(len(data)))
	binary.BigEndian.PutUint32(e.buf[start+4:], uint32(len(packed)))
	copy(e.buf[start+8:], sums)
	_, err := e.w.Write(e.buf[start:])
	return err
}

// End ends the member.
func (e *Encoder) End() error {
	_, err := e.w.Write(make([]byte, 4))
	return err
}

// Decoder reads the members of a file.
type Decoder struct {
	// NoChecksum leaves the checksums of the blocks alone.
	NoChecksum bool

	r *bufio.Reader
	h Header
	// started is true after the first member.
	started bool
	// packed and data hold one block.
	packed, data []byte
}

// NewDecoder returns a decoder of the file r.
func NewDecoder(r io.Reader) *Decoder {
	return &Decoder{r: bufio.NewReaderSize(r, 64<<10)}
}

// Next reads the header of the next member. It returns io.EOF after the last
// one, ErrZeros when only zeros follow, as at the end of a tape, and
// ErrTrailing when other data follows. It returns an [Error] for a fault of the
// header, and io.ErrUnexpectedEOF for a file that is cut.
func (d *Decoder) Next() (*Header, error) {
	magic, err := d.r.Peek(len(Magic))
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	switch {
	case string(magic) == Magic:
	case !d.started:
		return nil, badMagic(string(magic))
	case len(magic) == 0:
		return nil, io.EOF
	default:
		if err := badMagic(string(magic)); !errors.Is(err, ErrNotLzop) {
			return nil, err
		}
		return nil, d.trailing()
	}
	d.started = true
	_, _ = d.r.Discard(len(Magic))
	return d.header()
}

// conversions holds what the last bytes of the magic become when a program
// changes the ends of the lines of a file.
var conversions = []struct {
	tail string
	err  Error
}{
	{"\n\n\x1a", ErrMacToUnix},
	{"\n\n", ErrDOSToUnix},
	{"\n\x1a", ErrDOSToUnix},
	{"\r\r\x1a", ErrUnixToMac},
	{"\r\x1a", ErrDOSToMac},
	{"\r\r\n\x1a", ErrUnixToDOS},
	{"\r\n\x1a\r", ErrUnixToDOS},
	{"\r\n\n", ErrDOSEnd},
}

// badMagic returns the fault of a file that starts with s, and not with the
// magic bytes.
func badMagic(s string) error {
	const head = 5
	if len(s) < len(Magic) {
		return ErrNotLzop
	}
	if s[1:] == Magic[1:] {
		return ErrLines
	}
	// The first byte tells a file that lost its eighth bit.
	tail, ok := strings.CutPrefix(s[1:], Magic[1:head])
	if !ok {
		return ErrNotLzop
	}
	for _, c := range conversions {
		if strings.HasPrefix(tail, c.tail) {
			return c.err
		}
	}
	return ErrText
}

// trailing reads the rest of the file. It returns ErrZeros when it holds only
// zeros, and ErrTrailing otherwise.
func (d *Decoder) trailing() error {
	for {
		c, err := d.r.ReadByte()
		if errors.Is(err, io.EOF) {
			return ErrZeros
		}
		if err != nil {
			return err
		}
		if c != 0 {
			return ErrTrailing
		}
	}
}

// cut returns the error err of a read inside a member.
func cut(err error) error {
	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}

// fields reads the numbers of a header, and keeps their bytes for the
// checksum. After an error, each read gives 0.
type fields struct {
	r   io.Reader
	b   []byte
	err error
}

// next returns the next n bytes, or n zeros.
func (f *fields) next(n int) []byte {
	start := len(f.b)
	f.b = append(f.b, make([]byte, n)...)
	if f.err == nil {
		_, f.err = io.ReadFull(f.r, f.b[start:])
	}
	if f.err != nil {
		clear(f.b[start:])
	}
	return f.b[start:]
}

func (f *fields) uint8() uint8   { return f.next(1)[0] }
func (f *fields) uint16() uint16 { return binary.BigEndian.Uint16(f.next(2)) }
func (f *fields) uint32() uint32 { return binary.BigEndian.Uint32(f.next(4)) }

// header reads a header after its magic bytes.
func (d *Decoder) header() (*Header, error) {
	f := &fields{r: d.r, b: make([]byte, 0, 64)}
	h := Header{Version: f.uint16(), Needed: oldest}
	if f.err == nil && h.Version < oldest {
		return nil, ErrHeader
	}
	h.Library = f.uint16()
	long := h.Version >= needsNothing
	if long {
		h.Needed = f.uint16()
		switch {
		case f.err != nil:
		case h.Needed > Version:
			return nil, ErrNewer
		case h.Needed < oldest:
			return nil, ErrHeader
		}
	}
	h.Method = f.uint8()
	if long {
		h.Level = f.uint8()
	}
	h.Flags = f.uint32()
	if h.Flags&Filtered != 0 {
		h.Filter = f.uint32()
	}
	h.Mode = f.uint32()
	h.ModTime = int64(f.uint32())
	if long {
		h.ModTime |= int64(f.uint32()) << 32
	}
	h.Name = string(f.next(int(f.uint8())))
	crc := h.Flags&CRCHeader != 0
	want := checksum(f.b, crc)
	sum := f.uint32()
	switch {
	case f.err != nil:
		return nil, cut(f.err)
	case sum != want:
		return nil, ErrSum
	case h.Method < 1 || h.Method > 3:
		return nil, ErrMethod
	case h.Level > 9:
		return nil, ErrLevel
	case h.Level == 0:
		h.NoLevel = true
		h.Level = [...]uint8{1: 3, 2: 1, 3: 9}[h.Method]
	}
	if h.Flags&ExtraField != 0 {
		if err := d.extra(crc); err != nil {
			return nil, err
		}
	}
	d.h = h
	if h.Flags&^uint32(knownFlags) != 0 {
		return &h, ErrFlags
	}
	return &h, nil
}

// extra skips the extra field of a header, after a look at its checksum.
func (d *Decoder) extra(crc bool) error {
	size, err := d.r.Peek(4)
	if err != nil {
		return cut(err)
	}
	n := int64(binary.BigEndian.Uint32(size)) + 4
	var sum hash.Hash32 = adler32.New()
	if crc {
		sum = crc32.NewIEEE()
	}
	if _, err := io.CopyN(sum, d.r, n); err != nil {
		return cut(err)
	}
	var want [4]byte
	if _, err := io.ReadFull(d.r, want[:]); err != nil {
		return cut(err)
	}
	if binary.BigEndian.Uint32(want[:]) != sum.Sum32() {
		return ErrHeader
	}
	return nil
}

// block is the head of a block.
type block struct {
	// size is the number of bytes that the block gives, and packed the
	// number that it takes in the file.
	size, packed int
	// data and stored hold the checksums, the Adler-32 first.
	data, stored [2]uint32
	// packedFlags holds the flags of the checksums in stored.
	packedFlags uint32
}

// head reads the head of the next block. It returns io.EOF at the end of the
// member.
func (d *Decoder) head() (block, error) {
	f := &fields{r: d.r, b: make([]byte, 0, 24)}
	var b block
	size := f.uint32()
	switch {
	case f.err != nil:
		return b, cut(f.err)
	case size == 0:
		return b, io.EOF
	case size == split:
		return b, ErrSplit
	case size > maxBlockSize:
		return b, ErrBlock
	}
	packed := f.uint32()
	if f.err != nil {
		return b, cut(f.err)
	}
	if packed == 0 || packed > size {
		return b, ErrBlock
	}
	b.size, b.packed = int(size), int(packed)
	for i, flag := range [...]uint32{AdlerData, CRCData} {
		if d.h.Flags&flag != 0 {
			b.data[i] = f.uint32()
		}
	}
	for i, flag := range [...]uint32{AdlerPacked, CRCPacked} {
		switch {
		case d.h.Flags&flag == 0:
		case packed < size:
			b.stored[i] = f.uint32()
			b.packedFlags |= flag
		case d.h.Flags&Filtered != 0:
			// The checksum of the data is from before the filter. lzop
			// compares it with the bytes from after it, and cannot read
			// such a block, not even its own.
		case d.h.Flags&[...]uint32{AdlerData, CRCData}[i] != 0:
			// The data is the compressed data too.
			b.stored[i] = b.data[i]
			b.packedFlags |= flag
		}
	}
	if f.err != nil {
		return b, cut(f.err)
	}
	return b, nil
}

// Skip skips the next block, and returns the number of bytes that it gives
// and that it takes in the file. It looks at no checksum. It returns io.EOF at
// the end of the member.
func (d *Decoder) Skip() (size, packed int, err error) {
	b, err := d.head()
	if err != nil {
		return 0, 0, err
	}
	if _, err := d.r.Discard(b.packed); err != nil {
		return 0, 0, cut(err)
	}
	return b.size, b.packed, nil
}

// Block returns the data of the next block, which is good until the next
// call. It returns io.EOF at the end of the member.
func (d *Decoder) Block() ([]byte, error) {
	b, err := d.head()
	if err != nil {
		return nil, err
	}
	if err := d.read(b.packed); err != nil {
		return nil, err
	}
	data := d.packed
	if !d.good(data, b.stored, b.packedFlags&AdlerPacked, b.packedFlags&CRCPacked) {
		return nil, ErrPackedSum
	}
	if b.packed < b.size {
		if b.size > b.packed*maxRatio {
			// No data gives so many bytes, so do not take the memory.
			return nil, ErrData
		}
		if cap(d.data) < b.size {
			d.data = make([]byte, max(b.size, min(2*cap(d.data), BlockSize)))
		}
		data = d.data[:b.size]
		if err := Decompress(data, d.packed); err != nil {
			return nil, ErrData
		}
	}
	if d.h.Flags&Filtered != 0 && d.h.Filter > 0 {
		if d.h.Filter > maxFilter {
			return nil, ErrFilter
		}
		unfilter(data, int(d.h.Filter))
	}
	if !d.good(data, b.data, d.h.Flags&AdlerData, d.h.Flags&CRCData) {
		return nil, ErrDataSum
	}
	return data, nil
}

// good reports whether data has the Adler-32 and the CRC-32 in sums, when adler
// and crc are not 0.
func (d *Decoder) good(data []byte, sums [2]uint32, adler, crc uint32) bool {
	if d.NoChecksum {
		return true
	}
	return (adler == 0 || checksum(data, false) == sums[0]) &&
		(crc == 0 || checksum(data, true) == sums[1])
}

// read reads n bytes into d.packed. The buffer grows with the data, so a size
// that the file does not hold takes no memory.
func (d *Decoder) read(n int) error {
	d.packed = d.packed[:0]
	for len(d.packed) < n {
		if len(d.packed) == cap(d.packed) {
			d.packed = append(d.packed, make([]byte, min(n-len(d.packed), max(len(d.packed), 64<<10)))...)[:len(d.packed)]
		}
		k := min(n, cap(d.packed))
		m, err := io.ReadFull(d.r, d.packed[len(d.packed):k])
		d.packed = d.packed[:len(d.packed)+m]
		if err != nil {
			return cut(err)
		}
	}
	return nil
}
