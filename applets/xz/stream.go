package xz

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"hash"
	"hash/crc32"
	"hash/crc64"
	"io"

	"github.com/ulikunitz/xz/lzma"
)

// This file reads the .xz format, as the file format of XZ Utils 1.2.1
// describes it, with the results of the stream decoder of liblzma. The
// module github.com/ulikunitz/xz decodes the LZMA2 data of each block. The
// applet reads the headers, the index and the checks itself, so that each
// fault gives the error that xz gives.

// codeError is a result of liblzma that is an error or a warning, with
// the text that xz prints for it.
type codeError string

func (e codeError) Error() string {
	return string(e)
}

// The results of liblzma, as message_strm of xz names them.
const (
	errFormat      codeError = "File format not recognized"
	errOptions     codeError = "Unsupported options"
	errData        codeError = "Compressed data is corrupt"
	errBuf         codeError = "Unexpected end of input"
	errMem         codeError = "Memory usage limit reached"
	warnCheckUnsup codeError = "Unsupported type of integrity check; not verifying file integrity"
)

// The magic bytes of a stream header and of a stream footer.
var (
	headerMagic = []byte{0xfd, '7', 'z', 'X', 'Z', 0}
	footerMagic = []byte{'Y', 'Z'}
)

// checkSizes holds the size of the check of each check ID.
var checkSizes = [16]int{0, 4, 4, 4, 8, 8, 8, 16, 16, 16, 32, 32, 32, 64, 64, 64}

// source is the compressed input. It counts the bytes that the decoder
// takes, and remembers that the input ended, so that a fault where the
// input ends is "Unexpected end of input" and not "Compressed data is
// corrupt".
type source struct {
	r *bufio.Reader
	// n counts the bytes taken.
	n int64
	// ended is true after a read found the end of the input.
	ended bool
	// err is an error of the input other than its end.
	err error
}

// Read reads from the input.
func (s *source) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	s.n += int64(n)
	s.note(err)
	return n, err
}

// ReadByte reads one byte from the input.
func (s *source) ReadByte() (byte, error) {
	c, err := s.r.ReadByte()
	if err == nil {
		s.n++
	}
	s.note(err)
	return c, err
}

// note remembers the error err of a read.
func (s *source) note(err error) {
	switch {
	case err == nil:
	case errors.Is(err, io.EOF):
		s.ended = true
	case s.err == nil:
		s.err = err
	}
}

// full reads len(p) bytes. It returns errBuf when the input ends first.
func (s *source) full(p []byte) error {
	if _, err := io.ReadFull(s, p); err != nil {
		return s.fault(err)
	}
	return nil
}

// fault returns the error to report for the error err of a decoder: the
// error of the input, errBuf when the input ended, or errData.
func (s *source) fault(err error) error {
	var ce codeError
	switch {
	case s.err != nil:
		return &readError{s.err}
	case errors.As(err, &ce):
		return ce
	case s.ended:
		return errBuf
	}
	return errData
}

// readError is an error of a read of the input, which xz reports as
// "Read error".
type readError struct {
	err error
}

func (e *readError) Error() string {
	return e.err.Error()
}

func (e *readError) Unwrap() error {
	return e.err
}

// sink takes the decoded data. warn reports a warning, such as an
// unsupported check, and decoding goes on.
type sink struct {
	w    io.Writer
	warn func(codeError)
	// n counts the bytes written.
	n int64
	// ignoreCheck skips the check of each block (--ignore-check).
	ignoreCheck bool
	// limit is the most memory for a dictionary, or 0 for no limit. need is
	// the memory that was above it.
	limit, need uint64
}

// reserve returns errMem when need bytes of memory are above the limit.
func (k *sink) reserve(need uint64) error {
	if k.limit > 0 && need > k.limit {
		k.need = need
		return errMem
	}
	return nil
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

// write writes p to the output.
func (k *sink) write(p []byte) error {
	if len(p) == 0 {
		return nil
	}
	n, err := k.w.Write(p)
	k.n += int64(n)
	if err != nil {
		return &writeError{err}
	}
	return nil
}

// record is the record of one block in an index.
type record struct {
	unpadded, uncompressed uint64
}

// streamFlags reads the two bytes of the flags of a stream, and returns
// the check ID.
func streamFlags(b []byte) (int, error) {
	if b[0] != 0 || b[1]&0xf0 != 0 {
		return 0, errOptions
	}
	return int(b[1] & 0x0f), nil
}

// decodeXZ decodes the .xz streams of src into dst. With single, it stops
// after the first stream and leaves the rest of the input.
func decodeXZ(src *source, dst *sink, single bool) error {
	first := true
	for {
		if err := decodeStream(src, dst, first); err != nil {
			return err
		}
		if single {
			return nil
		}
		first = false
		// Stream padding: groups of four zero bytes, then the end of
		// the input or another stream.
		pad := 0
		for {
			c, err := src.ReadByte()
			if err != nil {
				if src.err != nil {
					return &readError{src.err}
				}
				if pad%4 != 0 {
					return errData
				}
				return nil
			}
			if c != 0 {
				if pad%4 != 0 {
					return errData
				}
				if err := src.r.UnreadByte(); err != nil {
					return err
				}
				src.n--
				break
			}
			pad++
		}
	}
}

// decodeStream decodes one stream. first is true for the first stream of
// the input, whose magic bytes the caller checked.
func decodeStream(src *source, dst *sink, first bool) error {
	var head [12]byte
	if err := src.full(head[:]); err != nil {
		return err
	}
	if !bytes.Equal(head[:6], headerMagic) {
		if first {
			return errFormat
		}
		return errData
	}
	if crc32.ChecksumIEEE(head[6:8]) != binary.LittleEndian.Uint32(head[8:]) {
		return errData
	}
	check, err := streamFlags(head[6:8])
	if err != nil {
		return err
	}
	if newCheck(check) == nil && check != 0 && !dst.ignoreCheck {
		dst.warn(warnCheckUnsup)
	}
	var records []record
	for {
		size, err := src.ReadByte()
		if err != nil {
			return src.fault(err)
		}
		if size == 0 {
			break
		}
		r, err := decodeBlock(src, dst, int(size), check)
		if err != nil {
			return err
		}
		records = append(records, r)
	}
	indexSize, err := decodeIndex(src, records)
	if err != nil {
		return err
	}
	var foot [12]byte
	if err := src.full(foot[:]); err != nil {
		return err
	}
	if !bytes.Equal(foot[10:], footerMagic) {
		return errData
	}
	if crc32.ChecksumIEEE(foot[4:10]) != binary.LittleEndian.Uint32(foot[:4]) {
		return errData
	}
	if (uint64(binary.LittleEndian.Uint32(foot[4:8]))+1)*4 != indexSize {
		return errData
	}
	if !bytes.Equal(foot[8:10], head[6:8]) {
		return errData
	}
	return nil
}

// vli reads a variable-length integer of at most nine bytes.
func vli(r io.ByteReader) (uint64, int, error) {
	var v uint64
	for i := range 9 {
		c, err := r.ReadByte()
		if err != nil {
			return 0, i, err
		}
		v |= uint64(c&0x7f) << (7 * i)
		if c&0x80 == 0 {
			if c == 0 && i > 0 {
				return 0, i + 1, errData
			}
			return v, i + 1, nil
		}
	}
	return 0, 9, errData
}

// The IDs of the filters of liblzma.
const (
	filterDelta = 0x03
	filterLZMA2 = 0x21
)

// decodeBlock decodes one block, whose header has the size byte size, and
// returns its record.
func decodeBlock(src *source, dst *sink, size, check int) (record, error) {
	hsize := (size + 1) * 4
	head := make([]byte, hsize)
	head[0] = byte(size)
	if err := src.full(head[1:]); err != nil {
		return record{}, err
	}
	if crc32.ChecksumIEEE(head[:hsize-4]) != binary.LittleEndian.Uint32(head[hsize-4:]) {
		return record{}, errData
	}
	flags := head[1]
	if flags&0x3c != 0 {
		return record{}, errOptions
	}
	hr := bytes.NewReader(head[2 : hsize-4])
	compressed, uncompressed := int64(-1), int64(-1)
	if flags&0x40 != 0 {
		v, _, err := vli(hr)
		if err != nil || v == 0 || v > 1<<63-1 {
			return record{}, errData
		}
		compressed = int64(v)
	}
	if flags&0x80 != 0 {
		v, _, err := vli(hr)
		if err != nil || v > 1<<63-1 {
			return record{}, errData
		}
		uncompressed = int64(v)
	}
	nfilters := int(flags&3) + 1
	var dict uint32
	delta := 0
	for i := range nfilters {
		id, _, err := vli(hr)
		if err != nil {
			return record{}, errData
		}
		psize, _, err := vli(hr)
		if err != nil || psize > uint64(hr.Len()) {
			return record{}, errData
		}
		props := make([]byte, psize)
		if _, err := io.ReadFull(hr, props); err != nil {
			return record{}, errData
		}
		last := i == nfilters-1
		switch {
		case id == filterLZMA2 && last:
			if len(props) != 1 || props[0] > 40 {
				return record{}, errOptions
			}
			dict = lzma2Dict(props[0])
		case id == filterDelta && !last && delta == 0:
			if len(props) != 1 {
				return record{}, errOptions
			}
			delta = int(props[0]) + 1
		default:
			return record{}, errOptions
		}
	}
	for hr.Len() > 0 {
		if c, _ := hr.ReadByte(); c != 0 {
			return record{}, errOptions
		}
	}
	start := src.n
	h := newCheck(check)
	if dst.ignoreCheck {
		h = nil
	}
	written, err := decodeLZMA2(src, dst, h, dict, uncompressed, delta)
	if err != nil {
		return record{}, err
	}
	csize := src.n - start
	if compressed >= 0 && csize != compressed || uncompressed >= 0 && written != uncompressed {
		return record{}, errData
	}
	// Block padding, then the check.
	for pad := csize; pad%4 != 0; pad++ {
		c, err := src.ReadByte()
		if err != nil {
			return record{}, src.fault(err)
		}
		if c != 0 {
			return record{}, errData
		}
	}
	sum := make([]byte, checkSizes[check])
	if err := src.full(sum); err != nil {
		return record{}, err
	}
	if h != nil && !bytes.Equal(checkSum(h, check), sum) {
		return record{}, errData
	}
	return record{
		unpadded:     uint64(hsize) + uint64(csize) + uint64(len(sum)),
		uncompressed: uint64(written),
	}, nil
}

// lzma2Dict returns the size of the dictionary of the property byte b of
// LZMA2.
func lzma2Dict(b byte) uint32 {
	if b == 40 {
		return 0xffffffff
	}
	return (2 | uint32(b)&1) << (b/2 + 11)
}

// decodeLZMA2 decodes the LZMA2 data of a block into dst, adds it to the
// check h, and returns the number of bytes decoded. delta is the distance
// of the delta filter, or 0.
func decodeLZMA2(src *source, dst *sink, h hash.Hash, dict uint32, size int64, delta int) (int64, error) {
	if err := dst.reserve(uint64(dict) + streamMemory); err != nil {
		return 0, err
	}
	dictCap := int64(dict)
	if size >= 0 && size < dictCap {
		dictCap = size
	}
	dictCap = max(dictCap, lzma.MinDictCap)
	if dictCap > 1<<31-1 {
		return 0, errMem
	}
	r, err := lzma.Reader2Config{DictCap: int(dictCap)}.NewReader2(src)
	if err != nil {
		return 0, src.fault(err)
	}
	var hist []byte
	if delta > 0 {
		hist = make([]byte, 256)
	}
	pos := 0
	buf := make([]byte, 64<<10)
	var n int64
	for {
		k, err := r.Read(buf)
		if k > 0 {
			p := buf[:k]
			if hist != nil {
				// The delta filter of liblzma: each byte adds the
				// byte delta places before it.
				for i := range p {
					p[i] += hist[(pos+256-delta)&255]
					hist[pos&255] = p[i]
					pos++
				}
			}
			n += int64(k)
			if size >= 0 && n > size {
				return n, errData
			}
			if h != nil {
				h.Write(p)
			}
			if werr := dst.write(p); werr != nil {
				return n, werr
			}
		}
		if errors.Is(err, io.EOF) && r.EOS() {
			return n, nil
		}
		if err != nil {
			return n, src.fault(err)
		}
	}
}

// decodeIndex reads the index after its indicator, compares it with the
// records of the blocks, and returns its size with the indicator.
func decodeIndex(src *source, records []record) (uint64, error) {
	h := crc32.NewIEEE()
	h.Write([]byte{0})
	size := uint64(1)
	tr := &teeByteReader{src: src, h: h}
	count, n, err := vli(tr)
	size += uint64(n)
	if err != nil {
		return 0, src.fault(err)
	}
	if count != uint64(len(records)) {
		return 0, errData
	}
	for _, rec := range records {
		u, n1, err := vli(tr)
		if err != nil {
			return 0, src.fault(err)
		}
		c, n2, err := vli(tr)
		if err != nil {
			return 0, src.fault(err)
		}
		size += uint64(n1 + n2)
		if u != rec.unpadded || c != rec.uncompressed {
			return 0, errData
		}
	}
	for ; size%4 != 0; size++ {
		c, err := tr.ReadByte()
		if err != nil {
			return 0, src.fault(err)
		}
		if c != 0 {
			return 0, errData
		}
	}
	var sum [4]byte
	if err := src.full(sum[:]); err != nil {
		return 0, err
	}
	if h.Sum32() != binary.LittleEndian.Uint32(sum[:]) {
		return 0, errData
	}
	return size + 4, nil
}

// teeByteReader reads bytes from src and adds them to h.
type teeByteReader struct {
	src *source
	h   hash.Hash32
}

// ReadByte reads one byte.
func (t *teeByteReader) ReadByte() (byte, error) {
	c, err := t.src.ReadByte()
	if err == nil {
		t.h.Write([]byte{c})
	}
	return c, err
}

// newCheck returns the hash of the check ID check, or nil for none and for
// a check that liblzma does not know.
func newCheck(check int) hash.Hash {
	switch check {
	case 1:
		return crc32.NewIEEE()
	case 4:
		return crc64.New(crc64.MakeTable(crc64.ECMA))
	case 10:
		return sha256.New()
	}
	return nil
}

// checkSum returns the check in h as the .xz format stores it: CRC32 and
// CRC64 in little endian, SHA-256 as it is.
func checkSum(h hash.Hash, check int) []byte {
	sum := h.Sum(nil)
	if check == 1 || check == 4 {
		for i, j := 0, len(sum)-1; i < j; i, j = i+1, j-1 {
			sum[i], sum[j] = sum[j], sum[i]
		}
	}
	return sum
}
