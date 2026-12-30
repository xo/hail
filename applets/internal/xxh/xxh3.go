package xxh

import (
	"encoding/binary"
	"math/bits"
)

// secretSize is the size of the secret.
const secretSize = 192

// defaultSecret is the secret of a hash with the seed 0, and the base of the
// others.
var defaultSecret = [secretSize]byte{
	0xb8, 0xfe, 0x6c, 0x39, 0x23, 0xa4, 0x4b, 0xbe, 0x7c, 0x01, 0x81, 0x2c, 0xf7, 0x21, 0xad, 0x1c,
	0xde, 0xd4, 0x6d, 0xe9, 0x83, 0x90, 0x97, 0xdb, 0x72, 0x40, 0xa4, 0xa4, 0xb7, 0xb3, 0x67, 0x1f,
	0xcb, 0x79, 0xe6, 0x4e, 0xcc, 0xc0, 0xe5, 0x78, 0x82, 0x5a, 0xd0, 0x7d, 0xcc, 0xff, 0x72, 0x21,
	0xb8, 0x08, 0x46, 0x74, 0xf7, 0x43, 0x24, 0x8e, 0xe0, 0x35, 0x90, 0xe6, 0x81, 0x3a, 0x26, 0x4c,
	0x3c, 0x28, 0x52, 0xbb, 0x91, 0xc3, 0x00, 0xcb, 0x88, 0xd0, 0x65, 0x8b, 0x1b, 0x53, 0x2e, 0xa3,
	0x71, 0x64, 0x48, 0x97, 0xa2, 0x0d, 0xf9, 0x4e, 0x38, 0x19, 0xef, 0x46, 0xa9, 0xde, 0xac, 0xd8,
	0xa8, 0xfa, 0x76, 0x3f, 0xe3, 0x9c, 0x34, 0x3f, 0xf9, 0xdc, 0xbb, 0xc7, 0xc7, 0x0b, 0x4f, 0x1d,
	0x8a, 0x51, 0xe0, 0x4b, 0xcd, 0xb4, 0x59, 0x31, 0xc8, 0x9f, 0x7e, 0xc9, 0xd9, 0x78, 0x73, 0x64,
	0xea, 0xc5, 0xac, 0x83, 0x34, 0xd3, 0xeb, 0xc3, 0xc5, 0x81, 0xa0, 0xff, 0xfa, 0x13, 0x63, 0xeb,
	0x17, 0x0d, 0xdd, 0x51, 0xb7, 0xf0, 0xda, 0x49, 0xd3, 0x16, 0x55, 0x26, 0x29, 0xd4, 0x68, 0x9e,
	0x2b, 0x16, 0xbe, 0x58, 0x7d, 0x47, 0xa1, 0xfc, 0x8f, 0xf8, 0xb8, 0xd1, 0x7a, 0xd0, 0x31, 0xce,
	0x45, 0xcb, 0x3a, 0x8f, 0x95, 0x16, 0x04, 0x28, 0xaf, 0xd7, 0xfb, 0xca, 0xbb, 0x4b, 0x40, 0x7e,
}

const (
	stripeSize = 64
	// blockSize is the size of the data between two scrambles.
	blockSize = stripeSize * (secretSize - stripeSize) / 8
	// midSize is the longest data that has a short way.
	midSize = 240
)

// lanes are the accumulators of the long way.
type lanes [8]uint64

// startLanes are the first values of the accumulators.
var startLanes = lanes{
	prime32x3, prime64x1, prime64x2, prime64x3,
	prime64x4, prime32x2, prime64x5, prime32x1,
}

// Hash3 is an XXH3 that takes its data in parts. It gives the hash of 64 bits
// and that of 128 bits.
type Hash3 struct {
	seed   uint64
	secret [secretSize]byte
	acc    lanes
	total  uint64
	// buf holds the last stripe of the block before, and then up to one
	// block that is not mixed yet.
	buf [stripeSize + blockSize]byte
	n   int
}

// New3 returns an XXH3 with the seed seed.
func New3(seed uint64) *Hash3 {
	h := &Hash3{seed: seed, secret: defaultSecret}
	if seed != 0 {
		for i := 0; i < secretSize; i += 16 {
			binary.LittleEndian.PutUint64(h.secret[i:], u64(defaultSecret[i:])+seed)
			binary.LittleEndian.PutUint64(h.secret[i+8:], u64(defaultSecret[i+8:])-seed)
		}
	}
	h.Reset()
	return h
}

// Reset starts the hash again with the same seed.
func (h *Hash3) Reset() {
	h.acc = startLanes
	h.total, h.n = 0, 0
}

// Write adds p to the data. It never fails.
func (h *Hash3) Write(p []byte) (int, error) {
	size := len(p)
	h.total += uint64(size)
	block := h.buf[stripeSize:]
	for {
		// The last block stays in buf, even when it is full, because the
		// end of the data mixes it in another way.
		if h.n == blockSize && len(p) > 0 {
			h.acc.block(block, &h.secret)
			copy(h.buf[:stripeSize], block[blockSize-stripeSize:])
			h.n = 0
		}
		if h.n == 0 && len(p) > blockSize {
			for len(p) > blockSize {
				h.acc.block(p[:blockSize], &h.secret)
				copy(h.buf[:stripeSize], p[blockSize-stripeSize:blockSize])
				p = p[blockSize:]
			}
		}
		if len(p) == 0 {
			return size, nil
		}
		c := copy(block[h.n:], p)
		h.n += c
		p = p[c:]
	}
}

// Sum64 returns the hash of 64 bits of the data so far.
func (h *Hash3) Sum64() uint64 {
	if h.total <= midSize {
		return Sum3(h.buf[stripeSize:stripeSize+h.n], h.seed)
	}
	acc := h.last()
	return acc.merge(h.total*prime64x1, h.secret[11:])
}

// Sum128 returns the hash of 128 bits of the data so far.
func (h *Hash3) Sum128() Sum128 {
	if h.total <= midSize {
		return Sum3x128(h.buf[stripeSize:stripeSize+h.n], h.seed)
	}
	acc := h.last()
	return acc.long128(h.total, &h.secret)
}

// last mixes the last block and the last stripe into a copy of the
// accumulators.
func (h *Hash3) last() lanes {
	acc := h.acc
	acc.end(h.buf[stripeSize:stripeSize+h.n], h.buf[h.n:h.n+stripeSize], &h.secret)
	return acc
}

// Long returns the hash of 128 bits of p, with the seed of h, and does not
// change h. It is faster than Reset and Write for a block that is whole. The
// lower half is the hash of 64 bits for data above 240 bytes only.
func (h *Hash3) Long(p []byte) Sum128 {
	if len(p) <= midSize {
		return Sum3x128(p, h.seed)
	}
	total, tail := uint64(len(p)), p[len(p)-stripeSize:]
	acc := startLanes
	for ; len(p) > blockSize; p = p[blockSize:] {
		acc.block(p[:blockSize], &h.secret)
	}
	acc.end(p, tail, &h.secret)
	return acc.long128(total, &h.secret)
}

// long128 returns the hash of 128 bits of the accumulators for total bytes.
func (a *lanes) long128(total uint64, secret *[secretSize]byte) Sum128 {
	return Sum128{
		Lo: a.merge(total*prime64x1, secret[11:]),
		Hi: a.merge(^(total * prime64x2), secret[secretSize-75:]),
	}
}

// end mixes the stripes of the last block p but the last one, and then the
// last stripe of the data.
func (a *lanes) end(p, tail []byte, secret *[secretSize]byte) {
	n := (len(p) - 1) / stripeSize
	for i := range n {
		a.stripe(p[i*stripeSize:], secret[i*8:])
	}
	a.stripe(tail, secret[secretSize-71:])
}

// block mixes a whole block and scrambles the accumulators.
func (a *lanes) block(p []byte, secret *[secretSize]byte) {
	for i := range blockSize / stripeSize {
		a.stripe(p[i*stripeSize:], secret[i*8:])
	}
	s := secret[secretSize-stripeSize:]
	for i := range a {
		a[i] = (a[i] ^ a[i]>>47 ^ u64(s[i*8:])) * prime32x1
	}
}

// stripe mixes one stripe.
func (a *lanes) stripe(p, secret []byte) {
	p, secret = p[:stripeSize:stripeSize], secret[:stripeSize:stripeSize]
	d0, d1 := u64(p[0:8]), u64(p[8:16])
	v0, v1 := d0^u64(secret[0:8]), d1^u64(secret[8:16])
	a[0] += d1 + v0&0xffffffff*(v0>>32)
	a[1] += d0 + v1&0xffffffff*(v1>>32)
	d0, d1 = u64(p[16:24]), u64(p[24:32])
	v0, v1 = d0^u64(secret[16:24]), d1^u64(secret[24:32])
	a[2] += d1 + v0&0xffffffff*(v0>>32)
	a[3] += d0 + v1&0xffffffff*(v1>>32)
	d0, d1 = u64(p[32:40]), u64(p[40:48])
	v0, v1 = d0^u64(secret[32:40]), d1^u64(secret[40:48])
	a[4] += d1 + v0&0xffffffff*(v0>>32)
	a[5] += d0 + v1&0xffffffff*(v1>>32)
	d0, d1 = u64(p[48:56]), u64(p[56:64])
	v0, v1 = d0^u64(secret[48:56]), d1^u64(secret[56:64])
	a[6] += d1 + v0&0xffffffff*(v0>>32)
	a[7] += d0 + v1&0xffffffff*(v1>>32)
}

// merge makes a hash of 64 bits from the accumulators.
func (a *lanes) merge(start uint64, secret []byte) uint64 {
	for i := 0; i < len(a); i += 2 {
		start += fold(a[i]^u64(secret[i*8:]), a[i+1]^u64(secret[i*8+8:]))
	}
	return avalanche3(start)
}

// fold multiplies a and b, and combines the halves of the product.
func fold(a, b uint64) uint64 {
	hi, lo := bits.Mul64(a, b)
	return hi ^ lo
}

// avalanche3 is the last step of most ways of XXH3.
func avalanche3(x uint64) uint64 {
	x ^= x >> 37
	x *= primeMX1
	return x ^ x>>32
}

// mix mixes 16 bytes of data.
func mix(p, secret []byte, seed uint64) uint64 {
	return fold(u64(p)^(u64(secret)+seed), u64(p[8:])^(u64(secret[8:])-seed))
}

// Sum3 returns the XXH3 of 64 bits of p with the seed seed.
func Sum3(p []byte, seed uint64) uint64 {
	n := len(p)
	s := defaultSecret[:]
	switch {
	case n > midSize:
		return New3(seed).Long(p).Lo
	case n > 128:
		acc := uint64(n) * prime64x1
		for i := range 8 {
			acc += mix(p[i*16:], s[i*16:], seed)
		}
		acc = avalanche3(acc)
		for i := 8; i < n/16; i++ {
			acc += mix(p[i*16:], s[(i-8)*16+3:], seed)
		}
		return avalanche3(acc + mix(p[n-16:], s[119:], seed))
	case n > 16:
		acc := uint64(n) * prime64x1
		for i := (n - 1) / 32; i >= 0; i-- {
			acc += mix(p[i*16:], s[i*32:], seed)
			acc += mix(p[n-i*16-16:], s[i*32+16:], seed)
		}
		return avalanche3(acc)
	case n > 8:
		lo := (u64(s[24:]) ^ u64(s[32:]) + seed) ^ u64(p)
		hi := (u64(s[40:]) ^ u64(s[48:]) - seed) ^ u64(p[n-8:])
		return avalanche3(uint64(n) + bits.ReverseBytes64(lo) + hi + fold(lo, hi))
	case n >= 4:
		m := seed ^ uint64(bits.ReverseBytes32(uint32(seed)))<<32
		v := (u64(s[8:]) ^ u64(s[16:]) - m) ^ (uint64(u32(p[n-4:])) | uint64(u32(p))<<32)
		v ^= bits.RotateLeft64(v, 49) ^ bits.RotateLeft64(v, 24)
		v *= primeMX2
		v ^= v>>35 + uint64(n)
		v *= primeMX2
		return v ^ v>>28
	case n > 0:
		return avalanche64((uint64(u32(s)^u32(s[4:])) + seed) ^ uint64(short(p)))
	}
	return avalanche64(seed ^ u64(s[56:]) ^ u64(s[64:]))
}

// short combines up to three bytes and their number.
func short(p []byte) uint32 {
	n := len(p)
	return uint32(p[n-1]) | uint32(n)<<8 | uint32(p[0])<<16 | uint32(p[n>>1])<<24
}

// Sum3x128 returns the XXH3 of 128 bits of p with the seed seed.
func Sum3x128(p []byte, seed uint64) Sum128 {
	n := len(p)
	s := defaultSecret[:]
	switch {
	case n > midSize:
		return New3(seed).Long(p)
	case n > 16:
		acc := [2]uint64{uint64(n) * prime64x1, 0}
		two := func(a, b, secret []byte, seed uint64) {
			acc[0] = (acc[0] + mix(a, secret, seed)) ^ (u64(b) + u64(b[8:]))
			acc[1] = (acc[1] + mix(b, secret[16:], seed)) ^ (u64(a) + u64(a[8:]))
		}
		if n <= 128 {
			for i := (n - 1) / 32; i >= 0; i-- {
				two(p[i*16:], p[n-i*16-16:], s[i*32:], seed)
			}
		} else {
			for i := range 4 {
				two(p[i*32:], p[i*32+16:], s[i*32:], seed)
			}
			acc[0], acc[1] = avalanche3(acc[0]), avalanche3(acc[1])
			for i := 4; i < n/32; i++ {
				two(p[i*32:], p[i*32+16:], s[(i-4)*32+3:], seed)
			}
			two(p[n-16:], p[n-32:], s[103:], -seed)
		}
		return Sum128{
			Lo: avalanche3(acc[0] + acc[1]),
			Hi: -avalanche3(acc[0]*prime64x1 + acc[1]*prime64x4 + (uint64(n)-seed)*prime64x2),
		}
	case n > 8:
		first, last := u64(p), u64(p[n-8:])
		v1 := (u64(s[32:]) ^ u64(s[40:]) - seed) ^ first ^ last
		v2 := (u64(s[48:]) ^ u64(s[56:]) + seed) ^ last
		hi, lo := bits.Mul64(v1, prime64x1)
		lo += uint64(n-1) << 54
		hi += v2 + (v2&0xffffffff)*(prime32x2-1)
		lo ^= bits.ReverseBytes64(hi)
		h, l := bits.Mul64(lo, prime64x2)
		return Sum128{Lo: avalanche3(l), Hi: avalanche3(h + hi*prime64x2)}
	case n >= 4:
		m := seed ^ uint64(bits.ReverseBytes32(uint32(seed)))<<32
		v := (u64(s[16:]) ^ u64(s[24:]) + m) ^ (uint64(u32(p)) | uint64(u32(p[n-4:]))<<32)
		hi, lo := bits.Mul64(v, prime64x1+uint64(n)<<2)
		hi += lo << 1
		lo ^= hi >> 3
		lo ^= lo >> 35
		lo *= primeMX2
		lo ^= lo >> 28
		return Sum128{Lo: lo, Hi: avalanche3(hi)}
	case n > 0:
		c := short(p)
		return Sum128{
			Lo: avalanche64((uint64(u32(s)^u32(s[4:])) + seed) ^ uint64(c)),
			Hi: avalanche64((uint64(u32(s[8:])^u32(s[12:])) - seed) ^ uint64(bits.RotateLeft32(bits.ReverseBytes32(c), 13))),
		}
	}
	return Sum128{
		Lo: avalanche64(seed ^ u64(s[64:]) ^ u64(s[72:])),
		Hi: avalanche64(seed ^ u64(s[80:]) ^ u64(s[88:])),
	}
}

// Long64 returns the hash of 64 bits of p, with the seed of h, and does not
// change h.
func (h *Hash3) Long64(p []byte) uint64 {
	if len(p) <= midSize {
		return Sum3(p, h.seed)
	}
	return h.Long(p).Lo
}
