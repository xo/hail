package lz4

import (
	"encoding/binary"
	"math/bits"
)

// The limits of the block format.
const (
	// window is the most history that a match can go back into.
	window = 64 << 10
	// maxDistance is the largest distance of a match.
	maxDistance = window - 1
	// minMatch is the length of the shortest match.
	minMatch = 4
	// lastLiterals is the number of bytes at the end of a block that are
	// always literals.
	lastLiterals = 5
	// matchLimit is the distance from the end of a block after which no
	// match starts.
	matchLimit = 12
)

// decodeBlock decodes the block src into buf from the index pos on. The
// bytes buf[:pos] are the history that a match can use. It returns the
// index after the last byte decoded. ok is false for a damaged block, for
// one whose data goes past the end of buf, and for a match that starts
// before the history. It never writes out of buf[pos:].
func decodeBlock(buf []byte, pos int, src []byte) (end int, ok bool) {
	i := 0
	for i < len(src) {
		token := src[i]
		i++
		n := int(token >> 4)
		if n == 15 {
			n, i, ok = length(src, i, n)
			if !ok {
				return pos, false
			}
		}
		if n > len(src)-i || n > len(buf)-pos {
			return pos, false
		}
		copy(buf[pos:], src[i:i+n])
		pos += n
		i += n
		if i == len(src) {
			// The last sequence has no match. Its token can still give a
			// length for one, which LZ4 does not look at.
			return pos, true
		}
		if len(src)-i < 2 {
			return pos, false
		}
		dist := int(binary.LittleEndian.Uint16(src[i:]))
		i += 2
		if dist == 0 || dist > pos {
			return pos, false
		}
		n = int(token & 15)
		if n == 15 {
			n, i, ok = length(src, i, n)
			if !ok {
				return pos, false
			}
		}
		n += minMatch
		if n > len(buf)-pos {
			return pos, false
		}
		// A match can overlap what it writes. Each copy doubles the bytes
		// that repeat.
		from, stop := pos-dist, pos+n
		for pos < stop {
			pos += copy(buf[pos:stop], buf[from:pos])
		}
	}
	// A block ends with literals, so an empty block is damaged too.
	return pos, false
}

// length reads the bytes that extend the length n at the index i of src.
// The sum stays below 255 times the size of src, so it does not overflow.
func length(src []byte, i, n int) (int, int, bool) {
	for i < len(src) {
		c := src[i]
		i++
		n += int(c)
		if c != 255 {
			return n, i, true
		}
	}
	return 0, i, false
}

// The sizes of the tables of the match finders.
const (
	fastBits = 14
	hashBits = 15
)

// matcher finds matches. A position is an index in the stream of all data,
// modulo 2^32. The matcher checks the bytes of each candidate, so a stale
// position in a table does no harm.
type matcher struct {
	// level is the level of compression. The levels 2 and up follow
	// chains of positions.
	level int
	// step is the first step of the fast search. A larger step gives more
	// speed and less compression.
	step int
	// table holds the last position of each hash.
	table []uint32
	// chain holds the distance from each position, modulo 64 KiB, to the
	// position before it with the same hash.
	chain []uint16
	// next is the first index of the buffer that is not in the chains.
	next int
}

// newMatcher returns a matcher for the level level. A level below 0 is a
// fast level.
func newMatcher(level int) *matcher {
	m := &matcher{level: min(level, 12), step: 1}
	if level < 0 {
		m.step = min(-level, 1<<16)
	}
	if m.chains() {
		m.table = make([]uint32, 1<<hashBits)
		m.chain = make([]uint16, window)
	} else {
		m.table = make([]uint32, 1<<fastBits)
	}
	return m
}

// chains reports whether the matcher follows chains.
func (m *matcher) chains() bool {
	return m.level >= 2
}

// clone returns a copy of m.
func (m *matcher) clone() *matcher {
	c := *m
	c.table = append([]uint32(nil), m.table...)
	c.chain = append([]uint16(nil), m.chain...)
	return &c
}

// copyFrom makes the tables of m equal to those of o, which has the same
// level.
func (m *matcher) copyFrom(o *matcher) {
	copy(m.table, o.table)
	copy(m.chain, o.chain)
}

// hash returns the hash of the word v in n bits.
func hash(v uint32, n int) uint32 {
	return v * prime1 >> (32 - n)
}

// load puts the positions of buf in the tables. base is the position of
// buf[0].
func (m *matcher) load(buf []byte, base uint32) {
	m.next = 0
	if m.chains() {
		m.insert(buf, base, len(buf)-minMatch+1)
		return
	}
	for i := 0; i+minMatch <= len(buf); i += 3 {
		m.table[hash(binary.LittleEndian.Uint32(buf[i:]), fastBits)] = base + uint32(i)
	}
}

// insert puts the indexes of buf from m.next up to end in the chains.
func (m *matcher) insert(buf []byte, base uint32, end int) {
	for ; m.next < end; m.next++ {
		h := hash(binary.LittleEndian.Uint32(buf[m.next:]), hashBits)
		p := base + uint32(m.next)
		m.chain[p&maxDistance] = uint16(min(p-m.table[h], maxDistance))
		m.table[h] = p
	}
}

// encodeBlock appends the block of buf[start:] to dst. The bytes
// buf[:start] are the history, and base is the position of buf[0].
func (m *matcher) encodeBlock(dst, buf []byte, start int, base uint32) []byte {
	if m.chains() {
		return m.encodeChains(dst, buf, start, base)
	}
	anchor, limit := start, len(buf)-matchLimit
	for i := start; i <= limit; {
		word := binary.LittleEndian.Uint32(buf[i:])
		h := hash(word, fastBits)
		p := base + uint32(i)
		dist := p - m.table[h]
		m.table[h] = p
		if dist == 0 || dist > maxDistance || dist > uint32(i) || binary.LittleEndian.Uint32(buf[i-int(dist):]) != word {
			// The step grows where nothing matches.
			i += m.step + (i-anchor)>>6
			continue
		}
		from := i - int(dist)
		n := minMatch + common(buf, from+minMatch, i+minMatch)
		for i > anchor && from > 0 && buf[i-1] == buf[from-1] {
			i--
			from--
			n++
		}
		dst = appendSequence(dst, buf[anchor:i], int(dist), n)
		// The table takes a few positions of a long match, so that a later
		// block that is linked can find the data.
		for j := i + 128; j < i+n; j += 128 {
			m.table[hash(binary.LittleEndian.Uint32(buf[j-2:]), fastBits)] = base + uint32(j-2)
		}
		i += n
		anchor = i
		if i <= limit {
			m.table[hash(binary.LittleEndian.Uint32(buf[i-2:]), fastBits)] = base + uint32(i-2)
		}
	}
	return appendLiterals(dst, buf[anchor:])
}

// encodeChains is encodeBlock for the levels that follow chains. It looks
// for a longer match at the next byte before it takes a match.
func (m *matcher) encodeChains(dst, buf []byte, start int, base uint32) []byte {
	// The last bytes of the history had no word of four bytes until now.
	m.next = max(start-minMatch+1, 0)
	anchor, limit := start, len(buf)-matchLimit
	for i := start; i <= limit; {
		n, dist := m.longest(buf, base, i, minMatch-1)
		if n < minMatch {
			i++
			continue
		}
		for i < limit {
			n2, dist2 := m.longest(buf, base, i+1, n)
			if n2 <= n {
				break
			}
			i, n, dist = i+1, n2, dist2
		}
		dst = appendSequence(dst, buf[anchor:i], dist, n)
		i += n
		anchor = i
		m.insert(buf, base, min(i, len(buf)-minMatch+1))
	}
	m.insert(buf, base, len(buf)-minMatch+1)
	return appendLiterals(dst, buf[anchor:])
}

// longest returns the length and the distance of the longest match at the
// index i that is longer than best, or best and 0.
func (m *matcher) longest(buf []byte, base uint32, i, best int) (int, int) {
	m.insert(buf, base, i+1)
	p := base + uint32(i)
	dist, found := uint32(0), 0
	word := binary.LittleEndian.Uint32(buf[i:])
	for range 1 << (m.level - 1) {
		d := uint32(m.chain[(p-dist)&maxDistance])
		dist += d
		if d == 0 || dist > maxDistance || dist > uint32(i) {
			break
		}
		from := i - int(dist)
		if binary.LittleEndian.Uint32(buf[from:]) != word {
			continue
		}
		if n := minMatch + common(buf, from+minMatch, i+minMatch); n > best {
			best, found = n, int(dist)
			if i+n >= len(buf)-lastLiterals {
				break
			}
		}
	}
	return best, found
}

// common returns how many bytes from the indexes a and b on are equal,
// where a is below b. It leaves the last literals of the block.
func common(buf []byte, a, b int) int {
	start, end := b, len(buf)-lastLiterals
	for b+8 <= end {
		x := binary.LittleEndian.Uint64(buf[a:]) ^ binary.LittleEndian.Uint64(buf[b:])
		if x != 0 {
			return b - start + bits.TrailingZeros64(x)/8
		}
		a += 8
		b += 8
	}
	for b < end && buf[a] == buf[b] {
		a++
		b++
	}
	return b - start
}

// appendSequence appends the literals lit and a match of n bytes at the
// distance dist.
func appendSequence(dst, lit []byte, dist, n int) []byte {
	n -= minMatch
	dst = append(dst, byte(min(len(lit), 15)<<4|min(n, 15)))
	dst = appendLength(dst, len(lit))
	dst = append(dst, lit...)
	dst = append(dst, byte(dist), byte(dist>>8))
	return appendLength(dst, n)
}

// appendLiterals appends the last sequence of a block.
func appendLiterals(dst, lit []byte) []byte {
	dst = append(dst, byte(min(len(lit), 15)<<4))
	dst = appendLength(dst, len(lit))
	return append(dst, lit...)
}

// appendLength appends the bytes that extend a length of n, which the token
// gives up to 15.
func appendLength(dst []byte, n int) []byte {
	if n < 15 {
		return dst
	}
	for n -= 15; n >= 255; n -= 255 {
		dst = append(dst, 255)
	}
	return append(dst, byte(n))
}
