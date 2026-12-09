//go:build !tinygo && (amd64 || arm64 || loong64 || ppc64le || s390x)

package sum

import (
	"encoding/binary"
	"hash/crc32"
	"math/bits"
)

// This file holds the CRC of cksum for Go on the processors where
// hash/crc32 computes the CRC of IEEE with an instruction of the
// processor. That CRC has the same polynomial with its bits reversed. It
// takes the bytes with their bits reversed, and gives the CRC with its
// bits reversed. The reversal costs less than the tables of crcTable.
// TinyGo and the other processors use crcTable. See crc_table.go.

// ieeeTable is the table of hash/crc32 for its CRC of IEEE.
var ieeeTable = crc32.MakeTable(crc32.IEEE)

// The size of the buffer of crcHash, and the smallest write that goes
// through it.
const (
	crcBufSize  = 32 << 10
	crcMinWrite = 64
)

// update returns the CRC crc after the bytes p.
func (h *crcHash) update(crc uint32, p []byte) uint32 {
	if len(p) < crcMinWrite {
		return h.table.update(crc, p)
	}
	if h.buf == nil {
		h.buf = make([]byte, crcBufSize)
	}
	// crc32.Update inverts the CRC before and after.
	s := bits.Reverse32(crc)
	for len(p) > 0 {
		n := min(len(p), len(h.buf))
		reverseBits(h.buf[:n], p[:n])
		s = ^crc32.Update(^s, ieeeTable, h.buf[:n])
		p = p[n:]
	}
	return bits.Reverse32(s)
}

// reverseBits sets each byte of dst to the byte of src at the same index,
// with its bits in reverse order. dst is at least as long as src.
func reverseBits(dst, src []byte) {
	const m1, m2, m4 = 0x5555555555555555, 0x3333333333333333, 0x0f0f0f0f0f0f0f0f
	i := 0
	// Four words at a time, so that the processor works on them at once.
	for ; i+32 <= len(src); i += 32 {
		s := src[i : i+32 : i+32]
		d := dst[i : i+32 : i+32]
		a := binary.LittleEndian.Uint64(s[0:])
		b := binary.LittleEndian.Uint64(s[8:])
		c := binary.LittleEndian.Uint64(s[16:])
		e := binary.LittleEndian.Uint64(s[24:])
		a = a>>4&m4 | a&m4<<4
		b = b>>4&m4 | b&m4<<4
		c = c>>4&m4 | c&m4<<4
		e = e>>4&m4 | e&m4<<4
		a = a>>2&m2 | a&m2<<2
		b = b>>2&m2 | b&m2<<2
		c = c>>2&m2 | c&m2<<2
		e = e>>2&m2 | e&m2<<2
		a = a>>1&m1 | a&m1<<1
		b = b>>1&m1 | b&m1<<1
		c = c>>1&m1 | c&m1<<1
		e = e>>1&m1 | e&m1<<1
		binary.LittleEndian.PutUint64(d[0:], a)
		binary.LittleEndian.PutUint64(d[8:], b)
		binary.LittleEndian.PutUint64(d[16:], c)
		binary.LittleEndian.PutUint64(d[24:], e)
	}
	for ; i < len(src); i++ {
		dst[i] = bits.Reverse8(src[i])
	}
}
