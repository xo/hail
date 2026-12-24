package lz4

import (
	"encoding/binary"
	"io"
)

// Options holds how a [Writer] compresses.
type Options struct {
	Header
	// Level is the level of compression, from 1 to 12. A level below 0
	// gives more speed.
	Level int
	// BlockBytes is the number of bytes in each block, at most
	// Header.BlockSize, or 0 for that size.
	BlockBytes int
	// Fit gives data that fits in one block the smallest block size that
	// holds it, and no link, as the program lz4 does.
	Fit bool
	// Dict is the dictionary, of which the last 64 KiB count.
	Dict []byte
	// Legacy writes a legacy frame, without a header and checksums.
	Legacy bool
}

// Writer writes one frame.
type Writer struct {
	w io.Writer
	o Options
	// m finds the matches, and dict is its state after the dictionary, for
	// blocks that are not linked.
	m, dict *matcher
	// buf holds the history, up to start, and the data of the next block.
	buf   []byte
	start int
	// base is the position of buf[0] in the stream.
	base uint32
	// block is the size of a block.
	block int
	out   []byte
	begun bool
	sum   digest
	// n counts the bytes written to w.
	n int64
}

// NewWriter returns a Writer of a frame to w. It writes nothing before the
// first block is full, or before Close.
func NewWriter(w io.Writer, o Options) *Writer {
	z := &Writer{w: w, o: o, m: newMatcher(o.Level)}
	z.sum.reset()
	switch {
	case o.Legacy:
		z.block = LegacyBlockSize
		z.o.Dict = nil
		z.o.Linked = false
	case o.BlockBytes > 0 && o.BlockBytes < o.BlockSize():
		z.block = o.BlockBytes
	default:
		z.block = o.BlockSize()
	}
	if d := last(z.o.Dict); len(d) > 0 {
		z.buf = append(z.buf, d...)
		z.start = len(d)
		z.m.load(z.buf, 0)
		if !o.Linked {
			z.dict = z.m.clone()
		}
	}
	return z
}

// Written returns the number of bytes that went to the output.
func (z *Writer) Written() int64 {
	return z.n
}

// Write adds p to the frame.
func (z *Writer) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		have := len(z.buf) - z.start
		if have == z.block {
			// More data follows, so this is not the last block.
			if err := z.flush(false); err != nil {
				return n - len(p), err
			}
			have = 0
		}
		k := min(z.block-have, len(p))
		z.buf = append(z.buf, p[:k]...)
		p = p[k:]
	}
	return n, nil
}

// Close writes the last block and the end of the frame. It does not close
// the output.
func (z *Writer) Close() error {
	if err := z.flush(true); err != nil {
		return err
	}
	if z.o.Legacy {
		return nil
	}
	b := []byte{0, 0, 0, 0}
	if z.o.ContentChecksum {
		b = binary.LittleEndian.AppendUint32(b, z.sum.sum())
	}
	return z.put(b)
}

// put writes b to the output.
func (z *Writer) put(b []byte) error {
	n, err := z.w.Write(b)
	z.n += int64(n)
	if err != nil {
		return &WriteError{err}
	}
	return nil
}

// flush writes the block that the buffer holds, after the header of the
// frame when it is the first. last says that the frame ends after it.
func (z *Writer) flush(last bool) error {
	src := z.buf[z.start:]
	z.out = z.out[:0]
	if !z.begun {
		z.begun = true
		if last && z.o.Fit {
			z.o.BlockID = BlockID(len(src))
			z.o.Linked = false
		}
		if z.o.Legacy {
			z.out = binary.LittleEndian.AppendUint32(z.out, LegacyMagic)
		} else {
			z.out = binary.LittleEndian.AppendUint32(z.out, Magic)
			z.out = z.o.append(z.out)
		}
	}
	if len(src) > 0 {
		z.sum.write(src)
		at := len(z.out)
		z.out = append(z.out, 0, 0, 0, 0)
		z.out = z.m.encodeBlock(z.out, z.buf, z.start, z.base)
		size := uint32(len(z.out) - at - 4)
		if !z.o.Legacy && int(size) >= len(src) {
			z.out = append(z.out[:at+4], src...)
			size = uint32(len(src)) | storedFlag
		}
		binary.LittleEndian.PutUint32(z.out[at:], size)
		if z.o.BlockChecksum && !z.o.Legacy {
			z.out = binary.LittleEndian.AppendUint32(z.out, checksum(z.out[at+4:]))
		}
		z.advance()
	}
	return z.put(z.out)
}

// advance makes the buffer ready for the next block.
func (z *Writer) advance() {
	switch {
	case z.o.Linked:
		z.start = len(z.buf)
		// Move the history only now and then, for the sake of small blocks.
		if z.start >= window+max(z.block, window) {
			drop := z.start - window
			copy(z.buf, z.buf[drop:])
			z.buf = z.buf[:window]
			z.base += uint32(drop)
			z.start = window
		}
	case z.dict != nil:
		z.buf = z.buf[:z.start]
		z.m.copyFrom(z.dict)
	default:
		z.base += uint32(len(z.buf))
		z.buf = z.buf[:0]
	}
}
