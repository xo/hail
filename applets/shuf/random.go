package shuf

import (
	"errors"
	"io"
	"io/fs"
	"math"
)

// errEOF is the error of a random source that ends too soon.
var errEOF = errors.New("end of file")

// source gives random numbers from a stream of random bytes, as the
// reference reads its --random-source. It keeps the randomness that a
// number leaves unused for the next number.
type source struct {
	r io.ByteReader
	// num is a random number in [0, max].
	num, max uint64
}

// below returns a random number in [0, limit].
func (s *source) below(limit uint64) (uint64, error) {
	for {
		for s.max < limit {
			b, err := s.r.ReadByte()
			if err != nil {
				if err == io.EOF {
					return 0, errEOF
				}
				return 0, &fs.PathError{Op: "random", Err: err}
			}
			s.num = s.num<<8 | uint64(b)
			s.max = s.max<<8 | 0xff
		}
		if s.max == limit {
			v := s.num
			s.num, s.max = 0, 0
			return v, nil
		}
		choices := limit + 1
		// rem is (max+1) mod choices, without an overflow of max+1
		rem := (s.max%choices + 1) % choices
		if s.num <= s.max-rem {
			v := s.num % choices
			s.num /= choices
			s.max = (s.max - rem) / choices
			return v, nil
		}
		// num is in the uneven part at the top: keep what is left of it
		s.num -= s.max - rem + 1
		s.max = rem - 1
	}
}

// perm gives the first k items of a random permutation of [0, n), one at a
// time. When n is at most 1<<24 and k is a large part of n, it holds
// every item in items. Otherwise it keeps only the items that moved, in
// moved. Both ways draw the same numbers and give the same items.
type perm struct {
	src   *source
	n     uint64
	i     uint64
	items []uint32
	moved map[uint64]uint64
}

// get returns the item at i.
func (p *perm) get(i uint64) uint64 {
	if v, ok := p.moved[i]; ok {
		return v
	}
	return i
}

// next returns the next item of the permutation.
func (p *perm) next() (uint64, error) {
	j, err := p.src.below(p.n - 1 - p.i)
	if err != nil {
		return 0, err
	}
	j += p.i
	if p.items != nil {
		w := p.items[j]
		p.items[j] = p.items[p.i]
		p.i++
		return uint64(w), nil
	}
	v, w := p.get(p.i), p.get(j)
	if j != p.i {
		p.moved[j] = v
	}
	delete(p.moved, p.i)
	p.i++
	return w, nil
}

// newPerm returns a permutation of [0, n), of which k items are taken.
func newPerm(src *source, n, k uint64) *perm {
	p := &perm{src: src, n: n}
	if n <= 1<<24 && n/4 <= k {
		p.items = make([]uint32, n)
		for i := range p.items {
			p.items[i] = uint32(i)
		}
		return p
	}
	p.moved = make(map[uint64]uint64)
	return p
}

// unlimited is a count of lines not given.
const unlimited = uint64(math.MaxUint64)
