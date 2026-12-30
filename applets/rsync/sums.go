package rsync

import (
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha3"
	"encoding/binary"
	"encoding/hex"
	"hash"
	"slices"
	"strings"

	"golang.org/x/crypto/md4"

	"github.com/xo/hail/applets/internal/xxh"
)

// This file holds the checksums: the strong ones, which the two sides agree
// on by name, and the rolling one.

// sumAlgo is a strong checksum.
type sumAlgo struct {
	name string
	size int
	// make returns a hash of whole files, which has no seed.
	make func() hash.Hash
	// block returns a function that hashes a block with the seed seed, and
	// adds the result to dst.
	block func(seed int32) func(dst, p []byte) []byte
	// listed is true when the algorithm takes part in the negotiation
	// without a wish of the user.
	listed bool
}

// xxhash gives the hashes of package xxh the form of hash.Hash. The bytes of
// the numbers go out from the lowest on.
type xxhash struct {
	hash.Hash
	h64   *xxh.Hash64
	h3    *xxh.Hash3
	width int
}

func (x *xxhash) Write(p []byte) (int, error) {
	if x.h64 != nil {
		return x.h64.Write(p)
	}
	return x.h3.Write(p)
}

func (x *xxhash) Reset() {
	if x.h64 != nil {
		x.h64.Reset()
		return
	}
	x.h3.Reset()
}

func (x *xxhash) Size() int      { return x.width }
func (x *xxhash) BlockSize() int { return 64 }

func (x *xxhash) Sum(b []byte) []byte {
	switch {
	case x.h64 != nil:
		return binary.LittleEndian.AppendUint64(b, x.h64.Sum64())
	case x.width == 8:
		return binary.LittleEndian.AppendUint64(b, x.h3.Sum64())
	}
	return append128(b, x.h3.Sum128())
}

func append128(b []byte, s xxh.Sum128) []byte {
	return binary.LittleEndian.AppendUint64(binary.LittleEndian.AppendUint64(b, s.Lo), s.Hi)
}

// noHash is the checksum none, which has one byte.
type noHash struct{}

func (noHash) Write(p []byte) (int, error) { return len(p), nil }
func (noHash) Reset()                      {}
func (noHash) Size() int                   { return 1 }
func (noHash) BlockSize() int              { return 64 }
func (noHash) Sum(b []byte) []byte         { return append(b, 0) }

// seeded returns the block function of a hash of a library. first is true
// when the seed comes before the data. A seed of 0 adds nothing.
func seeded(mk func() hash.Hash, first bool) func(int32) func(dst, p []byte) []byte {
	return func(seed int32) func(dst, p []byte) []byte {
		h := mk()
		var s [4]byte
		binary.LittleEndian.PutUint32(s[:], uint32(seed))
		return func(dst, p []byte) []byte {
			h.Reset()
			if seed != 0 && first {
				_, _ = h.Write(s[:])
			}
			_, _ = h.Write(p)
			if seed != 0 && !first {
				_, _ = h.Write(s[:])
			}
			return h.Sum(dst)
		}
	}
}

// sumAlgos are the algorithms, from the one that hail likes best.
var sumAlgos = []*sumAlgo{
	{
		name: "xxh128", size: 16, listed: true,
		make: func() hash.Hash { return &xxhash{h3: xxh.New3(0), width: 16} },
		block: func(seed int32) func(dst, p []byte) []byte {
			h := xxh.New3(uint64(int64(seed)))
			return func(dst, p []byte) []byte { return append128(dst, h.Long(p)) }
		},
	},
	{
		name: "xxh3", size: 8, listed: true,
		make: func() hash.Hash { return &xxhash{h3: xxh.New3(0), width: 8} },
		block: func(seed int32) func(dst, p []byte) []byte {
			s := uint64(int64(seed))
			h := xxh.New3(s)
			return func(dst, p []byte) []byte { return binary.LittleEndian.AppendUint64(dst, h.Long64(p)) }
		},
	},
	{
		name: "xxh64", size: 8, listed: true,
		make: func() hash.Hash { return &xxhash{h64: xxh.New64(0), width: 8} },
		block: func(seed int32) func(dst, p []byte) []byte {
			return func(dst, p []byte) []byte {
				return binary.LittleEndian.AppendUint64(dst, xxh.Sum64(p, uint64(int64(seed))))
			}
		},
	},
	{name: "sha3-512", size: 64, make: func() hash.Hash { return sha3.New512() }},
	{name: "sha3-384", size: 48, make: func() hash.Hash { return sha3.New384() }},
	{name: "sha3-256", size: 32, make: func() hash.Hash { return sha3.New256() }},
	{name: "sha256", size: 32, make: sha256.New},
	{name: "md5", size: 16, make: md5.New, listed: true},
	{name: "md4", size: 16, make: md4.New, listed: true},
	{name: "sha1", size: 20, make: sha1.New, listed: true},
	{name: "none", size: 1, make: func() hash.Hash { return noHash{} }},
}

// text returns the checksum sum for a person. xxHash writes its bytes in the
// other order there, and none has only spaces.
func (a *sumAlgo) text(sum []byte) string {
	switch {
	case a.name == "none":
		return strings.Repeat(" ", 2*a.size)
	case strings.HasPrefix(a.name, "xxh"):
		sum = slices.Clone(sum)
		slices.Reverse(sum)
	}
	return hex.EncodeToString(sum)
}

// findSum returns the algorithm name, or nil.
func findSum(name string) *sumAlgo {
	if strings.EqualFold(name, "xxhash") {
		name = "xxh64"
	}
	for _, a := range sumAlgos {
		if strings.EqualFold(a.name, name) {
			return a
		}
	}
	return nil
}

// blockSum returns the function that hashes the blocks for the algorithm.
// seedFirst says that MD5 takes the seed before the data.
func (a *sumAlgo) blockSum(seed int32, seedFirst bool) func(dst, p []byte) []byte {
	switch {
	case a.block != nil:
		return a.block(seed)
	case a.name == "none":
		return func(dst, _ []byte) []byte { return append(dst, 0) }
	case a.name == "md4":
		seedFirst = false
	case a.name != "md5":
		seedFirst = true
	}
	return seeded(a.make, seedFirst)(seed)
}

// rolling is the checksum of a window that moves over the data. The bytes
// count as numbers with a sign.
type rolling struct {
	a, b uint32
}

// newRolling returns the checksum of p.
func newRolling(p []byte) rolling {
	var a, b uint32
	for len(p) >= 8 {
		q := p[:8:8]
		b0, b1, b2, b3 := uint32(int8(q[0])), uint32(int8(q[1])), uint32(int8(q[2])), uint32(int8(q[3]))
		b4, b5, b6, b7 := uint32(int8(q[4])), uint32(int8(q[5])), uint32(int8(q[6])), uint32(int8(q[7]))
		b += 8*a + 8*b0 + 7*b1 + 6*b2 + 5*b3 + 4*b4 + 3*b5 + 2*b6 + b7
		a += b0 + b1 + b2 + b3 + b4 + b5 + b6 + b7
		p = p[8:]
	}
	for _, c := range p {
		a += uint32(int8(c))
		b += a
	}
	return rolling{a, b}
}

// sum returns the checksum in 32 bits.
func (r rolling) sum() uint32 { return r.a&0xffff | r.b<<16 }

// blockLength returns the size of the blocks of a file of size bytes: the
// root of size as a multiple of 8, with 700 and 128 KiB as limits.
func blockLength(size int64) int32 {
	const least, most = 700, 128 << 10
	if size <= least*least {
		return least
	}
	n := int64(1)
	for n*n < size && n < most {
		n <<= 1
	}
	if n >= most {
		return most
	}
	root := int64(0)
	for bit := n; bit >= 8; bit >>= 1 {
		if v := root | bit; v*v <= size {
			root = v
		}
	}
	return int32(max(root, least))
}

// strongLength returns how many bytes of a strong checksum tell the blocks
// apart: twice the bits of the size of the file, less the bits of the
// rolling checksum and of the size of a block, plus ten.
func strongLength(size int64, block int32, most int) int32 {
	bias := 10
	for n := size; n > 1; n >>= 1 {
		bias += 2
	}
	for n := block; n > 1 && bias > 0; n >>= 1 {
		bias--
	}
	n := (bias + 1 - 32 + 7) / 8
	return int32(min(max(n, 2), most))
}
