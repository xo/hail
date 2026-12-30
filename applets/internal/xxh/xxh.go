// Package xxh holds the hashes XXH64, XXH3 of 64 bits and XXH3 of 128 bits of
// xxHash, with a seed. rsync names its files and its blocks with them. The
// package follows the document xxhash_spec.md of xxHash 0.8.3, and holds no
// code of its library.
package xxh

import (
	"encoding/binary"
	"math/bits"
)

// The primes of the document. Some of them have a use on 32 bits too.
const (
	prime32x1 = 0x9E3779B1
	prime32x2 = 0x85EBCA77
	prime32x3 = 0xC2B2AE3D
	prime64x1 = 0x9E3779B185EBCA87
	prime64x2 = 0xC2B2AE3D27D4EB4F
	prime64x3 = 0x165667B19E3779F9
	prime64x4 = 0x85EBCA77C2B2AE63
	prime64x5 = 0x27D4EB2F165667C5
	primeMX1  = 0x165667919E3779F9
	primeMX2  = 0x9FB21C651E98DF25
)

// Sum128 is a hash of 128 bits.
type Sum128 struct {
	Lo, Hi uint64
}

func u32(b []byte) uint32 { return binary.LittleEndian.Uint32(b) }
func u64(b []byte) uint64 { return binary.LittleEndian.Uint64(b) }

// Hash64 is an XXH64 that takes its data in parts.
type Hash64 struct {
	seed  uint64
	acc   [4]uint64
	total uint64
	buf   [32]byte
	n     int
}

// New64 returns an XXH64 with the seed seed.
func New64(seed uint64) *Hash64 {
	h := &Hash64{seed: seed}
	h.Reset()
	return h
}

// Reset starts the hash again with the same seed.
func (h *Hash64) Reset() {
	s := h.seed
	p1, p2 := uint64(prime64x1), uint64(prime64x2)
	h.acc = [4]uint64{s + p1 + p2, s + p2, s, s - p1}
	h.total, h.n = 0, 0
}

// round64 mixes the lane v into the accumulator acc.
func round64(acc, v uint64) uint64 {
	return bits.RotateLeft64(acc+v*prime64x2, 31) * prime64x1
}

// Write adds p to the data. It never fails.
func (h *Hash64) Write(p []byte) (int, error) {
	size := len(p)
	h.total += uint64(size)
	if h.n > 0 {
		c := copy(h.buf[h.n:], p)
		h.n += c
		p = p[c:]
		if h.n < len(h.buf) {
			return size, nil
		}
		h.stripes(h.buf[:])
		h.n = 0
	}
	if full := len(p) &^ 31; full > 0 {
		h.stripes(p[:full])
		p = p[full:]
	}
	h.n = copy(h.buf[:], p)
	return size, nil
}

// stripes takes the whole stripes of p.
func (h *Hash64) stripes(p []byte) {
	a, b, c, d := h.acc[0], h.acc[1], h.acc[2], h.acc[3]
	for ; len(p) >= 32; p = p[32:] {
		a = round64(a, u64(p[0:8]))
		b = round64(b, u64(p[8:16]))
		c = round64(c, u64(p[16:24]))
		d = round64(d, u64(p[24:32]))
	}
	h.acc = [4]uint64{a, b, c, d}
}

// Sum64 returns the hash of the data so far.
func (h *Hash64) Sum64() uint64 {
	var x uint64
	if h.total >= 32 {
		a := h.acc
		x = bits.RotateLeft64(a[0], 1) + bits.RotateLeft64(a[1], 7) + bits.RotateLeft64(a[2], 12) + bits.RotateLeft64(a[3], 18)
		for _, v := range a {
			x = (x^round64(0, v))*prime64x1 + prime64x4
		}
	} else {
		x = h.seed + prime64x5
	}
	x += h.total
	p := h.buf[:h.n]
	for ; len(p) >= 8; p = p[8:] {
		x = bits.RotateLeft64(x^round64(0, u64(p)), 27)*prime64x1 + prime64x4
	}
	if len(p) >= 4 {
		x = bits.RotateLeft64(x^uint64(u32(p))*prime64x1, 23)*prime64x2 + prime64x3
		p = p[4:]
	}
	for _, b := range p {
		x = bits.RotateLeft64(x^uint64(b)*prime64x5, 11) * prime64x1
	}
	return avalanche64(x)
}

// Sum64 returns the XXH64 of p with the seed seed.
func Sum64(p []byte, seed uint64) uint64 {
	h := Hash64{seed: seed}
	h.Reset()
	_, _ = h.Write(p)
	return h.Sum64()
}

// avalanche64 is the last step of XXH64.
func avalanche64(x uint64) uint64 {
	x ^= x >> 33
	x *= prime64x2
	x ^= x >> 29
	x *= prime64x3
	return x ^ x>>32
}
