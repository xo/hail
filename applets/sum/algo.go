package sum

import (
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha3"
	"crypto/sha512"
	"encoding/binary"
	"hash"
	"hash/crc32"
	"strconv"

	"golang.org/x/crypto/blake2b"
)

// algo is an algorithm of cksum.
type algo struct {
	// name is the argument of -a, such as "sha2".
	name string
	// display names the algorithm in the message of a line that is not a
	// checksum, such as "SHA2" or "BLAKE2b".
	display string
	// legacy is true for bsd, sysv, crc and crc32b, which print a number
	// and a size and cannot check.
	legacy bool
	// bits holds the lengths that -l takes, and nil when -l does not
	// apply. blake2b takes every multiple of 8 up to 512.
	bits []int
	// size is the length of the digest in bits when -l is not given, or
	// 0 when -l must be given.
	size int
}

// The algorithms, in the order of the list of cksum.
var (
	algoBSD     = &algo{name: "bsd", display: "BSD", legacy: true}
	algoSysV    = &algo{name: "sysv", display: "SYSV", legacy: true}
	algoCRC     = &algo{name: "crc", display: "CRC", legacy: true}
	algoCRC32B  = &algo{name: "crc32b", display: "CRC32B", legacy: true}
	algoMD5     = &algo{name: "md5", display: "MD5", size: 128}
	algoSHA1    = &algo{name: "sha1", display: "SHA1", size: 160}
	algoSHA224  = &algo{name: "sha224", display: "SHA224", size: 224}
	algoSHA256  = &algo{name: "sha256", display: "SHA256", size: 256}
	algoSHA384  = &algo{name: "sha384", display: "SHA384", size: 384}
	algoSHA512  = &algo{name: "sha512", display: "SHA512", size: 512}
	algoSHA2    = &algo{name: "sha2", display: "SHA2", bits: []int{224, 256, 384, 512}}
	algoSHA3    = &algo{name: "sha3", display: "SHA3", bits: []int{224, 256, 384, 512}}
	algoBLAKE2b = &algo{name: "blake2b", display: "BLAKE2b", bits: []int{}, size: 512}
	algoSM3     = &algo{name: "sm3", display: "SM3", size: 256}
)

// The algorithms that only shasum has. cksum does not list them.
var (
	algoSHA512x224 = &algo{name: "512224", display: "SHA512/224", size: 224}
	algoSHA512x256 = &algo{name: "512256", display: "SHA512/256", size: 256}
)

// algos lists the algorithms of cksum in the order of its messages.
func algos() []*algo {
	return []*algo{algoBSD, algoSysV, algoCRC, algoCRC32B, algoMD5, algoSHA1,
		algoSHA224, algoSHA256, algoSHA384, algoSHA512, algoSHA2, algoSHA3, algoBLAKE2b, algoSM3}
}

// digest is an algorithm with its length in bits, such as SHA2 with 256.
type digest struct {
	a    *algo
	bits int
	// mode is how shasum reads the file: modeUniversal, modeBits, or 0 for
	// the bytes as they are.
	mode byte
}

// concrete returns the algorithm of SHA2 of the length bits, such as
// sha256, or a itself.
func (d digest) concrete() digest {
	if d.a == algoSHA2 {
		for _, a := range []*algo{algoSHA224, algoSHA256, algoSHA384, algoSHA512} {
			if a.size == d.bits {
				return digest{a: a, bits: d.bits}
			}
		}
	}
	return d
}

// tag returns the name of the digest in a tagged line, such as "SHA256",
// "SHA3-256" or "BLAKE2b-128".
func (d digest) tag() string {
	switch d.a {
	case algoSHA3:
		return "SHA3-" + strconv.Itoa(d.bits)
	case algoBLAKE2b:
		if d.bits != 512 {
			return "BLAKE2b-" + strconv.Itoa(d.bits)
		}
	}
	return d.concrete().a.display
}

// newHash returns a new hash of the digest, or nil when Go has none.
func (d digest) newHash() hash.Hash {
	switch d.mode {
	case modeUniversal:
		return &universalHash{Hash: digest{a: d.a, bits: d.bits}.newHash()}
	case modeBits:
		return &bitsHash{Hash: digest{a: d.a, bits: d.bits}.newHash()}
	}
	switch d.concrete().a {
	case algoMD5:
		return md5.New()
	case algoSHA1:
		return sha1.New()
	case algoSHA224:
		return sha256.New224()
	case algoSHA256:
		return sha256.New()
	case algoSHA384:
		return sha512.New384()
	case algoSHA512:
		return sha512.New()
	case algoSHA512x224:
		return sha512.New512_224()
	case algoSHA512x256:
		return sha512.New512_256()
	case algoSHA3:
		switch d.bits {
		case 224:
			return sha3.New224()
		case 256:
			return sha3.New256()
		case 384:
			return sha3.New384()
		case 512:
			return sha3.New512()
		}
	case algoBLAKE2b:
		h, err := blake2b.New(d.bits/8, nil)
		if err != nil {
			return nil
		}
		return h
	case algoCRC:
		return &crcHash{table: newCRCTable()}
	case algoCRC32B:
		return &crc32bHash{crc: crc32.NewIEEE()}
	case algoBSD:
		return &bsdHash{}
	case algoSysV:
		return &sysvHash{}
	}
	return nil
}

// crcTable holds the tables of the CRC of POSIX cksum, the polynomial
// 0x04C11DB7 with the most significant bit first. The first table takes
// one byte. Table k takes a byte that is k bytes before the last of a
// block of 16, so that the CRC can take 16 bytes at a time.
type crcTable [16][256]uint32

// newCRCTable returns the tables of the CRC of POSIX cksum.
func newCRCTable() *crcTable {
	t := new(crcTable)
	for i := range t[0] {
		c := uint32(i) << 24
		for range 8 {
			if c&0x80000000 != 0 {
				c = c<<1 ^ 0x04C11DB7
			} else {
				c <<= 1
			}
		}
		t[0][i] = c
	}
	for k := 1; k < len(t); k++ {
		for i := range t[k] {
			c := t[k-1][i]
			t[k][i] = c<<8 ^ t[0][c>>24]
		}
	}
	return t
}

// update returns the CRC crc after the bytes p, 16 bytes at a time.
func (t *crcTable) update(crc uint32, p []byte) uint32 {
	for ; len(p) >= 16; p = p[16:] {
		crc ^= binary.BigEndian.Uint32(p)
		crc = t[15][crc>>24] ^ t[14][byte(crc>>16)] ^ t[13][byte(crc>>8)] ^ t[12][byte(crc)] ^
			t[11][p[4]] ^ t[10][p[5]] ^ t[9][p[6]] ^ t[8][p[7]] ^
			t[7][p[8]] ^ t[6][p[9]] ^ t[5][p[10]] ^ t[4][p[11]] ^
			t[3][p[12]] ^ t[2][p[13]] ^ t[1][p[14]] ^ t[0][p[15]]
	}
	for _, b := range p {
		crc = crc<<8 ^ t[0][byte(crc>>24)^b]
	}
	return crc
}

// counter counts the bytes of a legacy sum.
type counter struct {
	n uint64
}

// Count returns the number of bytes that the hash took.
func (c *counter) Count() uint64 {
	return c.n
}

// crcHash is the CRC of POSIX cksum. Its sum is 4 bytes, big endian.
type crcHash struct {
	counter
	crc   uint32
	table *crcTable
	// buf holds the bytes of a write with their bits reversed, where
	// update uses the CRC of hash/crc32.
	buf []byte
}

func (h *crcHash) Write(p []byte) (int, error) {
	h.n += uint64(len(p))
	h.crc = h.update(h.crc, p)
	return len(p), nil
}

func (h *crcHash) Sum(b []byte) []byte {
	crc := h.crc
	for n := h.n; n > 0; n >>= 8 {
		crc = crc<<8 ^ h.table[0][byte(crc>>24)^byte(n)]
	}
	return binary.BigEndian.AppendUint32(b, ^crc)
}

func (h *crcHash) Reset()         { h.crc, h.n = 0, 0 }
func (h *crcHash) Size() int      { return 4 }
func (h *crcHash) BlockSize() int { return 1 }

// crc32bHash is the CRC-32 of ITU V.42, as gzip computes it.
type crc32bHash struct {
	counter
	crc hash.Hash32
}

func (h *crc32bHash) Write(p []byte) (int, error) {
	h.n += uint64(len(p))
	return h.crc.Write(p)
}

func (h *crc32bHash) Sum(b []byte) []byte { return h.crc.Sum(b) }
func (h *crc32bHash) Reset()              { h.crc.Reset(); h.n = 0 }
func (h *crc32bHash) Size() int           { return 4 }
func (h *crc32bHash) BlockSize() int      { return 1 }

// bsdHash is the 16 bit sum of BSD, which rotates right before each byte.
type bsdHash struct {
	counter
	sum uint16
}

func (h *bsdHash) Write(p []byte) (int, error) {
	for _, b := range p {
		h.sum = (h.sum>>1 | h.sum<<15) + uint16(b)
	}
	h.n += uint64(len(p))
	return len(p), nil
}

func (h *bsdHash) Sum(b []byte) []byte {
	return binary.BigEndian.AppendUint16(b, h.sum)
}

func (h *bsdHash) Reset()         { *h = bsdHash{} }
func (h *bsdHash) Size() int      { return 2 }
func (h *bsdHash) BlockSize() int { return 1 }

// sysvHash is the sum of System V: the sum of the bytes, folded to 16
// bits.
type sysvHash struct {
	counter
	sum uint32
}

func (h *sysvHash) Write(p []byte) (int, error) {
	for _, b := range p {
		h.sum += uint32(b)
	}
	h.n += uint64(len(p))
	return len(p), nil
}

func (h *sysvHash) Sum(b []byte) []byte {
	r := h.sum&0xffff + h.sum>>16
	return binary.BigEndian.AppendUint16(b, uint16(r&0xffff+r>>16))
}

func (h *sysvHash) Reset()         { *h = sysvHash{} }
func (h *sysvHash) Size() int      { return 2 }
func (h *sysvHash) BlockSize() int { return 1 }
