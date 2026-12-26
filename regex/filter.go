package regex

// filter is an expression with no back reference that matches wherever the
// expression of a backref matches, and at more places. It holds a copy of
// the expression of the group in place of each back reference, because the
// text of a group matches its expression again when the assertions in it are
// left out.
type filter struct {
	prog []inst
	// at holds, for each instruction of the backref, the one here that
	// stands for it.
	at []int32
	// back holds the jumps back of the loops.
	back []int
	// words is the number of words of 64 bits for one place of a table, and
	// most the most words of a table.
	words, most int
}

const (
	// maxFilterCopy is the most instructions that the copies of groups
	// add to a filter. After that, a back reference stands for any text.
	maxFilterCopy = 4096
	// maxRunCopy is the longest part of a run with a count, such as
	// x{3,9}, that a filter counts. A longer one repeats without a count.
	maxRunCopy = 16
	// maxTable is the largest table, in words of 64 bits. It is 32 MB.
	maxTable = 1 << 22
)

// newFilter returns the filter of b.
func newFilter(b *backref) *filter {
	c := &compiler{runs: true, relax: true, groups: b.groups, tables: map[*charClass]*[128]bool{}}
	c.emit(b.root, b.flags)
	c.add(inst{op: iMatch})
	f := &filter{prog: c.prog, at: c.at, words: (len(c.prog) + 63) / 64, most: maxTable}
	for pc := range f.prog {
		if in := &f.prog[pc]; in.op == iJmp && in.x < pc {
			f.back = append(f.back, pc)
		}
	}
	return f
}

// table says from which instructions and places a filter reaches a match
// that ends at the place least or after it. It holds the places from lo to
// the end of the text, the last one first, and grows down.
type table struct {
	f     *filter
	n     int
	least int
	lo    int
	bits  []uint64
}

// newTable returns an empty table of f for a text of n characters, or nil
// when it would be too large.
func newTable(f *filter, n, least int) *table {
	if n+1 > f.most/f.words {
		return nil
	}
	return &table{f: f, n: n, least: least, lo: n + 1}
}

// costOf returns the steps that rows places of the table take.
func (tab *table) costOf(rows int) int {
	return rows * (len(tab.f.prog)/4 + 1)
}

// cost returns the steps that fill takes to grow the table to the place lo.
func (tab *table) cost(lo int) int {
	return tab.costOf(max(tab.lo-lo, 0))
}

// can reports whether the instruction pc of the backref reaches a match from
// the place pos.
func (tab *table) can(pc, pos int) bool {
	k := int(tab.f.at[pc])
	return tab.bits[(tab.n-pos)*tab.f.words+k>>6]&(1<<(k&63)) != 0
}

// fill grows the table down to the place lo in the text t. It goes from the
// end of the text to its start, and at each place from the last instruction
// to the first, so that the answers that one needs are there. Only the jump
// back of a loop needs the place once more.
func (tab *table) fill(t *text, lo int) {
	prog, words := tab.f.prog, tab.f.words
	for pos := tab.lo - 1; pos >= lo; pos-- {
		at := len(tab.bits)
		for range words {
			tab.bits = append(tab.bits, 0)
		}
		cur := tab.bits[at:]
		var next []uint64
		r := rune(-1)
		if pos < tab.n {
			next, r = tab.bits[at-words:at], t.runes[pos]
		}
		for again := true; again; {
			again = false
			for pc := len(prog) - 1; pc >= 0; pc-- {
				in := &prog[pc]
				var ok bool
				switch in.op {
				case iChar, iAny, iClass:
					ok = next != nil && hasBit(next, pc+1) && in.one(r)
				case iStar:
					ok = hasBit(cur, pc+1) || next != nil && hasBit(next, pc) && in.one(r)
				case iSplit:
					ok = hasBit(cur, in.x) || hasBit(cur, in.y)
				case iJmp:
					ok = hasBit(cur, in.x)
				case iAssert:
					ok = hasBit(cur, pc+1) && t.assert(in.assert, pos)
				case iMatch:
					ok = pos >= tab.least
				}
				if ok {
					cur[pc>>6] |= 1 << (pc & 63)
				}
			}
			for _, pc := range tab.f.back {
				again = again || hasBit(cur, prog[pc].x) && !hasBit(cur, pc)
			}
		}
	}
	tab.lo = min(tab.lo, lo)
}

// hasBit reports whether the bit k of the words w is set.
func hasBit(w []uint64, k int) bool {
	return w[k>>6]&(1<<(k&63)) != 0
}
