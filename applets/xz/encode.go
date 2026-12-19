package xz

import (
	"context"
	"encoding/binary"
	"errors"
	"hash"
	"hash/crc32"
	"io"

	"github.com/ulikunitz/xz/lzma"
)

// This file writes the .xz, .lzma and raw formats. The module
// github.com/ulikunitz/xz writes the LZMA and LZMA2 data, and the applet
// writes the container of .xz itself, as xz does with one thread: a block
// header without sizes, and no block for no data. The compressed bytes
// differ from those of xz, which D63 allows.

// The IDs of the checks of the .xz format.
const (
	checkNone   = 0
	checkCRC32  = 1
	checkCRC64  = 4
	checkSHA256 = 10
)

// presetDict holds the size of the dictionary of each preset, from 0 to 9,
// as lzma_lzma_preset of liblzma gives it.
var presetDict = [10]int{1 << 18, 1 << 20, 1 << 21, 1 << 22, 1 << 22, 1 << 23, 1 << 23, 1 << 24, 1 << 25, 1 << 26}

// countWriter counts the bytes written to w, and wraps an error of w as a
// *writeError.
type countWriter struct {
	w io.Writer
	n int64
}

func (c *countWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	if err != nil {
		return n, &writeError{err}
	}
	return n, nil
}

// encoding holds what the flags ask of a compressor.
type encoding struct {
	format format
	preset int
	check  int
	// blockSize is the size of the input of each block of .xz, or 0 for
	// one block.
	blockSize int64
}

// encode compresses the data of src into dst in the format of e.
func encode(ctx context.Context, src *source, dst *sink, e encoding) error {
	cw := &countWriter{w: dst.w}
	defer func() { dst.n += cw.n }()
	dict := presetDict[e.preset]
	switch e.format {
	case formatLZMA:
		w, err := lzma.WriterConfig{DictCap: dict, EOSMarker: true}.NewWriter(cw)
		if err != nil {
			return err
		}
		if err := copyInput(ctx, src, w, -1); err != nil && !errors.Is(err, errEnd) {
			return err
		}
		return w.Close()
	case formatRaw:
		w, err := lzma.Writer2Config{DictCap: dict}.NewWriter2(cw)
		if err != nil {
			return err
		}
		if err := copyInput(ctx, src, w, -1); err != nil && !errors.Is(err, errEnd) {
			return err
		}
		return w.Close()
	}
	return encodeXZ(ctx, src, cw, e, dict)
}

// errEnd is the end of the input, which copyInput gives when it copied
// nothing.
var errEnd = errors.New("end of the input")

// copyInput copies the input to w, at most limit bytes, or all of it for
// a limit below 0. It returns errEnd when the input had no more data.
func copyInput(ctx context.Context, src *source, w io.Writer, limit int64) error {
	buf := make([]byte, 64<<10)
	var n int64
	for limit < 0 || n < limit {
		if err := ctx.Err(); err != nil {
			return err
		}
		p := buf
		if limit >= 0 && int64(len(p)) > limit-n {
			p = p[:limit-n]
		}
		k, err := src.Read(p)
		if k > 0 {
			n += int64(k)
			if _, werr := w.Write(p[:k]); werr != nil {
				return werr
			}
		}
		if err != nil {
			if src.err != nil {
				return &readError{src.err}
			}
			if n == 0 {
				return errEnd
			}
			return nil
		}
	}
	return nil
}

// checkWriter adds what it writes to a check, and counts it.
type checkWriter struct {
	w io.Writer
	h hash.Hash
	n int64
}

func (c *checkWriter) Write(p []byte) (int, error) {
	if c.h != nil {
		c.h.Write(p)
	}
	c.n += int64(len(p))
	return c.w.Write(p)
}

// encodeXZ writes one stream of the .xz format to w. Each block holds at
// most e.blockSize bytes of the input, or all of it.
func encodeXZ(ctx context.Context, src *source, w *countWriter, e encoding, dict int) error {
	flags := []byte{0, byte(e.check)}
	head := append(append([]byte{}, headerMagic...), flags...)
	head = binary.LittleEndian.AppendUint32(head, crc32.ChecksumIEEE(flags))
	if _, err := w.Write(head); err != nil {
		return err
	}
	// The block header: its size, no flags, one filter of LZMA2 with
	// the size of the dictionary, padding, and its CRC32.
	block := []byte{0x02, 0x00, 0x21, 0x01, lzma2DictByte(dict), 0, 0, 0}
	block = binary.LittleEndian.AppendUint32(block, crc32.ChecksumIEEE(block))
	limit := e.blockSize
	if limit <= 0 {
		limit = -1
	}
	var records []record
	for {
		// Read before the block starts, so that no data gives no block.
		if _, err := src.r.Peek(1); err != nil {
			src.note(err)
			if src.err != nil {
				return &readError{src.err}
			}
			break
		}
		start := w.n
		if _, err := w.Write(block); err != nil {
			return err
		}
		lw, err := lzma.Writer2Config{DictCap: dict}.NewWriter2(w)
		if err != nil {
			return err
		}
		cw := &checkWriter{w: lw, h: newCheck(e.check)}
		if err := copyInput(ctx, src, cw, limit); err != nil && !errors.Is(err, errEnd) {
			return err
		}
		if err := lw.Close(); err != nil {
			return err
		}
		size := w.n - start
		if pad := (4 - size%4) % 4; pad > 0 {
			if _, err := w.Write(make([]byte, pad)); err != nil {
				return err
			}
		}
		var sum []byte
		if cw.h != nil {
			sum = checkSum(cw.h, e.check)
			if _, err := w.Write(sum); err != nil {
				return err
			}
		}
		records = append(records, record{unpadded: uint64(size) + uint64(len(sum)), uncompressed: uint64(cw.n)})
	}
	index := []byte{0}
	index = binary.AppendUvarint(index, uint64(len(records)))
	for _, r := range records {
		index = binary.AppendUvarint(index, r.unpadded)
		index = binary.AppendUvarint(index, r.uncompressed)
	}
	for len(index)%4 != 0 {
		index = append(index, 0)
	}
	index = binary.LittleEndian.AppendUint32(index, crc32.ChecksumIEEE(index))
	foot := binary.LittleEndian.AppendUint32(nil, uint32(len(index)/4-1))
	foot = append(foot, flags...)
	foot = append(binary.LittleEndian.AppendUint32(nil, crc32.ChecksumIEEE(foot)), foot...)
	foot = append(foot, footerMagic...)
	if _, err := w.Write(append(index, foot...)); err != nil {
		return err
	}
	return nil
}

// lzma2DictByte returns the property byte of LZMA2 for the smallest
// dictionary that holds dict bytes.
func lzma2DictByte(dict int) byte {
	for b := byte(0); b < 40; b++ {
		if int64(lzma2Dict(b)) >= int64(dict) {
			return b
		}
	}
	return 40
}

// decodeRaw decodes the raw LZMA2 data of src into dst, with the
// dictionary of the preset. Data after the end of the LZMA2 data is
// corrupt, as liblzma finds it.
func decodeRaw(src *source, dst *sink, preset int) error {
	if _, err := decodeLZMA2(src, dst, nil, uint32(presetDict[preset]), -1, 0); err != nil {
		return err
	}
	if _, err := src.r.Peek(1); err == nil {
		return errData
	}
	if src.err != nil {
		return &readError{src.err}
	}
	return nil
}
