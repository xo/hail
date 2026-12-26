package regex

import "sync"

// The matcher of this file matches an expression with a back reference. It
// tries every way to match in the order of the package, longest repetition
// first, as the matcher of backtrack.go does. Three things keep it from the
// time that doubles with each character:
//
//   - A repetition of one character, such as .* or [a-z]+, is one
//     instruction. It takes one entry of the stack, and it skips the places
//     where the next instruction cannot match.
//   - The table of filter.go says from which places the rest of the
//     expression can match at all, when each back reference is replaced by
//     the expression of its group.
//   - The memory of memo.go holds the states that it tried, so that it tries
//     none twice.
//
// A search starts without the table and the memory, because most searches
// end before the table pays off.

// Limits of the matcher of back references. They count work and memory, and
// not time, so that a search gives the same answer on every computer.
const (
	// quickSteps and quickBase give the steps that a search takes before
	// it makes the table and the memory: quickSteps for each character of
	// the text, and quickBase more.
	quickSteps = 32
	quickBase  = 1024
	// quickMost is the most characters that count for quickSteps.
	quickMost = 1 << 24
	// maxStack is the most entries of the stack, of 16 bytes each.
	maxStack = 1 << 23
	// maxPlaces is the most characters of a text.
	maxPlaces = 1<<31 - 2
)

// backref is the compiled form of an expression with a back reference.
type backref struct {
	prog []inst
	// nslots is the number of slots for the groups, and loops the number
	// of slots after them for the loops.
	nslots, loops int
	icase         bool
	// anchored is true when a match can only start at the start of the
	// text.
	anchored bool

	// once makes filter and memo on the first search that needs them.
	once   sync.Once
	filter *filter
	memo   *memoPlan
	// root, flags and groups are the parsed expression, for once.
	root   *node
	flags  Flags
	groups []*node
}

// newBackref compiles the expression root, whose groups are groups.
func newBackref(root *node, flags Flags, groups []*node) *backref {
	c := &compiler{runs: true, tables: map[*charClass]*[128]bool{}}
	c.emit(root, flags)
	c.add(inst{op: iMatch})
	b := &backref{
		prog:   c.prog,
		nslots: 2 * len(groups),
		loops:  c.loops,
		icase:  flags&ICase != 0,
		root:   root,
		flags:  flags,
		groups: groups,
	}
	b.anchored = flags&(Anchored|Line) != 0
	for i := range b.prog {
		in := &b.prog[i]
		if in.op == iSave {
			continue
		}
		if in.op == iAssert && (in.assert == opBOL || in.assert == opBufStart) {
			b.anchored = true
		}
		break
	}
	for i := range b.prog {
		if b.prog[i].op == iRun {
			b.look(i)
		}
	}
	return b
}

// look finds what must follow the run at the instruction i, so that the run
// skips the places where that is not so.
func (b *backref) look(i int) {
	run := &b.prog[i]
	opened, closed := map[int]bool{}, map[int]bool{}
	for k := i + 1; ; k++ {
		in := &b.prog[k]
		switch in.op {
		case iSave:
			if in.n%2 == 0 {
				opened[in.n/2] = true
			} else {
				closed[in.n/2] = true
			}
			continue
		case iChar:
			if !in.icase {
				run.look, run.lookR = lookChar, in.r
			}
		case iBackref:
			switch {
			case opened[in.n]:
				// The group starts after the run.
			case closed[in.n]:
				run.look, run.n = lookClosing, in.n
			default:
				run.look, run.n = lookGroup, in.n
			}
		}
		return
	}
}

// prepare makes the filter and the plan of the memory.
func (b *backref) prepare() {
	b.once.Do(func() {
		b.filter = newFilter(b)
		b.memo = newMemoPlan(b)
	})
}

// The kinds of an entry of the stack.
const (
	// jobGo goes on at the instruction pc and the place pos.
	jobGo = iota
	// jobRestore puts the slot pc back to the value pos.
	jobRestore
	// jobRun goes on after the run at the instruction pc, at the places
	// from pos down to lo.
	jobRun
)

// backJob is an entry of the stack of a backMatcher.
type backJob struct {
	kind, pc, pos, lo int32
}

// backMatcher matches one expression in one text. It keeps what it learns
// for the next search in the same text.
type backMatcher struct {
	b      *backref
	t      *text
	slots  []int
	stack  []backJob
	budget *budget
	// any is true for a search that asks only whether there is a match.
	any bool
	// ends holds, for each run, the places from which it goes on to the same
	// end, so that no place is read twice from two starts.
	ends []runEnd
	// quick is the number of steps that are left before the matcher makes
	// the table and the memory. deep is true after that.
	quick int
	deep  bool
	// all says where any match can start or go on, and long where a match
	// longer than the best one can. table is the one in use, or nil.
	all, long, table *table
	memo             *memo
	// best is the longest match of the run, or nil, and bestAt the number
	// of steps that were left then.
	best   []int
	bestAt int
}

// runEnd says that a run with no limit from a place from from to to ends at to.
type runEnd struct {
	from, to int
}

// newBackMatcher returns a matcher of b in the text t.
func newBackMatcher(b *backref, t *text) *backMatcher {
	return &backMatcher{
		b:     b,
		t:     t,
		slots: make([]int, b.nslots+b.loops),
		quick: quickSteps*min(len(t.runes), quickMost) + quickBase,
	}
}

// step takes n steps from the budget, and reports whether they were left.
func (m *backMatcher) step(n int) bool {
	m.budget.left -= n
	return m.budget.left >= 0 || m.budget.more()
}

// runTo returns the end of the run at the instruction pc from the place pos,
// without its limit.
func (m *backMatcher) runTo(pc, pos int) int {
	if m.ends == nil {
		m.ends = make([]runEnd, len(m.b.prog))
	}
	end := &m.ends[pc]
	if end.from <= pos && pos < end.to {
		return end.to
	}
	in, runes := &m.b.prog[pc], m.t.runes
	q := pos
	for q < len(runes) && in.one(runes[q]) {
		q++
	}
	*end = runEnd{pos, q}
	m.step((q - pos) / 8)
	return q
}

// findAt returns the longest match that starts at start, or nil. The budget
// says whether it stopped before it knew.
func (m *backMatcher) findAt(start int, bud *budget) []int {
	m.budget = bud
	if len(m.t.runes) > maxPlaces {
		bud.left, bud.none = -1, false
		return nil
	}
	if !m.deep {
		if m.run(start) {
			return m.best
		}
		if bud.passed() {
			return nil
		}
		m.deepen()
	}
	// all grows down to start.
	if !m.fill(m.all, start) {
		return nil
	}
	m.table = m.all
	if m.table != nil && !m.table.can(0, start) {
		return nil
	}
	ok := m.run(start)
	if !ok || m.best != nil {
		// The memory holds states that lead to a match, or that are not
		// done. After a run without a match, each state in it leads to no
		// match, from any start.
		m.memo.forget()
	}
	if !ok {
		return nil
	}
	return m.best
}

// deepen makes the table and the memory.
func (m *backMatcher) deepen() {
	m.deep = true
	m.b.prepare()
	m.all = newTable(m.b.filter, len(m.t.runes), 0)
	m.memo = newMemo(m.b.memo)
}

// fill grows the table tab down to the place lo, and reports whether the
// budget had the steps for it.
func (m *backMatcher) fill(tab *table, lo int) bool {
	if tab == nil {
		return true
	}
	if !m.step(tab.cost(lo)) {
		return false
	}
	tab.fill(m.t, lo)
	return true
}

// can reports whether a match can go on at the instruction pc and the place
// pos, as far as the table knows.
func (m *backMatcher) can(pc, pos int) bool {
	return m.table == nil || m.table.can(pc, pos)
}

// push adds an entry to the stack, and reports whether there was room.
func (m *backMatcher) push(j backJob) bool {
	if len(m.stack) >= maxStack {
		m.budget.left, m.budget.none = -1, false
		return false
	}
	m.stack = append(m.stack, j)
	return true
}

// run tries every way to match at start, and leaves the longest match in
// m.best, with the first groups found for that length. It returns false when
// it stopped before it knew: at the end of the quick steps, or at the limit.
func (m *backMatcher) run(start int) bool {
	runes, prog, slots := m.t.runes, m.b.prog, m.slots
	for i := range slots {
		slots[i] = -1
	}
	m.best = nil
	m.stack = append(m.stack[:0], backJob{kind: jobGo, pos: int32(start)})
	for len(m.stack) > 0 {
		if m.best != nil && m.deep && !m.lengthen(start) {
			return false
		}
		j := m.stack[len(m.stack)-1]
		m.stack = m.stack[:len(m.stack)-1]
		pc, pos := int(j.pc), int(j.pos)
		switch j.kind {
		case jobRestore:
			slots[pc] = pos
			continue
		case jobRun:
			lo := int(j.lo)
			q := m.back(pc, pos, lo)
			if !m.step((pos - q) / 8) {
				return false
			}
			if q < lo {
				continue
			}
			if q > lo {
				m.stack = append(m.stack, backJob{jobRun, j.pc, int32(q - 1), j.lo})
			}
			pc, pos = pc+1, q
		default:
			if !m.can(pc, pos) {
				continue
			}
		}
	thread:
		for {
			if !m.step(1) {
				return false
			}
			if !m.deep {
				if m.quick--; m.quick < 0 {
					return false
				}
			} else if m.memo != nil && m.memo.plan.at[pc] != nil {
				if m.seen(pc, pos) {
					break
				}
			}
			in := &prog[pc]
			switch in.op {
			case iChar, iAny, iClass:
				if pos >= len(runes) || !in.one(runes[pos]) {
					break thread
				}
				pc, pos = pc+1, pos+1
			case iRun:
				q := pos
				if in.max >= 0 && in.max < 32 {
					for q < len(runes) && q < pos+in.max && in.one(runes[q]) {
						q++
					}
				} else {
					q = m.runTo(pc, pos)
					if in.max >= 0 {
						q = min(q, pos+in.max)
					}
				}
				if q >= pos+in.min && !m.push(backJob{jobRun, int32(pc), int32(q), int32(pos + in.min)}) {
					return false
				}
				break thread
			case iSplit:
				x, y := m.can(in.x, pos), m.can(in.y, pos)
				switch {
				case x && y:
					if !m.push(backJob{jobGo, int32(in.y), int32(pos), 0}) {
						return false
					}
					pc = in.x
				case x:
					pc = in.x
				case y:
					pc = in.y
				default:
					break thread
				}
			case iJmp:
				pc = in.x
			case iSave, iProgress:
				n := in.n
				if in.op == iProgress {
					n += m.b.nslots
				}
				if !m.push(backJob{jobRestore, int32(n), int32(slots[n]), 0}) {
					return false
				}
				slots[n] = pos
				pc++
			case iCheck:
				if slots[m.b.nslots+in.n] == pos {
					break thread
				}
				pc++
			case iAssert:
				if !m.t.assert(in.assert, pos) {
					break thread
				}
				pc++
			case iBackref:
				s, e := slots[2*in.n], slots[2*in.n+1]
				if s < 0 || e < 0 {
					break thread
				}
				n := e - s
				if pos+n > len(runes) || !m.can(pc+1, pos+n) {
					break thread
				}
				if !m.same(s, pos, n) {
					break thread
				}
				pc, pos = pc+1, pos+n
			case iMatch:
				if m.best == nil || pos > m.best[1] {
					m.best = append(m.best[:0], slots[:m.b.nslots]...)
					m.best[0], m.best[1] = start, pos
					m.bestAt = m.budget.left
					if pos == len(runes) || m.any {
						return true
					}
				}
				break thread
			}
		}
	}
	return true
}

// same reports whether the n characters at the places a and b are the same,
// or the same in another case with the flag ICase. Its steps follow the time
// of the comparison, which is short for a text of one byte a character.
func (m *backMatcher) same(a, b, n int) bool {
	if a == b {
		return true
	}
	if !m.b.icase {
		return m.equal(a, b, n)
	}
	x, y := m.t.runes[a:a+n], m.t.runes[b:b+n]
	k := 0
	for k < n && (x[k] == y[k] || foldEqual(x[k], y[k])) {
		k++
	}
	m.step(k / 2)
	return k == n
}

// equal reports whether the n characters at the places a and b are the same.
func (m *backMatcher) equal(a, b, n int) bool {
	if m.t.off == nil {
		// Most texts differ in the first character. After that, a part of
		// the text takes a small part of a step for each character.
		const size = 1024
		x, y := m.t.raw[a:a+n], m.t.raw[b:b+n]
		if n > 0 && x[0] != y[0] {
			return false
		}
		for ; len(x) > size; x, y = x[size:], y[size:] {
			m.step(size / 64)
			if x[:size] != y[:size] {
				return false
			}
		}
		m.step(len(x) / 64)
		return x == y
	}
	x, y := m.t.runes[a:a+n], m.t.runes[b:b+n]
	k := 0
	for k < n && x[k] == y[k] {
		k++
	}
	m.step(k / 8)
	return k == n
}

// lengthen changes the table to one that knows only of matches that are
// longer than the best one, when the search went on for as many steps since
// that match as the new table takes. It returns false at the limit.
func (m *backMatcher) lengthen(start int) bool {
	if m.all == nil || m.table == m.long && m.long.least > m.best[1] {
		return true
	}
	if m.bestAt-m.budget.left < m.all.costOf(len(m.t.runes)+1-start) {
		return true
	}
	next := newTable(m.b.filter, len(m.t.runes), m.best[1]+1)
	if m.long != nil {
		next.bits = m.long.bits[:0]
	}
	if !m.fill(next, start) {
		return false
	}
	m.long, m.table = next, next
	return true
}

// back returns the last place from pos down to lo where the instruction
// after the run at pc can match, or lo-1.
func (m *backMatcher) back(pc, pos, lo int) int {
	runes, in := m.t.runes, &m.b.prog[pc]
	switch in.look {
	case lookNone:
		for pos >= lo && !m.can(pc+1, pos) {
			pos--
		}
		return pos
	case lookChar:
		pos = min(pos, len(runes)-1)
		for {
			for pos >= lo && runes[pos] != in.lookR {
				pos--
			}
			if pos < lo || m.can(pc+1, pos) {
				return max(pos, lo-1)
			}
			pos--
		}
	}
	s, e := m.slots[2*in.n], m.slots[2*in.n+1]
	switch {
	case s < 0 || in.look == lookGroup && e < 0:
		return lo - 1
	case in.look == lookClosing:
		// The group ends where the run ends, and its text must fit after
		// that once more. An empty one matches at s.
		pos = min(pos, s+(len(runes)-s)/2)
		if lo <= s && m.can(pc+1, s) {
			if q := m.backTo(pc, pos, s+1, s); q > s {
				return q
			}
			return s
		}
		lo = max(lo, s+1)
	case e == s:
		for pos >= lo && !m.can(pc+1, pos) {
			pos--
		}
		return pos
	default:
		pos = min(pos, len(runes)-(e-s))
	}
	return m.backTo(pc, pos, lo, s)
}

// backTo returns the last place from pos down to lo that holds the character
// at the place s, and where the instruction after the run at pc can match, or
// a place below lo.
func (m *backMatcher) backTo(pc, pos, lo, s int) int {
	if pos < lo {
		return lo - 1
	}
	runes := m.t.runes
	first := runes[s]
	for {
		if m.b.icase {
			for pos >= lo && runes[pos] != first && !foldEqual(runes[pos], first) {
				pos--
			}
		} else {
			for pos >= lo && runes[pos] != first {
				pos--
			}
		}
		if pos < lo || m.can(pc+1, pos) {
			return pos
		}
		pos--
	}
}
