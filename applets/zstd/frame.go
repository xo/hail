package zstd

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"
	"math/bits"
)

// This file reads and writes the headers of the frames of Zstandard, as the
// document zstd_compression_format.md of zstd 1.6.0 describes them. The
// module github.com/klauspost/compress reads and writes the blocks.

const (
	frameMagic = 0xFD2FB528
	// skipMagic starts a skippable frame, with any value of the four low
	// bits.
	skipMagic = 0x184D2A50
	// maxHeader is the size of the longest header, and minHeader of the
	// shortest. Each counts the magic number.
	maxHeader = 18
	minHeader = 6
	// maxBlock is the size of the largest block.
	maxBlock = 128 << 10
	// maxWindowLog is the largest logarithm of a window that zstd reads.
	maxWindowLog = 30 + bits.UintSize>>6
)

// fault is a fault of a frame, with the text that zstd gives it.
type fault string

func (f fault) Error() string {
	return string(f)
}

// The faults of a frame.
const (
	errCorrupt    fault = "Data corruption detected"
	errChecksum   fault = "Restored data doesn't match checksum"
	errDictionary fault = "Dictionary mismatch"
	errParameter  fault = "Unsupported frame parameter"
	errWindow     fault = "Frame requires too much memory for decoding"
)

// errEnd is the fault of an input that ends inside a frame.
var errEnd = errors.New("premature end")

// header is the header of a frame.
type header struct {
	// window is the size of the window. It is the size of the data when
	// single is true, which says that the frame has no window of its own.
	window uint64
	single bool
	// size is the size of the data, which counts when hasSize is true.
	size    uint64
	hasSize bool
	sum     bool
	dictID  uint32
	// length is the number of bytes of the header, with the magic number.
	length int
}

// parseHeader reads the header at the start of b, which starts with the
// magic number. It returns errEnd when b ends before the header does.
func parseHeader(b []byte) (header, error) {
	if len(b) < minHeader-1 {
		return header{}, errEnd
	}
	flags := b[4]
	h := header{single: flags&0x20 != 0, sum: flags&4 != 0}
	idSize := [4]int{0, 1, 2, 4}[flags&3]
	sizeSize := [4]int{0, 2, 4, 8}[flags>>6]
	if h.single && sizeSize == 0 {
		sizeSize = 1
	}
	h.length = 5 + idSize + sizeSize
	if !h.single {
		h.length++
	}
	if len(b) < h.length {
		return header{}, errEnd
	}
	if flags&8 != 0 {
		return header{}, errParameter
	}
	b = b[5:h.length]
	if !h.single {
		log := 10 + b[0]>>3
		if log > maxWindowLog {
			return header{}, errWindow
		}
		h.window = 1<<log + 1<<log>>3*uint64(b[0]&7)
		b = b[1:]
	}
	var word [8]byte
	copy(word[:], b[:idSize])
	h.dictID = binary.LittleEndian.Uint32(word[:])
	if sizeSize > 0 {
		word = [8]byte{}
		copy(word[:], b[idSize:])
		h.size, h.hasSize = binary.LittleEndian.Uint64(word[:]), true
		if sizeSize == 2 {
			h.size += 256
		}
	}
	if h.single {
		h.window = h.size
	}
	return h, nil
}

// append adds the header to b, with the magic number.
func (h *header) append(b []byte) []byte {
	b = binary.LittleEndian.AppendUint32(b, frameMagic)
	at := len(b)
	b = append(b, 0)
	var flags byte
	if h.sum {
		flags |= 4
	}
	if h.single {
		flags |= 0x20
	} else {
		log := bits.Len64(h.window) - 1
		b = append(b, byte(log-10)<<3|byte((h.window-1<<log)>>(log-3)))
	}
	switch id := h.dictID; {
	case id == 0:
	case id < 1<<8:
		flags |= 1
		b = append(b, byte(id))
	case id < 1<<16:
		flags |= 2
		b = binary.LittleEndian.AppendUint16(b, uint16(id))
	default:
		flags |= 3
		b = binary.LittleEndian.AppendUint32(b, id)
	}
	switch n := h.size; {
	case !h.hasSize:
	case n < 256 && h.single:
		b = append(b, byte(n))
	case n >= 256 && n < 1<<16+256:
		flags |= 1 << 6
		b = binary.LittleEndian.AppendUint16(b, uint16(n-256))
	case n < 1<<32:
		flags |= 2 << 6
		b = binary.LittleEndian.AppendUint32(b, uint32(n))
	default:
		flags |= 3 << 6
		b = binary.LittleEndian.AppendUint64(b, n)
	}
	b[at] = flags
	return b
}

// frameReader gives the bytes of one frame, and then io.EOF. So the decoder
// never takes data after the frame. It gives errEnd when the input ends
// inside the frame, and keeps each error but io.EOF.
type frameReader struct {
	r *bufio.Reader
	// head holds bytes to give before those of r, and left is the number
	// of bytes to give from r.
	head []byte
	left int
	// last is true after the header of the last block, and sum is true
	// while a checksum follows that block.
	last, sum bool
	err       error
	buf       [maxHeader]byte
}

// start begins a frame with the header h, which is in r. A frame that names
// no dictionary gets the ID dictID, because the decoder finds a dictionary
// by its ID.
func (f *frameReader) start(r *bufio.Reader, h header, dictID uint32) error {
	if _, err := r.Discard(h.length); err != nil {
		return err
	}
	if h.dictID == 0 {
		h.dictID = dictID
	}
	*f = frameReader{r: r, sum: h.sum}
	f.head = h.append(f.buf[:0])
	return nil
}

func (f *frameReader) Read(p []byte) (int, error) {
	n, err := f.read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		f.err = err
	}
	return n, err
}

// read does the work of Read.
func (f *frameReader) read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	for len(f.head) == 0 && f.left == 0 {
		switch {
		case f.last && f.sum:
			f.left, f.sum = 4, false
		case f.last:
			return 0, io.EOF
		default:
			if _, err := io.ReadFull(f.r, f.buf[:3]); err != nil {
				return 0, ended(err)
			}
			f.head = f.buf[:3]
			n, last, err := blockHeader(f.head)
			if err != nil {
				return 0, err
			}
			f.left, f.last = n, last
		}
	}
	if len(f.head) > 0 {
		n := copy(p, f.head)
		f.head = f.head[n:]
		return n, nil
	}
	n, err := f.r.Read(p[:min(len(p), f.left)])
	f.left -= n
	if n > 0 {
		return n, nil
	}
	return 0, ended(err)
}

// ended returns err, or errEnd for the end of the input.
func ended(err error) error {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return errEnd
	}
	return err
}

// blockHeader reads the header b of a block. It returns the number of bytes
// of the block after its header, and whether the block is the last one.
func blockHeader(b []byte) (n int, last bool, err error) {
	v := int(b[0]) | int(b[1])<<8 | int(b[2])<<16
	n, last = v>>3, v&1 != 0
	switch v >> 1 & 3 {
	case 1:
		// One byte, which repeats.
		n = 1
	case 3:
		return 0, false, errCorrupt
	}
	return n, last, nil
}

// headerWriter replaces the header of the frame that an encoder writes. The
// first write of the encoder holds the whole header.
type headerWriter struct {
	w io.Writer
	// change changes the header before it goes to w.
	change func(h *header)
	done   bool
}

func (z *headerWriter) Write(p []byte) (int, error) {
	if z.done {
		return z.w.Write(p)
	}
	h, err := parseHeader(p)
	if err != nil {
		return 0, err
	}
	z.done = true
	n := h.length
	z.change(&h)
	if _, err := z.w.Write(h.append(make([]byte, 0, maxHeader))); err != nil {
		return 0, err
	}
	if len(p) == n {
		return n, nil
	}
	k, err := z.w.Write(p[n:])
	return n + k, err
}
