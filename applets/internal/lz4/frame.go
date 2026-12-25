// Package lz4 reads and writes the frame format and the legacy format of
// LZ4, for the applets lz4 and zstd. It follows the documents
// lz4_Frame_format.md and lz4_Block_format.md of LZ4 1.12.0.
//
// It reads one frame at a time, and starts no goroutine. The memory of a
// reader has a bound: it holds at most three blocks and 64 KiB of history,
// whatever a frame says of itself, and each size is checked before the
// allocation.
package lz4

import (
	"encoding/binary"
	"errors"
	"io"
)

// The magic numbers.
const (
	// Magic starts a frame.
	Magic = 0x184D2204
	// LegacyMagic starts a legacy frame.
	LegacyMagic = 0x184C2102
	// SkippableMagic starts a skippable frame, with any value of the four
	// low bits.
	SkippableMagic = 0x184D2A50
)

// LegacyBlockSize is the size of each block of a legacy frame.
const LegacyBlockSize = 8 << 20

// IsSkippable reports whether magic starts a skippable frame.
func IsSkippable(magic uint32) bool {
	return magic&^15 == SkippableMagic
}

// Error is a fault of a frame, with the name that the library LZ4F gives
// it.
type Error string

func (e Error) Error() string {
	return string(e)
}

// The faults of a frame.
const (
	ErrFrameType       Error = "ERROR_frameType_unknown"
	ErrVersion         Error = "ERROR_headerVersion_wrong"
	ErrReserved        Error = "ERROR_reservedFlag_set"
	ErrBlockSize       Error = "ERROR_maxBlockSize_invalid"
	ErrHeaderChecksum  Error = "ERROR_headerChecksum_invalid"
	ErrBlockChecksum   Error = "ERROR_blockChecksum_invalid"
	ErrContentChecksum Error = "ERROR_contentChecksum_invalid"
	ErrFrameSize       Error = "ERROR_frameSize_wrong"
	ErrBlock           Error = "ERROR_decompressionFailed"
)

// The faults of a legacy frame.
var (
	// ErrLegacySize is the fault of a frame that ends in the size of a
	// block.
	ErrLegacySize = errors.New("the legacy frame ends in the size of a block")
	// ErrLegacyData is the fault of a frame that ends in a block.
	ErrLegacyData = errors.New("the legacy frame ends in a block")
	// ErrLegacyBlock is the fault of a damaged block.
	ErrLegacyBlock = errors.New("the legacy frame has a damaged block")
)

// CutError says that the input ends inside a frame. It is also an
// io.ErrUnexpectedEOF.
type CutError struct {
	// Need is the number of bytes that the library of lz4 asks for next:
	// the rest of the part that is cut, and the size of the next block
	// after a header or a block.
	Need int
	// Begun is false when the frame ends after its magic number.
	Begun bool
}

func (e *CutError) Error() string {
	return "the frame is cut"
}

// Is reports whether target is io.ErrUnexpectedEOF.
func (e *CutError) Is(target error) bool {
	return target == io.ErrUnexpectedEOF
}

// WriteError is an error of a write of the output, and not a fault of the
// input.
type WriteError struct {
	Err error
}

func (e *WriteError) Error() string {
	return e.Err.Error()
}

func (e *WriteError) Unwrap() error {
	return e.Err
}

// write writes p to w, and wraps an error as a *WriteError.
func write(w io.Writer, p []byte) error {
	if _, err := w.Write(p); err != nil {
		return &WriteError{err}
	}
	return nil
}

// Header is the header of a frame.
type Header struct {
	// Linked says that a block can use the data of the blocks before it.
	Linked bool
	// BlockChecksum says that a checksum follows each block.
	BlockChecksum bool
	// ContentChecksum says that a checksum of all data ends the frame.
	ContentChecksum bool
	// BlockID gives the largest size of a block, from 4 for 64 KiB to 7
	// for 4 MiB.
	BlockID int
	// HasSize says that the header gives the size of the data, Size.
	HasSize bool
	Size    uint64
	// HasDict says that the header gives the ID of a dictionary, DictID.
	HasDict bool
	DictID  uint32
}

// BlockSize returns the largest size of a block.
func (h *Header) BlockSize() int {
	return 1 << (8 + 2*h.BlockID)
}

// BlockID returns the ID of the smallest block size that holds n bytes, or
// 7 when none does.
func BlockID(n int) int {
	id := 4
	for id < 7 && n > 1<<(8+2*id) {
		id++
	}
	return id
}

// append appends the header, after the magic number, to b.
func (h *Header) append(b []byte) []byte {
	start := len(b)
	flags := byte(1 << 6)
	for _, f := range []struct {
		set bool
		bit byte
	}{
		{!h.Linked, 1 << 5}, {h.BlockChecksum, 1 << 4}, {h.HasSize, 1 << 3}, {h.ContentChecksum, 1 << 2}, {h.HasDict, 1},
	} {
		if f.set {
			flags |= f.bit
		}
	}
	b = append(b, flags, byte(h.BlockID<<4))
	if h.HasSize {
		b = binary.LittleEndian.AppendUint64(b, h.Size)
	}
	if h.HasDict {
		b = binary.LittleEndian.AppendUint32(b, h.DictID)
	}
	return append(b, byte(checksum(b[start:])>>8))
}

// ReadHeader reads the header of a frame from r, after the magic number,
// and the number of bytes that it has. The error is an [Error], or
// io.ErrUnexpectedEOF when r ends first.
func ReadHeader(r io.Reader) (*Header, int, error) {
	var b [15]byte
	if n, err := full(r, b[:3], 4); err != nil {
		if cut, ok := err.(*CutError); ok {
			cut.Begun = n > 0
		}
		return nil, 0, err
	}
	flags := b[0]
	switch {
	case flags&2 != 0:
		return nil, 0, ErrReserved
	case flags>>6 != 1:
		return nil, 0, ErrVersion
	}
	h := &Header{
		Linked: flags&(1<<5) == 0, BlockChecksum: flags&(1<<4) != 0, HasSize: flags&(1<<3) != 0,
		ContentChecksum: flags&(1<<2) != 0, HasDict: flags&1 != 0,
	}
	n := 3
	if h.HasSize {
		n += 8
	}
	if h.HasDict {
		n += 4
	}
	if _, err := full(r, b[3:n], 4); err != nil {
		return nil, 0, err
	}
	h.BlockID = int(b[1] >> 4 & 7)
	switch {
	case b[1]&0x80 != 0:
		return nil, 0, ErrReserved
	case h.BlockID < 4:
		return nil, 0, ErrBlockSize
	case b[1]&0x0f != 0:
		return nil, 0, ErrReserved
	case byte(checksum(b[:n-1])>>8) != b[n-1]:
		return nil, 0, ErrHeaderChecksum
	}
	if h.HasSize {
		h.Size = binary.LittleEndian.Uint64(b[2:])
	}
	if h.HasDict {
		h.DictID = binary.LittleEndian.Uint32(b[n-5:])
	}
	return h, n, nil
}

// full fills p from r, and returns the number of bytes that it read. An end
// of r is always a *[CutError], and next is the number of bytes that a
// reader wants after p.
func full(r io.Reader, p []byte, next int) (int, error) {
	n, err := io.ReadFull(r, p)
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return n, &CutError{Need: len(p) - n + next, Begun: true}
	}
	return n, err
}

// storedFlag marks the size of a block that is not compressed.
const storedFlag = 1 << 31

// Decoder decodes frames. The zero value is ready to use.
type Decoder struct {
	// Dict is the dictionary, of which the last 64 KiB count.
	Dict []byte
	// SkipContent and SkipBlocks say to read the checksums of the data and
	// of the blocks, and not to check them.
	SkipContent, SkipBlocks bool

	buf, in []byte
}

// grow returns b with the length n, in a new array when b is too small.
func grow(b []byte, n int) []byte {
	if cap(b) < n {
		return make([]byte, n)
	}
	return b[:n]
}

// Frame decodes one frame from r into w, after its magic number. It returns
// the number of bytes that it wrote. The error is an [Error],
// io.ErrUnexpectedEOF when r ends inside the frame, a *[WriteError], or an
// error of r.
func (d *Decoder) Frame(w io.Writer, r io.Reader) (int64, error) {
	h, _, err := ReadHeader(r)
	if err != nil {
		return 0, err
	}
	size := h.BlockSize()
	d.buf = grow(d.buf, window+2*size)
	history := copy(d.buf, last(d.Dict))
	pos := history
	var sum digest
	sum.reset()
	var total int64
	for {
		var word [4]byte
		if _, err := full(r, word[:], 0); err != nil {
			return total, err
		}
		head := binary.LittleEndian.Uint32(word[:])
		if head == 0 {
			break
		}
		n := int(head &^ storedFlag)
		if n > size {
			return total, ErrBlockSize
		}
		if len(d.buf)-pos < size {
			// Keep the last 64 KiB as the history.
			pos = copy(d.buf, d.buf[pos-window:pos])
		}
		end := pos + n
		// The checksum of the block and the size of the next one follow.
		next := 4
		if h.BlockChecksum {
			next += 4
		}
		if head&storedFlag != 0 {
			if k, err := full(r, d.buf[pos:end], next); err != nil {
				if !errors.Is(err, io.ErrUnexpectedEOF) {
					return total, err
				}
				// LZ4F gives the start of a block that is cut and not
				// compressed.
				if werr := write(w, d.buf[pos:pos+k]); werr != nil {
					return total, werr
				}
				return total + int64(k), err
			}
			if err := d.blockChecksum(h, r, d.buf[pos:end]); err != nil {
				if errors.Is(err, io.ErrUnexpectedEOF) {
					if werr := write(w, d.buf[pos:end]); werr != nil {
						return total, werr
					}
				}
				return total, err
			}
		} else {
			d.in = grow(d.in, n)
			if _, err := full(r, d.in, next); err != nil {
				return total, err
			}
			if err := d.blockChecksum(h, r, d.in); err != nil {
				return total, err
			}
			var ok bool
			if end, ok = decodeBlock(d.buf[:pos+size], pos, d.in); !ok {
				return total, ErrBlock
			}
		}
		out := d.buf[pos:end]
		sum.write(out)
		if err := write(w, out); err != nil {
			return total, err
		}
		total += int64(len(out))
		if h.Linked {
			pos = end
		}
	}
	if h.HasSize && h.Size != 0 && h.Size != uint64(total) {
		return total, ErrFrameSize
	}
	if h.ContentChecksum {
		var word [4]byte
		if _, err := full(r, word[:], 0); err != nil {
			return total, err
		}
		if !d.SkipContent && binary.LittleEndian.Uint32(word[:]) != sum.sum() {
			return total, ErrContentChecksum
		}
	}
	return total, nil
}

// last returns the part of the dictionary b that a match can reach.
func last(b []byte) []byte {
	return b[max(len(b)-window, 0):]
}

// blockChecksum reads the checksum of the block b, if h asks for one, and
// checks it.
func (d *Decoder) blockChecksum(h *Header, r io.Reader, b []byte) error {
	if !h.BlockChecksum {
		return nil
	}
	var word [4]byte
	if _, err := full(r, word[:], 4); err != nil {
		return err
	}
	if !d.SkipBlocks && binary.LittleEndian.Uint32(word[:]) != checksum(b) {
		return ErrBlockChecksum
	}
	return nil
}

// bound returns the largest size of a compressed block of n bytes.
func bound(n int) int {
	return n + n/255 + 16
}

// Legacy decodes one legacy frame from r into w, after its magic number. A
// legacy frame has no end mark. It ends where r ends, or at a size that no
// block has, which is the magic number of the next frame. Legacy returns
// that number, or 0 at the end of r.
func (d *Decoder) Legacy(w io.Writer, r io.Reader) (total int64, next uint32, err error) {
	for {
		var word [4]byte
		switch _, err := io.ReadFull(r, word[:]); {
		case errors.Is(err, io.ErrUnexpectedEOF):
			return total, 0, ErrLegacySize
		case errors.Is(err, io.EOF):
			return total, 0, nil
		case err != nil:
			return total, 0, err
		}
		head := binary.LittleEndian.Uint32(word[:])
		if head > uint32(bound(LegacyBlockSize)) {
			return total, head, nil
		}
		d.in = grow(d.in, int(head))
		if _, err := full(r, d.in, 0); err != nil {
			if errors.Is(err, io.ErrUnexpectedEOF) {
				err = ErrLegacyData
			}
			return total, 0, err
		}
		d.buf = grow(d.buf, LegacyBlockSize)
		n, ok := decodeBlock(d.buf, 0, d.in)
		if !ok {
			return total, 0, ErrLegacyBlock
		}
		if err := write(w, d.buf[:n]); err != nil {
			return total, 0, err
		}
		total += int64(n)
	}
}
