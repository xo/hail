package sort

import (
	"bytes"
	"slices"
)

// lineKey is a line, where each of its keys starts and ends, the number of
// each key of -g, and the prefix of its first key. A check of -c and a
// merge find them once for each line, as sortBatch does, and not in each
// comparison.
type lineKey struct {
	line   []byte
	spans  []int
	floats []floatKey
	p1, p2 uint64
}

// keyer finds the keys of lines and compares them, for the options of a
// sorter.
type keyer struct {
	s *sorter
	// plain is true when the only key is the whole line, compared as
	// bytes. sign is -1 when that key is reversed, and 1 otherwise.
	plain bool
	sign  int
	// pfx gives the prefix of the first key, or is nil.
	pfx func([]byte) (uint64, uint64)
	// first is the first key, and general is true when a key of -g
	// needs its number.
	first   *key
	general bool
}

// newKeyer returns the keyer of the sorter s.
func (s *sorter) newKeyer() *keyer {
	keys := s.o.keys
	k := &keyer{s: s, sign: 1, first: keys[0]}
	if keys[0].reverse {
		k.sign = -1
	}
	if len(keys) == 1 && keys[0].wholeLine() {
		plain := *keys[0]
		plain.reverse = false
		k.plain = !plain.hasOptions()
	}
	if !k.plain {
		k.pfx = s.prefixer(keys[0])
		k.general = slices.ContainsFunc(keys, func(k *key) bool { return k.general && !k.random })
	}
	return k
}

// set makes lk hold a copy of line and its keys.
func (k *keyer) set(lk *lineKey, line []byte) {
	lk.line = append(lk.line[:0], line...)
	if k.plain {
		return
	}
	line = lk.line
	tab := k.s.o.tab
	lk.spans = lk.spans[:0]
	lk.floats = lk.floats[:0]
	for _, ky := range k.s.o.keys {
		begin, end := ky.begin(line, tab), ky.end(line, tab)
		end = max(begin, end)
		lk.spans = append(lk.spans, begin, end)
		if k.general {
			var f floatKey
			if ky.general && !ky.random {
				f.class, f.v = float(line[begin:end])
			}
			lk.floats = append(lk.floats, f)
		}
	}
	if k.pfx != nil {
		lk.p1, lk.p2 = k.pfx(line[lk.spans[0]:lk.spans[1]])
	}
}

// compare compares the lines of a and b as comparer.compare does.
func (k *keyer) compare(a, b *lineKey) int {
	if k.plain {
		return k.sign * bytes.Compare(a.line, b.line)
	}
	if k.pfx != nil {
		switch {
		case a.p1 < b.p1:
			return -k.sign
		case a.p1 > b.p1:
			return k.sign
		case a.p2 < b.p2:
			return -k.sign
		case a.p2 > b.p2:
			return k.sign
		}
	}
	var fa, fb []floatKey
	if k.general {
		fa, fb = a.floats, b.floats
	}
	return k.s.cmp.compareSpans(a.line, a.spans, fa, b.line, b.spans, fb)
}
