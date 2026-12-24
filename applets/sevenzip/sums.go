package sevenzip

import (
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha3"
	"crypto/sha512"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"hash"
	"hash/crc32"
	"hash/crc64"
	"io"
	"math/bits"
	"slices"
	"strings"
	"unicode/utf16"
)

// checksum is a method of -scrc.
type checksum struct {
	name string
	size int
	make func() hash.Hash
}

// checksums returns the methods of -scrc, in the order of -scrc*.
func checksums() []checksum {
	return []checksum{
		{"CRC32", 4, func() hash.Hash { return crc32.NewIEEE() }},
		{"CRC64", 8, func() hash.Hash { return crc64.New(crc64.MakeTable(crc64.ECMA)) }},
		{"SHA256", sha256.Size, sha256.New},
		{"SHA1", sha1.Size, sha1.New},
		{"BLAKE2sp", blakeSize, func() hash.Hash { return newBlake2sp() }},
		{"MD5", md5.Size, md5.New},
		{"XXH64", 8, func() hash.Hash { return newXXH64() }},
		{"SHA384", sha512.Size384, sha512.New384},
		{"SHA512", sha512.Size, sha512.New},
		{"SHA3-256", 32, func() hash.Hash { return sha3.New256() }},
	}
}

// sum is the sum of the checksums of files, as one large number whose
// lowest byte comes first.
type sum struct {
	digest [sha512.Size + 8]byte
	files  int
}

// add adds the digest d, whose lowest byte comes first.
func (s *sum) add(d []byte) {
	s.files++
	carry := 0
	for i := range len(d) + 8 {
		v := int(s.digest[i]) + carry
		if i < len(d) {
			v += int(d[i])
		}
		s.digest[i] = byte(v)
		carry = v >> 8
	}
}

// text returns the text of the sum for a checksum of size bytes. A sum of
// one file has no part for the bits above.
func (s *sum) text(size int) string {
	t := digestText(s.digest[:size])
	if s.files != 1 {
		t += fmt.Sprintf("-%08X", binary.LittleEndian.Uint32(s.digest[size:]))
	}
	return t
}

// digestText returns the digest d in hexadecimal: a number in upper case
// for at most 64 bits, and the bytes in lower case for more.
func digestText(d []byte) string {
	if len(d) > 8 {
		return hex.EncodeToString(d)
	}
	r := slices.Clone(d)
	slices.Reverse(r)
	return strings.ToUpper(hex.EncodeToString(r))
}

// running is one method of a summer.
type running struct {
	checksum
	h hash.Hash
	// digest holds the digest of the last file, its lowest byte first.
	digest      []byte
	data, names sum
}

// summer calculates checksums of files.
type summer struct {
	methods []*running
}

// newSummer returns a summer for the methods of -scrc.
func newSummer(names []string) (*summer, error) {
	s := &summer{}
	seen := map[string]bool{}
	for _, list := range names {
		for _, name := range strings.Split(list, ",") {
			if name == "" {
				name = "CRC32"
			}
			found := false
			for _, c := range checksums() {
				if name == "*" || strings.EqualFold(name, c.name) {
					seen[c.name] = true
					found = true
				}
			}
			if !found {
				return nil, errNotImpl
			}
		}
	}
	for _, c := range checksums() {
		if seen[c.name] {
			s.methods = append(s.methods, &running{checksum: c, h: c.make()})
		}
	}
	return s, nil
}

// start starts a file.
func (s *summer) start() {
	for _, r := range s.methods {
		r.h.Reset()
	}
}

// Write adds data of the file.
func (s *summer) Write(p []byte) (int, error) {
	for _, r := range s.methods {
		r.h.Write(p)
	}
	return len(p), nil
}

// little returns the digest d of the method r with its lowest byte first.
// Go writes the short ones with the highest byte first.
func (r *running) little(d []byte) []byte {
	if r.size <= 8 {
		slices.Reverse(d)
	}
	return d
}

// end ends the file name, or the folder name when dir is true. The sum of
// data and names adds a checksum for each file: of a block that says
// whether it is a folder, of the checksum of its data, which is zero for a
// folder, and of its name in UTF-16.
func (s *summer) end(name string, dir bool) {
	for _, r := range s.methods {
		r.digest = r.little(r.h.Sum(nil))
		var head [16]byte
		if dir {
			head[0] = 1
			clear(r.digest)
		} else {
			r.data.add(r.digest)
		}
		r.h.Reset()
		r.h.Write(head[:])
		r.h.Write(r.digest)
		for _, u := range utf16.Encode([]rune(name)) {
			r.h.Write([]byte{byte(u), byte(u >> 8)})
		}
		r.names.add(r.little(r.h.Sum(nil)))
	}
}

// write writes the sums to w. names also writes the sums of data and
// names.
func (s *summer) write(w io.Writer, names bool) {
	for _, r := range s.methods {
		fmt.Fprintf(w, "\n%-6s for data:              %s\n", r.name, r.data.text(r.size))
		if names {
			fmt.Fprintf(w, "%-6s for data and names:    %s\n", r.name, r.names.text(r.size))
		}
	}
}

// The numbers of XXH64.
const (
	xxPrime1 = 0x9e3779b185ebca87
	xxPrime2 = 0xc2b2ae3d27d4eb4f
	xxPrime3 = 0x165667b19e3779f9
	xxPrime4 = 0x85ebca77c2b2ae63
	xxPrime5 = 0x27d4eb2f165667c5
	xxBlock  = 32
)

// xxh64 is the checksum XXH64 with the seed 0.
type xxh64 struct {
	v   [4]uint64
	buf [xxBlock]byte
	n   int
	all uint64
}

func newXXH64() *xxh64 {
	x := &xxh64{}
	x.Reset()
	return x
}

func (x *xxh64) Reset() {
	p1, p2 := uint64(xxPrime1), uint64(xxPrime2)
	*x = xxh64{v: [4]uint64{p1 + p2, p2, 0, -p1}}
}

func (x *xxh64) Size() int { return 8 }

func (x *xxh64) BlockSize() int { return xxBlock }

// xxRound mixes the word w into v.
func xxRound(v, w uint64) uint64 {
	return bits.RotateLeft64(v+w*xxPrime2, 31) * xxPrime1
}

func (x *xxh64) Write(p []byte) (int, error) {
	size := len(p)
	x.all += uint64(size)
	for len(p) > 0 {
		k := copy(x.buf[x.n:], p)
		x.n += k
		p = p[k:]
		if x.n == xxBlock {
			for i := range x.v {
				x.v[i] = xxRound(x.v[i], binary.LittleEndian.Uint64(x.buf[i*8:]))
			}
			x.n = 0
		}
	}
	return size, nil
}

func (x *xxh64) Sum(b []byte) []byte {
	h := x.v[2] + xxPrime5
	if x.all >= xxBlock {
		h = bits.RotateLeft64(x.v[0], 1) + bits.RotateLeft64(x.v[1], 7) + bits.RotateLeft64(x.v[2], 12) + bits.RotateLeft64(x.v[3], 18)
		for _, v := range x.v {
			h = (h^xxRound(0, v))*xxPrime1 + xxPrime4
		}
	}
	h += x.all
	p := x.buf[:x.n]
	for ; len(p) >= 8; p = p[8:] {
		h = bits.RotateLeft64(h^xxRound(0, binary.LittleEndian.Uint64(p)), 27)*xxPrime1 + xxPrime4
	}
	if len(p) >= 4 {
		h = bits.RotateLeft64(h^uint64(binary.LittleEndian.Uint32(p))*xxPrime1, 23)*xxPrime2 + xxPrime3
		p = p[4:]
	}
	for _, c := range p {
		h = bits.RotateLeft64(h^uint64(c)*xxPrime5, 11) * xxPrime1
	}
	h = (h ^ h>>33) * xxPrime2
	h = (h ^ h>>29) * xxPrime3
	return binary.BigEndian.AppendUint64(b, h^h>>32)
}

// The sizes of BLAKE2sp.
const (
	blakeSize   = 32
	blakeBlock  = 64
	blakeLeaves = 8
)

// blakeIV returns the start of BLAKE2s, which SHA-256 has too.
func blakeIV() [8]uint32 {
	return [8]uint32{0x6a09e667, 0xbb67ae85, 0x3c6ef372, 0xa54ff53a, 0x510e527f, 0x9b05688c, 0x1f83d9ab, 0x5be0cd19}
}

// blake2s is one node of the tree of BLAKE2sp, from RFC 7693.
type blake2s struct {
	h   [8]uint32
	t   uint64
	buf [blakeBlock]byte
	n   int
	// last is true for the last node of its level.
	last bool
}

// newBlakeNode returns the node number i at the depth depth of the tree.
func newBlakeNode(i, depth int, last bool) blake2s {
	b := blake2s{h: blakeIV(), last: last}
	// The block of the settings: the size of the digest, no key, the
	// leaves, the depth 2, and the place of the node.
	b.h[0] ^= blakeSize | blakeLeaves<<16 | 2<<24
	b.h[2] ^= uint32(i)
	b.h[3] ^= uint32(depth)<<16 | blakeSize<<24
	return b
}

// sigma returns the order of the words in each round of BLAKE2s.
func sigma() [10][16]byte {
	return [10][16]byte{
		{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15},
		{14, 10, 4, 8, 9, 15, 13, 6, 1, 12, 0, 2, 11, 7, 5, 3},
		{11, 8, 12, 0, 5, 2, 15, 13, 10, 14, 3, 6, 7, 1, 9, 4},
		{7, 9, 3, 1, 13, 12, 11, 14, 2, 6, 5, 10, 4, 0, 15, 8},
		{9, 0, 5, 7, 2, 4, 10, 15, 14, 1, 11, 12, 6, 8, 3, 13},
		{2, 12, 6, 10, 0, 11, 8, 3, 4, 13, 7, 5, 15, 14, 1, 9},
		{12, 5, 1, 15, 14, 13, 4, 10, 0, 7, 6, 3, 9, 2, 8, 11},
		{13, 11, 7, 14, 12, 1, 3, 9, 5, 0, 15, 4, 8, 6, 2, 10},
		{6, 15, 14, 9, 11, 3, 0, 8, 12, 2, 13, 7, 1, 4, 10, 5},
		{10, 2, 8, 4, 7, 6, 1, 5, 15, 11, 9, 14, 3, 12, 13, 0},
	}
}

// compress mixes the block in buf into the state.
func (b *blake2s) compress(final bool) {
	var m [16]uint32
	for i := range m {
		m[i] = binary.LittleEndian.Uint32(b.buf[i*4:])
	}
	var v [16]uint32
	copy(v[:], b.h[:])
	iv := blakeIV()
	copy(v[8:], iv[:])
	v[12] ^= uint32(b.t)
	v[13] ^= uint32(b.t >> 32)
	if final {
		v[14] = ^v[14]
		if b.last {
			v[15] = ^v[15]
		}
	}
	g := func(i, j, k, l int, x, y uint32) {
		v[i] += v[j] + x
		v[l] = bits.RotateLeft32(v[l]^v[i], -16)
		v[k] += v[l]
		v[j] = bits.RotateLeft32(v[j]^v[k], -12)
		v[i] += v[j] + y
		v[l] = bits.RotateLeft32(v[l]^v[i], -8)
		v[k] += v[l]
		v[j] = bits.RotateLeft32(v[j]^v[k], -7)
	}
	for _, s := range sigma() {
		for i := range 4 {
			g(i, 4+i, 8+i, 12+i, m[s[2*i]], m[s[2*i+1]])
		}
		for i := range 4 {
			g(i, 4+(i+1)%4, 8+(i+2)%4, 12+(i+3)%4, m[s[8+2*i]], m[s[9+2*i]])
		}
	}
	for i := range b.h {
		b.h[i] ^= v[i] ^ v[i+8]
	}
}

func (b *blake2s) write(p []byte) {
	for len(p) > 0 {
		// The last block waits for the end.
		if b.n == blakeBlock {
			b.t += blakeBlock
			b.compress(false)
			b.n = 0
		}
		k := copy(b.buf[b.n:], p)
		b.n += k
		p = p[k:]
	}
}

func (b *blake2s) sum() []byte {
	b.t += uint64(b.n)
	clear(b.buf[b.n:])
	b.compress(true)
	out := make([]byte, 0, blakeSize)
	for _, h := range b.h {
		out = binary.LittleEndian.AppendUint32(out, h)
	}
	return out
}

// blake2sp is the checksum BLAKE2sp: eight leaves take the blocks in turn,
// and a root takes their digests.
type blake2sp struct {
	leaves [blakeLeaves]blake2s
	pos    int
}

func newBlake2sp() *blake2sp {
	b := &blake2sp{}
	b.Reset()
	return b
}

func (b *blake2sp) Reset() {
	b.pos = 0
	for i := range b.leaves {
		b.leaves[i] = newBlakeNode(i, 0, i == blakeLeaves-1)
	}
}

func (b *blake2sp) Size() int { return blakeSize }

func (b *blake2sp) BlockSize() int { return blakeBlock }

func (b *blake2sp) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		k := min(len(p), blakeBlock-b.pos%blakeBlock)
		b.leaves[b.pos/blakeBlock].write(p[:k])
		p = p[k:]
		b.pos = (b.pos + k) % (blakeBlock * blakeLeaves)
	}
	return n, nil
}

func (b *blake2sp) Sum(p []byte) []byte {
	leaves := b.leaves
	root := newBlakeNode(0, 1, true)
	for i := range leaves {
		root.write(leaves[i].sum())
	}
	return append(p, root.sum()...)
}
