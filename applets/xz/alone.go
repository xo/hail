package xz

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"

	"github.com/ulikunitz/xz/lzma"
)

// This file reads the .lzma format of LZMA Utils and the .lz format of
// lzip, with the results of the decoders of liblzma.

// lzipMagic starts each member of a .lz file.
var lzipMagic = []byte("LZIP")

// isXZ reports whether head starts with the magic bytes of .xz, as
// is_format_xz of xz checks.
func isXZ(head []byte) bool {
	return bytes.HasPrefix(head, headerMagic)
}

// isLzip reports whether head starts with the magic bytes of .lz.
func isLzip(head []byte) bool {
	return bytes.HasPrefix(head, lzipMagic)
}

// isLZMA reports whether head looks like the header of a .lzma file, as
// is_format_lzma of xz checks: valid properties, a size of the
// dictionary that is 2^n or 2^n + 2^(n-1), and a size that is unknown or
// at most 256 GiB.
func isLZMA(head []byte) bool {
	if len(head) < 13 {
		return false
	}
	if !lzmaProps(head[0]) {
		return false
	}
	dict := binary.LittleEndian.Uint32(head[1:5])
	if dict != 0xffffffff {
		d := dict - 1
		d |= d >> 2
		d |= d >> 3
		d |= d >> 4
		d |= d >> 8
		d |= d >> 16
		d++
		if d != dict || dict == 0 {
			return false
		}
	}
	size := binary.LittleEndian.Uint64(head[5:13])
	return size == 1<<64-1 || size <= 1<<38
}

// lzmaProps reports whether b is a valid byte of the properties lc, lp
// and pb of LZMA1 for liblzma, with lc + lp at most 4.
func lzmaProps(b byte) bool {
	if b > (4*5+4)*9+8 {
		return false
	}
	lc := b % 9
	lp := b / 9 % 5
	return lc+lp <= 4
}

// decodeLZMA decodes a .lzma file. The input must end with the stream.
func decodeLZMA(src *source, dst *sink) error {
	r, err := lzma.NewReader(src)
	if err != nil {
		var de *lzma.ErrDictSize
		if errors.As(err, &de) {
			return errMem
		}
		return src.fault(err)
	}
	if err := copyLZMA(src, dst, r); err != nil {
		return err
	}
	// xz reads one more byte to find trailing data.
	if _, err := src.ReadByte(); err == nil {
		return errData
	} else if src.err != nil {
		return &readError{src.err}
	}
	return nil
}

// copyLZMA copies the output of r to dst until its end.
func copyLZMA(src *source, dst *sink, r io.Reader) error {
	buf := make([]byte, 64<<10)
	for {
		n, err := r.Read(buf)
		if werr := dst.write(buf[:n]); werr != nil {
			return werr
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return src.fault(err)
		}
	}
}

// decodeLzip decodes the members of a .lz file. Data after the last
// member that does not start with the magic bytes is left, as liblzma
// leaves it.
func decodeLzip(src *source, dst *sink, single bool) error {
	for first := true; ; first = false {
		head, err := src.r.Peek(6)
		if !first && (err != nil || !isLzip(head)) {
			if src.err != nil {
				return &readError{src.err}
			}
			return nil
		}
		if err != nil {
			src.note(err)
			return src.fault(err)
		}
		if !isLzip(head) {
			return errFormat
		}
		if _, err := src.r.Discard(6); err != nil {
			return src.fault(err)
		}
		src.n += 6
		version := head[4]
		if version > 1 {
			return errOptions
		}
		// The size of the dictionary: 2^(b & 31), less (b >> 5)
		// sixteenths of it, from 4 KiB to 512 MiB.
		b := head[5]
		base := uint32(1) << (b & 0x1f)
		dict := base - base/16*uint32(b>>5)
		if b&0x1f < 12 || b&0x1f > 29 || dict < 1<<12 {
			return errOptions
		}
		if err := decodeMember(src, dst, dict, version); err != nil {
			return err
		}
		if single {
			return nil
		}
	}
}

// decodeMember decodes the LZMA data and the trailer of one lzip member,
// after its header.
func decodeMember(src *source, dst *sink, dict uint32, version byte) error {
	start := src.n - 6
	// lzip uses lc=3, lp=0 and pb=2, an unknown size and an end marker.
	var head [13]byte
	head[0] = (2*5+0)*9 + 3
	binary.LittleEndian.PutUint32(head[1:5], dict)
	for i := 5; i < 13; i++ {
		head[i] = 0xff
	}
	h := crc32.NewIEEE()
	out := &sink{w: io.MultiWriter(h, dst.w), warn: dst.warn}
	r, err := lzma.NewReader(&prefixed{head: head[:], src: src})
	if err != nil {
		return src.fault(err)
	}
	err = copyLZMA(src, out, r)
	dst.n += out.n
	if err != nil {
		return err
	}
	trailer := make([]byte, 20)
	if version == 0 {
		trailer = trailer[:12]
	}
	if err := src.full(trailer); err != nil {
		return err
	}
	if binary.LittleEndian.Uint32(trailer[:4]) != h.Sum32() ||
		binary.LittleEndian.Uint64(trailer[4:12]) != uint64(out.n) {
		return errData
	}
	if version == 1 && binary.LittleEndian.Uint64(trailer[12:20]) != uint64(src.n-start) {
		return errData
	}
	return nil
}

// prefixed reads the bytes of head, then the bytes of src, one byte at a
// time, so that the decoder takes no byte after its end.
type prefixed struct {
	head []byte
	src  *source
}

// Read reads one byte.
func (p *prefixed) Read(b []byte) (int, error) {
	if len(b) == 0 {
		return 0, nil
	}
	c, err := p.ReadByte()
	if err != nil {
		return 0, err
	}
	b[0] = c
	return 1, nil
}

// ReadByte reads one byte.
func (p *prefixed) ReadByte() (byte, error) {
	if len(p.head) > 0 {
		c := p.head[0]
		p.head = p.head[1:]
		return c, nil
	}
	return p.src.ReadByte()
}
