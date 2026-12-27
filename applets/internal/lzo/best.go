package lzo

import "encoding/binary"

// This file looks for the shortest block. Each instruction of LZO1X has a
// whole number of bytes, so the length of a block is a sum that depends only
// on the literals since the last match. best goes over the positions of a
// block, and keeps the shortest way to each position for each number of
// literals at its end.

const (
	// span is the number of positions that best looks at before it writes.
	span = 1 << 13
	// maxNice is the largest number of bytes for which a match is good
	// enough to take it at once.
	maxNice = 1 << 11
	// longMatch is a length after which the search does less: it looks at
	// fewer matches at the next position, which is inside a long match
	// already, and it leaves out most shorter parts of the match.
	longMatch = 48
)

// endless is the cost of a way that does not exist.
const endless = 1 << 30

// unknown holds the costs of a position before the search finds a way.
var unknown = [manyLiterals + 1]int32{endless, endless, endless, endless, endless}

// node holds the shortest ways to one position.
type node struct {
	// cost holds the number of bytes of the way that ends with a match, then
	// of those that end with 1, 2 and 3 literals after one, and with more.
	cost [manyLiterals + 1]int32
	// n and dist are the match at the end of the first way, and before is
	// the number of literals before it, up to manyLiterals.
	n, dist int32
	before  uint8
	// more is true when the last way comes from another way with
	// manyLiterals, and run is its number of literals.
	more bool
	run  int32
}

// step is a match of the way that best chose.
type step struct {
	at, n, dist int
}

// best holds the tables of the search.
type best struct {
	// depth is the number of positions of a chain that a search looks at,
	// and nice the length that ends a search.
	depth, nice int
	// Each of these tables holds one more than the last position: pairs of
	// each 2 bytes, triples of each hash of 3 bytes, and head of each hash of
	// 4 bytes. The nearest match of 2 or 3 bytes is always the best one.
	// chain holds the distance from each position to the one before it with
	// the same hash of 4 bytes.
	pairs, triples, head []int32
	chain                []uint16
	// next is the first position that is not in the tables.
	next  int
	nodes []node
	steps []step
}

// newBest returns the tables for the level.
func newBest(level int) *best {
	b := &best{
		pairs: make([]int32, 1<<16), triples: make([]int32, 1<<tripleBits), head: make([]int32, 1<<headBits),
		chain: make([]uint16, ring), nodes: make([]node, span+maxNice+1),
	}
	switch level {
	case 7:
		b.depth, b.nice = 16, 64
	case 8:
		b.depth, b.nice = 64, 256
	default:
		b.depth, b.nice = 256, maxNice
	}
	return b
}

// hash3 returns the hash of the first three bytes of the word v.
func hash3(v uint32) uint32 {
	return v << 8 * prime >> (32 - tripleBits)
}

// hash4 returns the hash of the word v.
func hash4(v uint32) uint32 {
	return v * prime >> (32 - headBits)
}

// insert puts the positions up to end in the tables. The last positions of
// a block, which have no word of four bytes, stay out.
func (b *best) insert(src []byte, end int) {
	for end = min(end, len(src)-3); b.next < end; b.next++ {
		p := b.next
		v := binary.LittleEndian.Uint32(src[p:])
		h := &b.head[hash4(v)]
		d := p + 1 - int(*h)
		if *h == 0 || d > maxDistance {
			d = 0
		}
		b.chain[p&(ring-1)] = uint16(d)
		*h = int32(p + 1)
		b.triples[hash3(v)] = int32(p + 1)
		b.pairs[uint16(v)] = int32(p + 1)
	}
}

// encode writes the block of src.
func (b *best) encode(e *encoder, src []byte) {
	clear(b.pairs)
	clear(b.triples)
	clear(b.head)
	b.next = 0
	// anchor is the first byte that is not in the block.
	anchor := 0
	for at := 0; at < len(src); {
		at = b.span(src, anchor, at)
		for i := len(b.steps) - 1; i >= 0; i-- {
			s := b.steps[i]
			e.literals(src[anchor:s.at])
			e.match(s.dist, s.n)
			anchor = s.at + s.n
		}
	}
	e.literals(src[anchor:])
}

// span finds the way from the position at, with the literals from anchor
// before it. It puts the matches in b.steps, the last one first, and returns
// the position where it stopped.
func (b *best) span(src []byte, anchor, at int) int {
	b.steps = b.steps[:0]
	end := min(span, len(src)-at)
	nodes := b.nodes
	// known is the last position that has a node.
	known := 0
	// last is the length of the longest match at the position before.
	last := 0
	nodes[0] = node{cost: unknown, run: int32(at - anchor)}
	nodes[0].cost[min(at-anchor, manyLiterals)] = 0
	for i := 0; i < end; i++ {
		n := &nodes[i]
		b.reach(&known, i+1)
		n.literal(&nodes[i+1])
		p := at + i
		if p+4 > len(src) {
			continue
		}
		b.insert(src, p)
		from := n.cheapest(0, manyLiterals)
		v := binary.LittleEndian.Uint32(src[p:])
		if q := int(b.pairs[uint16(v)]) - 1; q >= 0 && p-q <= pairs {
			b.reach(&known, i+2)
			k := n.cheapest(1, manyLiterals-1)
			nodes[i+2].take(n.cost[k]+2, 2, p-q, k)
		}
		q := int(b.triples[hash3(v)]) - 1
		if q < 0 || p-q > maxDistance {
			continue
		}
		if (binary.LittleEndian.Uint32(src[q:])^v)<<8 == 0 {
			b.reach(&known, i+3)
			nodes[i+3].take(n.cost[from]+matchCost(p-q, 3), 3, p-q, from)
			if p-q > near && p-q <= farther {
				nodes[i+3].take(n.cost[manyLiterals]+2, 3, p-q, manyLiterals)
			}
		}
		length, depth := 3, b.depth
		if last > longMatch {
			depth = max(depth>>4, 1)
		}
		last = 0
		q = int(b.head[hash4(v)]) - 1
		for range depth {
			if q < 0 || p-q > maxDistance || p+length >= len(src) {
				break
			}
			if binary.LittleEndian.Uint32(src[q+length-3:]) == binary.LittleEndian.Uint32(src[p+length-3:]) {
				if m := common(src, q, p); m > length {
					if m >= b.nice {
						// The block takes this match at once, to its end.
						b.insert(src, p+m)
						b.steps = append(b.steps, step{p, m, p - q})
						b.trace(at, i, from)
						return p + m
					}
					b.reach(&known, i+m)
					for k := length + 1; k <= m; k++ {
						if k > longMatch && k < m-longMatch {
							// A part of a long match seldom helps.
							k = m - longMatch
						}
						nodes[i+k].take(n.cost[from]+matchCost(p-q, k), k, p-q, from)
					}
					length, last = m, m
				}
			}
			d := int(b.chain[q&(ring-1)])
			if d == 0 {
				break
			}
			q -= d
		}
	}
	b.trace(at, end, nodes[end].cheapest(0, manyLiterals))
	return at + end
}

// reach makes the nodes up to end ready. known is the last one that is.
func (b *best) reach(known *int, end int) {
	for ; *known < end; *known++ {
		b.nodes[*known+1].cost = unknown
	}
}

// cheapest returns the state from first to last whose way is the shortest.
func (n *node) cheapest(first, last int) int {
	for k := first + 1; k <= last; k++ {
		if n.cost[k] < n.cost[first] {
			first = k
		}
	}
	return first
}

// literal makes the ways to the next position next that end with one more
// literal than those to n.
func (n *node) literal(next *node) {
	for k := 1; k < manyLiterals; k++ {
		next.cost[k] = n.cost[k-1] + 1
	}
	// The fourth literal needs an instruction, and long runs need more bytes
	// for their length.
	fresh, more := n.cost[manyLiterals-1]+2, n.cost[manyLiterals]+1
	if r := n.run; r >= 18 && (r-18)%255 == 0 {
		more++
	}
	next.cost[manyLiterals], next.more, next.run = fresh, false, manyLiterals
	// Of two equal ways, the longer run is better: it has more bytes to go
	// before its length grows again.
	if more <= fresh {
		next.cost[manyLiterals], next.more, next.run = more, true, n.run+1
	}
}

// take makes a match of length bytes at the distance dist the end of the way
// to n, when its cost is less. before is the number of literals before it.
func (n *node) take(cost int32, length, dist, before int) {
	if cost < n.cost[0] {
		n.cost[0], n.n, n.dist, n.before = cost, int32(length), int32(dist), uint8(before)
	}
}

// matchCost returns the number of bytes of a match of n bytes, 3 or more, at
// the distance dist, after any literals.
func matchCost(dist, n int) int32 {
	switch {
	case dist <= near && n <= 8:
		return 2
	case dist <= middle && n <= 2+31, n <= 2+7:
		return 3
	case dist <= middle:
		return int32(4 + (n-2-31-1)/255)
	}
	return int32(4 + (n-2-7-1)/255)
}

// trace adds the matches of the way to the node i to b.steps. The way is the
// one with state literals at its end, up to manyLiterals. at is the position
// of the first node.
func (b *best) trace(at, i, state int) {
	for i > 0 {
		n := &b.nodes[i]
		switch {
		case state == 0:
			b.steps = append(b.steps, step{at + i - int(n.n), int(n.n), int(n.dist)})
			i, state = i-int(n.n), int(n.before)
		case state == manyLiterals && n.more:
			i--
		default:
			i, state = i-1, state-1
		}
	}
}
