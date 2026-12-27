package lzo

import (
	"encoding/binary"
	"math/bits"
)

// This file writes blocks of LZO1X. Its two match finders are of hail, so the
// bytes differ from those of the library LZO, and every decoder reads them.

// The numbers of the levels. The levels from 2 to 6 are the same, as in lzop.
const (
	// LevelDefault is the level of lzop without a flag.
	LevelDefault = 3
	// levelBest is the first level that looks for the shortest block.
	levelBest = 7
)

// The sizes of the tables of the match finders.
const (
	fastBits   = 13
	usualBits  = 15
	headBits   = 15
	tripleBits = 15
	// ring is the number of positions that the chains hold. It is a power
	// of 2 above maxDistance.
	ring = 1 << 16
)

// prime spreads the bits of a word over its hash.
const prime = 2654435761

// Compressor compresses blocks. It keeps its tables from one block to the
// next, and no data of a block.
type Compressor struct {
	level int
	// table holds one more than the last position of each hash. Zero is no
	// position.
	table []int32
	best  *best
}

// NewCompressor returns a compressor for a level from 1 to 9.
func NewCompressor(level int) *Compressor {
	c := &Compressor{level: level}
	switch {
	case level >= levelBest:
		c.best = newBest(level)
	case level == 1:
		c.table = make([]int32, 1<<fastBits)
	default:
		c.table = make([]int32, 1<<usualBits)
	}
	return c
}

// Append appends the block of src to dst, and returns the longer slice. The
// block can be a little longer than src.
func (c *Compressor) Append(dst, src []byte) []byte {
	e := encoder{dst: dst, start: true}
	if c.best != nil {
		c.best.encode(&e, src)
	} else {
		c.greedy(&e, src)
	}
	return append(e.dst, 16|1, 0, 0)
}

// greedy takes the first match that it finds. It looks at one position for
// each hash.
func (c *Compressor) greedy(e *encoder, src []byte) {
	const word = 4
	clear(c.table)
	table, shift := c.table, 32-(bits.Len(uint(len(c.table)))-1)
	anchor, limit := 0, len(src)-8
	step := 5
	if c.level == 1 {
		step = 4
	}
	for i := 0; i <= limit; {
		v := binary.LittleEndian.Uint32(src[i:])
		h := &table[v*prime>>shift]
		from := int(*h) - 1
		*h = int32(i + 1)
		if from < 0 || i-from > maxDistance || binary.LittleEndian.Uint32(src[from:]) != v {
			// The step grows where nothing matches.
			i += 1 + (i-anchor)>>step
			continue
		}
		n := word + common(src, from+word, i+word)
		for i > anchor && from > 0 && src[i-1] == src[from-1] {
			i, from, n = i-1, from-1, n+1
		}
		e.literals(src[anchor:i])
		e.match(i-from, n)
		i += n
		anchor = i
		if i <= limit {
			table[binary.LittleEndian.Uint32(src[i-2:])*prime>>shift] = int32(i - 1)
		}
	}
	e.literals(src[anchor:])
}

// common returns how many bytes from the indexes a and b on are equal, where
// a is below b.
func common(src []byte, a, b int) int {
	start := b
	for b+8 <= len(src) {
		x := binary.LittleEndian.Uint64(src[a:]) ^ binary.LittleEndian.Uint64(src[b:])
		if x != 0 {
			return b - start + bits.TrailingZeros64(x)>>3
		}
		a, b = a+8, b+8
	}
	for b < len(src) && src[a] == src[b] {
		a, b = a+1, b+1
	}
	return b - start
}

// encoder writes the instructions of a block.
type encoder struct {
	dst []byte
	// start is true before the first instruction.
	start bool
	// many is true when the last instruction copied 4 literals or more.
	many bool
}

// literals writes the literals lit, which follow a match or start the block.
func (e *encoder) literals(lit []byte) {
	n := len(lit)
	e.many = n >= manyLiterals
	switch {
	case n == 0:
		return
	case e.start && n <= maxFirstRun:
		e.dst = append(e.dst, byte(firstRun+n))
	case n < manyLiterals && !e.start:
		// The low bits of the byte before the last one of each match hold
		// the number.
		e.dst[len(e.dst)-2] |= byte(n)
	case n <= 3+15:
		e.dst = append(e.dst, byte(n-3))
	default:
		e.dst = appendLength(append(e.dst, 0), n-3-15)
	}
	e.start = false
	e.dst = append(e.dst, lit...)
}

// match writes a match of n bytes at the distance dist. Its two shortest
// forms need the literals before it that [cost] asks for.
func (e *encoder) match(dist, n int) {
	d := dist - 1
	switch {
	case n == 2:
		e.dst = append(e.dst, byte(d&3<<2), byte(d>>2))
	case n <= 4 && dist <= near:
		e.dst = append(e.dst, byte(64|(n-3)<<5|d&7<<2), byte(d>>3))
	case n <= 8 && dist <= near:
		e.dst = append(e.dst, byte(128|(n-5)<<5|d&7<<2), byte(d>>3))
	case n == 3 && e.many && dist > near && dist <= farther:
		d -= near
		e.dst = append(e.dst, byte(d&3<<2), byte(d>>2))
	case dist <= middle:
		if n <= 2+31 {
			e.dst = append(e.dst, byte(32|(n-2)))
		} else {
			e.dst = appendLength(append(e.dst, 32), n-2-31)
		}
		e.dst = append(e.dst, byte(d<<2), byte(d>>6))
	default:
		d = dist - middle
		high := d >> 11 & 8
		if n <= 2+7 {
			e.dst = append(e.dst, byte(16|high|(n-2)))
		} else {
			e.dst = appendLength(append(e.dst, byte(16|high)), n-2-7)
		}
		e.dst = append(e.dst, byte(d<<2), byte(d>>6))
	}
	e.start, e.many = false, false
}

// appendLength appends the bytes that add n, which is above 0, to a length.
func appendLength(dst []byte, n int) []byte {
	for ; n > 255; n -= 255 {
		dst = append(dst, 0)
	}
	return append(dst, byte(n))
}
