package lz4

import (
	"encoding/binary"
	"math/bits"
)

// The primes of xxHash32.
const (
	prime1 uint32 = 2654435761
	prime2 uint32 = 2246822519
	prime3 uint32 = 3266489917
	prime4 uint32 = 668265263
	prime5 uint32 = 374761393
)

// digest computes xxHash32 with the seed 0, which the frame format uses for
// each of its checksums.
type digest struct {
	v     [4]uint32
	tail  [16]byte
	ntail int
	total uint64
}

// reset starts a new checksum.
func (d *digest) reset() {
	p1, p2 := prime1, prime2
	*d = digest{v: [4]uint32{p1 + p2, p2, 0, -p1}}
}

// write adds b to the checksum.
func (d *digest) write(b []byte) {
	d.total += uint64(len(b))
	if d.ntail > 0 {
		n := copy(d.tail[d.ntail:], b)
		d.ntail += n
		b = b[n:]
		if d.ntail < len(d.tail) {
			return
		}
		d.stripes(d.tail[:])
		d.ntail = 0
	}
	n := len(b) &^ 15
	d.stripes(b[:n])
	d.ntail = copy(d.tail[:], b[n:])
}

// stripes adds the whole stripes of 16 bytes in b.
func (d *digest) stripes(b []byte) {
	v0, v1, v2, v3 := d.v[0], d.v[1], d.v[2], d.v[3]
	for ; len(b) >= 16; b = b[16:] {
		v0 = round(v0, binary.LittleEndian.Uint32(b[0:4]))
		v1 = round(v1, binary.LittleEndian.Uint32(b[4:8]))
		v2 = round(v2, binary.LittleEndian.Uint32(b[8:12]))
		v3 = round(v3, binary.LittleEndian.Uint32(b[12:16]))
	}
	d.v = [4]uint32{v0, v1, v2, v3}
}

// round mixes the word w into the accumulator v.
func round(v, w uint32) uint32 {
	return bits.RotateLeft32(v+w*prime2, 13) * prime1
}

// sum returns the checksum of what was written.
func (d *digest) sum() uint32 {
	h := prime5
	if d.total >= 16 {
		h = bits.RotateLeft32(d.v[0], 1) + bits.RotateLeft32(d.v[1], 7) +
			bits.RotateLeft32(d.v[2], 12) + bits.RotateLeft32(d.v[3], 18)
	}
	h += uint32(d.total)
	b := d.tail[:d.ntail]
	for ; len(b) >= 4; b = b[4:] {
		h = bits.RotateLeft32(h+binary.LittleEndian.Uint32(b)*prime3, 17) * prime4
	}
	for _, c := range b {
		h = bits.RotateLeft32(h+uint32(c)*prime5, 11) * prime1
	}
	h = (h ^ h>>15) * prime2
	h = (h ^ h>>13) * prime3
	return h ^ h>>16
}

// checksum returns the xxHash32 of b.
func checksum(b []byte) uint32 {
	var d digest
	d.reset()
	d.write(b)
	return d.sum()
}
