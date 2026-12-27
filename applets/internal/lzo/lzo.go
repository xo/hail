// Package lzo reads and writes the files of lzop, and the blocks of LZO1X in
// them, for the applets lzop and tar. It holds no code of lzop or of the
// library LZO, which are under the GPL. The decoder is written from the
// description of the stream in the documentation of the Linux kernel
// (Documentation/staging/lzo.rst). The format of a file comes from the
// reader of lzop files in libarchive, which is under the BSD license, and
// from the files that lzop 1.04 writes and reads.
//
// A file holds one member or more. A member is a header with a checksum, a
// row of blocks, and a size of 0 at the end. Each block has its two sizes,
// its checksums and its data. Every number is big endian.
package lzo

import (
	"encoding/binary"
	"errors"
	"hash/adler32"
	"hash/crc32"
	"io"
)

// Magic starts each member.
const Magic = "\x89LZO\x00\r\n\x1a\n"

// The versions in a header.
const (
	// Version is the version of lzop that a new header names.
	Version = 0x1040
	// library is the version of LZO that a new header names.
	library = 0x20a0
	// oldest is the lowest version of a good header.
	oldest = 0x0900
	// needsNothing, needsFilter and needsMore are the versions that a reader
	// needs for a plain member, for a filter, and for a CRC-32 or a path.
	needsNothing = 0x0940
	needsFilter  = 0x0950
	needsMore    = 0x1001
)

// The flags of a header.
const (
	AdlerData     = 1 << 0
	AdlerPacked   = 1 << 1
	FromStdin     = 1 << 2
	ToStdout      = 1 << 3
	ExtraField    = 1 << 6
	CRCData       = 1 << 8
	CRCPacked     = 1 << 9
	Multipart     = 1 << 10
	Filtered      = 1 << 11
	CRCHeader     = 1 << 12
	HasPath       = 1 << 13
	SystemUnix    = 3 << 24
	knownFlags    = 0x3fff | 0x00f00000 | 0xff000000
	systemShift   = 24
	maxFilter     = 16
	maxNameLength = 255
)

const (
	// BlockSize is the number of bytes in each block of a new file.
	BlockSize = 256 << 10
	// maxBlockSize is the largest block that the format allows. lzop 1.04
	// reads no block above BlockSize.
	maxBlockSize = 64 << 20
	// maxRatio bounds the number of bytes that a byte of a block can give.
	maxRatio = 255
	// split is the size that marks a file of several volumes.
	split = 1<<32 - 1
)

// Error is a fault of a file, in the words of lzop.
type Error string

// Error satisfies the error interface.
func (e Error) Error() string { return string(e) }

// The faults of a header.
const (
	ErrNotLzop   = Error("not a lzop file")
	ErrText      = Error("header corrupted (transmitted in text mode ?)")
	ErrLines     = Error("header corrupted (end of line conversion ?)")
	ErrMacToUnix = Error("header corrupted (Mac -> UNIX conversion ?)")
	ErrUnixToMac = Error("header corrupted (UNIX -> Mac conversion ?)")
	ErrDOSToUnix = Error("header corrupted (DOS -> UNIX conversion ?)")
	ErrUnixToDOS = Error("header corrupted (UNIX -> DOS conversion ?)")
	ErrDOSToMac  = Error("header corrupted (DOS -> Mac conversion ?)")
	ErrDOSEnd    = Error("header corrupted (DOS EOF conversion ?)")
	ErrHeader    = Error("header corrupted")
	ErrSum       = Error("header corrupted (checksum error)")
	ErrNewer     = Error("you need a newer version of lzop")
	ErrMethod    = Error("unknown compression method -- get a newer version of lzop")
	ErrLevel     = Error("unknown compression level -- get a newer version of lzop")
	// ErrFlags comes with a header. A caller can go on after it.
	ErrFlags = Error("unknown header flags -- get a newer version of lzop")
)

// The faults of a block.
const (
	ErrBlock     = Error("lzop file corrupted")
	ErrSplit     = Error("this file is a split lzop file")
	ErrFilter    = Error("Invalid filter")
	ErrData      = Error("Compressed data violation")
	ErrDataSum   = Error("Checksum error")
	ErrPackedSum = Error("Checksum error (lzop file corrupted)")
)

// What can follow the last member of a file.
var (
	// ErrZeros says that zeros follow it, and nothing else.
	ErrZeros = errors.New("trailing zeros")
	// ErrTrailing says that other data than zeros follows it.
	ErrTrailing = errors.New("trailing garbage")
)

// Header is the header of a member.
type Header struct {
	// Version is the version of lzop that wrote the member, Library that of
	// LZO, and Needed that of lzop that can read it.
	Version, Library, Needed uint16
	// Method is 1 for LZO1X-1, 2 for LZO1X-1(15) and 3 for LZO1X-999. The
	// decoder is the same for each of them.
	Method, Level uint8
	// NoLevel is true when the header that was read had no level. Level is
	// then the default of the method.
	NoLevel bool
	Flags   uint32
	// Filter is the distance of the filter, or 0.
	Filter uint32
	// Mode is the mode of the file as Unix writes it, or 0.
	Mode uint32
	// ModTime is the time of the file in seconds, or 0.
	ModTime int64
	// Name is the name of the file, or "". It comes from the file, so it
	// can hold any byte.
	Name string
}

// System returns the number of the system that wrote the member.
func (h *Header) System() int {
	return int(h.Flags >> systemShift)
}

// SetLevel sets the method and the level for a level from 1 to 9, as lzop
// writes them.
func (h *Header) SetLevel(level int) {
	switch {
	case level == 1:
		h.Method, h.Level = 2, 1
	case level < levelBest:
		h.Method, h.Level = 1, 5
	default:
		h.Method, h.Level = 3, uint8(level)
	}
}

// Append appends the header to b, with the magic bytes before it and its
// checksum after it. It sets the versions, and cuts a name of more than 255
// bytes.
func (h *Header) Append(b []byte) []byte {
	h.Version, h.Library, h.Needed = Version, library, needsNothing
	switch {
	case h.Flags&(CRCHeader|HasPath) != 0:
		h.Needed = needsMore
	case h.Flags&Filtered != 0:
		h.Needed = needsFilter
	}
	h.Name = h.Name[:min(len(h.Name), maxNameLength)]
	b = append(b, Magic...)
	start := len(b)
	b = binary.BigEndian.AppendUint16(b, h.Version)
	b = binary.BigEndian.AppendUint16(b, h.Library)
	b = binary.BigEndian.AppendUint16(b, h.Needed)
	b = append(b, h.Method, h.Level)
	b = binary.BigEndian.AppendUint32(b, h.Flags)
	if h.Flags&Filtered != 0 {
		b = binary.BigEndian.AppendUint32(b, h.Filter)
	}
	b = binary.BigEndian.AppendUint32(b, h.Mode)
	b = binary.BigEndian.AppendUint32(b, uint32(h.ModTime))
	b = binary.BigEndian.AppendUint32(b, uint32(h.ModTime>>32))
	b = append(b, uint8(len(h.Name)))
	b = append(b, h.Name...)
	return binary.BigEndian.AppendUint32(b, checksum(b[start:], h.Flags&CRCHeader != 0))
}

// checksum returns the CRC-32 of b, or its Adler-32.
func checksum(b []byte, crc bool) uint32 {
	if crc {
		return crc32.ChecksumIEEE(b)
	}
	return adler32.Checksum(b)
}

// filter replaces each byte of b by its difference from the byte at the
// distance n before it.
func filter(b []byte, n int) {
	for i := len(b) - 1; i >= n; i-- {
		b[i] -= b[i-n]
	}
}

// unfilter undoes filter.
func unfilter(b []byte, n int) {
	for i := n; i < len(b); i++ {
		b[i] += b[i-n]
	}
}

// NewReader returns a reader of the data of each member of r. It reads the
// first header before it returns.
func NewReader(r io.Reader) (io.Reader, error) {
	d := NewDecoder(r)
	if _, err := d.Next(); err != nil {
		return nil, err
	}
	return &reader{d: d}, nil
}

// reader joins the data of the members of a file.
type reader struct {
	d *Decoder
	// data holds what the last block gave and no read took.
	data []byte
}

func (r *reader) Read(p []byte) (int, error) {
	for len(r.data) == 0 {
		b, err := r.d.Block()
		if errors.Is(err, io.EOF) {
			if _, err = r.d.Next(); errors.Is(err, ErrZeros) || errors.Is(err, ErrTrailing) {
				// lzop at most warns, and has all the data.
				err = io.EOF
			}
		}
		if err != nil {
			return 0, err
		}
		r.data = b
	}
	n := copy(p, r.data)
	r.data = r.data[n:]
	return n, nil
}

// NewWriter returns a writer that compresses to one member of w at the
// default level, as lzop does with its standard input. modTime is the time in
// the header, in seconds. Close ends the member, and does not close w.
func NewWriter(w io.Writer, modTime int64) (io.WriteCloser, error) {
	h := Header{Flags: SystemUnix | FromStdin | ToStdout | AdlerData, ModTime: modTime}
	h.SetLevel(LevelDefault)
	e := NewEncoder(w, LevelDefault)
	if err := e.Header(&h); err != nil {
		return nil, err
	}
	return &writer{e: e}, nil
}

// writer gathers whole blocks.
type writer struct {
	e   *Encoder
	buf []byte
}

func (w *writer) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		k := min(len(p), BlockSize-len(w.buf))
		w.buf = append(w.buf, p[:k]...)
		p = p[k:]
		if len(w.buf) == BlockSize {
			if err := w.flush(); err != nil {
				return n - len(p), err
			}
		}
	}
	return n, nil
}

// flush writes the block in the buffer.
func (w *writer) flush() error {
	err := w.e.Block(w.buf)
	w.buf = w.buf[:0]
	return err
}

func (w *writer) Close() error {
	if len(w.buf) > 0 {
		if err := w.flush(); err != nil {
			return err
		}
	}
	return w.e.End()
}
