package icdiff

import (
	"cmp"

	"github.com/xo/hail/internal/ptrsort"
)

// block is a run of n elements that two sequences share, at a[i:i+n] and
// b[j:j+n].
type block struct {
	i, j, n int
}

// op is one step that turns a part of a into a part of b: a[i1:i2] becomes
// b[j1:j2].
type op struct {
	tag    byte
	i1, i2 int
	j1, j2 int
}

// The tags of an op.
const (
	opEqual   = '='
	opReplace = 'r'
	opDelete  = 'd'
	opInsert  = 'i'
)

// matcher compares two sequences in the way that icdiff 2.0.10 compares
// them under Python 3.14 (W133). It finds the longest run that the two
// share and that holds no junk element, takes it, and does the same on the
// parts at its left and at its right. Of two runs of the same length, it
// takes the one that starts first in a, and then the one that starts first
// in b. A run then grows over equal elements at both of its ends, first
// over elements that are not junk, and then over junk.
//
// When b holds 200 elements or more, an element that b holds more than
// len(b)/100+1 times is popular. A run never starts on a popular element,
// but it can grow over one.
type matcher[T comparable] struct {
	a, b []T
	// junk reports whether an element of b is junk, or is nil.
	junk func(T) bool
	// where holds the places in b of each element that is not junk and
	// not popular.
	where map[T][]int
	// blocks holds the matching blocks once they are found.
	blocks []block
	// count holds the number of times that b holds each element, for
	// quickRatio.
	count map[T]int
}

// newMatcher returns a matcher of a and b, with the junk elements that
// junk reports.
func newMatcher[T comparable](a, b []T, junk func(T) bool) *matcher[T] {
	m := &matcher[T]{junk: junk}
	m.setB(b)
	m.a = a
	return m
}

// setA replaces a, and keeps what the matcher knows of b.
func (m *matcher[T]) setA(a []T) {
	m.a = a
	m.blocks = nil
}

// setB replaces b, and finds the places of its elements.
func (m *matcher[T]) setB(b []T) {
	m.b = b
	m.blocks = nil
	m.count = nil
	m.where = make(map[T][]int)
	for j, e := range b {
		m.where[e] = append(m.where[e], j)
	}
	if m.junk != nil {
		for e := range m.where {
			if m.junk(e) {
				delete(m.where, e)
			}
		}
	}
	if n := len(b); n >= 200 {
		most := n/100 + 1
		for e, places := range m.where {
			if len(places) > most {
				delete(m.where, e)
			}
		}
	}
}

// isJunk reports whether e is a junk element.
func (m *matcher[T]) isJunk(e T) bool {
	return m.junk != nil && m.junk(e)
}

// longest returns the longest block in a[alo:ahi] and b[blo:bhi], as the
// type comment of matcher describes. Its n is 0 when there is none.
func (m *matcher[T]) longest(alo, ahi, blo, bhi int) block {
	best := block{i: alo, j: blo}
	// runs[j] holds the length of the run that ends at a[i-1] and b[j],
	// for the last value of i, and next the same for i.
	runs := make(map[int]int)
	for i := alo; i < ahi; i++ {
		next := make(map[int]int)
		for _, j := range m.where[m.a[i]] {
			if j < blo {
				continue
			}
			if j >= bhi {
				break
			}
			k := runs[j-1] + 1
			next[j] = k
			if k > best.n {
				best = block{i: i - k + 1, j: j - k + 1, n: k}
			}
		}
		runs = next
	}
	a, b := m.a, m.b
	for best.i > alo && best.j > blo && !m.isJunk(b[best.j-1]) && a[best.i-1] == b[best.j-1] {
		best.i, best.j, best.n = best.i-1, best.j-1, best.n+1
	}
	for best.i+best.n < ahi && best.j+best.n < bhi && !m.isJunk(b[best.j+best.n]) && a[best.i+best.n] == b[best.j+best.n] {
		best.n++
	}
	for best.i > alo && best.j > blo && m.isJunk(b[best.j-1]) && a[best.i-1] == b[best.j-1] {
		best.i, best.j, best.n = best.i-1, best.j-1, best.n+1
	}
	for best.i+best.n < ahi && best.j+best.n < bhi && m.isJunk(b[best.j+best.n]) && a[best.i+best.n] == b[best.j+best.n] {
		best.n++
	}
	return best
}

// matchingBlocks returns the blocks that a and b share, in order, with no
// two blocks next to each other in both sequences. The last block is
// {len(a), len(b), 0}.
func (m *matcher[T]) matchingBlocks() []block {
	if m.blocks != nil {
		return m.blocks
	}
	type span struct{ alo, ahi, blo, bhi int }
	todo := []span{{0, len(m.a), 0, len(m.b)}}
	var found []block
	for len(todo) > 0 {
		s := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		x := m.longest(s.alo, s.ahi, s.blo, s.bhi)
		if x.n == 0 {
			continue
		}
		found = append(found, x)
		if s.alo < x.i && s.blo < x.j {
			todo = append(todo, span{s.alo, x.i, s.blo, x.j})
		}
		if x.i+x.n < s.ahi && x.j+x.n < s.bhi {
			todo = append(todo, span{x.i + x.n, s.ahi, x.j + x.n, s.bhi})
		}
	}
	ptrsort.Func(found, func(x, y *block) int {
		if c := cmp.Compare(x.i, y.i); c != 0 {
			return c
		}
		return cmp.Compare(x.j, y.j)
	})
	var blocks []block
	for _, x := range found {
		if k := len(blocks) - 1; k >= 0 && blocks[k].i+blocks[k].n == x.i && blocks[k].j+blocks[k].n == x.j {
			blocks[k].n += x.n
			continue
		}
		blocks = append(blocks, x)
	}
	m.blocks = append(blocks, block{i: len(m.a), j: len(m.b)})
	return m.blocks
}

// ops returns the steps that turn a into b.
func (m *matcher[T]) ops() []op {
	var ops []op
	i, j := 0, 0
	for _, x := range m.matchingBlocks() {
		var tag byte
		switch {
		case i < x.i && j < x.j:
			tag = opReplace
		case i < x.i:
			tag = opDelete
		case j < x.j:
			tag = opInsert
		}
		if tag != 0 {
			ops = append(ops, op{tag, i, x.i, j, x.j})
		}
		i, j = x.i+x.n, x.j+x.n
		if x.n > 0 {
			ops = append(ops, op{opEqual, x.i, i, x.j, j})
		}
	}
	return ops
}

// ratio returns how alike a and b are, from 0 to 1: twice the number of
// elements in the matching blocks, over the number of elements of both.
func (m *matcher[T]) ratio() float64 {
	n := 0
	for _, x := range m.matchingBlocks() {
		n += x.n
	}
	return score(n, len(m.a)+len(m.b))
}

// quickRatio returns a bound of ratio that is quick to find: it counts the
// elements that both hold, in any order.
func (m *matcher[T]) quickRatio() float64 {
	if m.count == nil {
		m.count = make(map[T]int)
		for _, e := range m.b {
			m.count[e]++
		}
	}
	left := make(map[T]int)
	n := 0
	for _, e := range m.a {
		k, ok := left[e]
		if !ok {
			k = m.count[e]
		}
		left[e] = k - 1
		if k > 0 {
			n++
		}
	}
	return score(n, len(m.a)+len(m.b))
}

// realQuickRatio returns a bound of ratio from the lengths alone.
func (m *matcher[T]) realQuickRatio() float64 {
	return score(min(len(m.a), len(m.b)), len(m.a)+len(m.b))
}

// score returns 2*n/total, or 1 when total is 0.
func score(n, total int) float64 {
	if total == 0 {
		return 1
	}
	return 2.0 * float64(n) / float64(total)
}
