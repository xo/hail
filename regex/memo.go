package regex

// memoPlan says what the memory of a backref keeps for each instruction.
//
// Two states at the same instruction and place reach the same matches when
// they agree on what the rest of the expression can read: the groups of the
// back references that follow, and whether each loop around the instruction
// moved on since it started. So a state is these values and no more.
type memoPlan struct {
	// at holds the state of each instruction that more than one way leads
	// to, and nil for the others, which need no memory.
	at []*memoState
	// width is the number of values of an entry, and most the most values of
	// the memory.
	width, most int
}

// memoState says what a state holds at one instruction.
type memoState struct {
	// groups holds the groups whose text a back reference can read, and
	// open those that are open there, whose start counts.
	groups, open []int
	// loops holds the slots of the loops around the instruction.
	loops []int
}

const (
	// memoHead is the number of values at the start of an entry: the
	// generation, the instruction, the place and the loops.
	memoHead = 4
	// memoSteps is the number of steps that one look counts for.
	memoSteps = 16
	// maxMemo is the most values of 4 bytes in the memory. It is 32 MB.
	// After that, a new state takes the place of an old one, which costs
	// time and no answer.
	maxMemo = 1 << 23
	// maxProbes is the most entries that one look reads.
	maxProbes = 8
	// thinLooks is the number of looks after which the memory counts how many
	// found a state. When fewer than one in thinHits did, it holds only one
	// state in thinPart. The memory costs more time than it saves then.
	thinLooks = 1 << 12
	thinHits  = 32
	thinPart  = 16
	// maxShort is the most instructions of a short way.
	maxShort = 32
	// maxPlan is the largest plan, as the number of instructions times the
	// number of words for their slots.
	maxPlan = 1 << 22
	// maxLoops is the most loops around an instruction with a memory.
	maxLoops = 31
)

// newMemoPlan returns the plan of b, or nil when it would be too large.
func newMemoPlan(b *backref) *memoPlan {
	// Number the slots that something reads: the start and the end of each
	// group with a back reference, and each loop.
	number := map[int]int{}
	var read []int
	for _, in := range b.prog {
		if in.op == iBackref && number[2*in.n] == 0 {
			read = append(read, 2*in.n, 2*in.n+1)
			number[2*in.n], number[2*in.n+1] = len(read)-1, len(read)
		}
	}
	groups := len(read)
	for i := range b.loops {
		read = append(read, b.nslots+i)
		number[b.nslots+i] = len(read)
	}
	words := (len(read) + 63) / 64
	if words*len(b.prog) > maxPlan {
		return nil
	}
	// live holds, for each instruction, the slots that a way from it reads
	// before it writes them.
	live := make([]uint64, words*(len(b.prog)+1))
	row := func(pc int) []uint64 { return live[pc*words : (pc+1)*words] }
	set := make([]uint64, words)
	mark := func(slot int, on bool) {
		if k := number[slot] - 1; k >= 0 {
			if on {
				set[k>>6] |= 1 << (k & 63)
			} else {
				set[k>>6] &^= 1 << (k & 63)
			}
		}
	}
	for again := true; again; {
		again = false
		for pc := len(b.prog) - 1; pc >= 0; pc-- {
			in := &b.prog[pc]
			clear(set)
			switch in.op {
			case iMatch:
			case iJmp:
				copy(set, row(in.x))
			case iSplit:
				copy(set, row(in.x))
				for i, w := range row(in.y) {
					set[i] |= w
				}
			default:
				copy(set, row(pc+1))
			}
			switch in.op {
			case iSave:
				mark(in.n, false)
			case iProgress:
				mark(b.nslots+in.n, false)
			case iCheck:
				mark(b.nslots+in.n, true)
			case iBackref:
				mark(2*in.n, true)
				mark(2*in.n+1, true)
			}
			for i, w := range set {
				if row(pc)[i] != w {
					row(pc)[i] = w
					again = true
				}
			}
		}
	}
	plan := &memoPlan{at: make([]*memoState, len(b.prog)), most: maxMemo}
	for pc, many := range b.joins() {
		if !many || b.short(pc) {
			continue
		}
		st := &memoState{}
		for k, slot := range read {
			on := hasBit(row(pc), k)
			switch {
			case k >= groups:
				if on {
					st.loops = append(st.loops, slot)
				}
			case k%2 == 1:
			case on && hasBit(row(pc), k+1):
				st.groups = append(st.groups, slot/2)
			case on:
				st.open = append(st.open, slot/2)
			}
		}
		if len(st.loops) > maxLoops {
			continue
		}
		plan.at[pc] = st
		plan.width = max(plan.width, memoHead+2*len(st.groups)+len(st.open))
	}
	return plan
}

// short reports whether only one way leads on from the instruction pc, to the
// end of the expression. The search then takes less time to try a state again
// than to look for it.
func (b *backref) short(pc int) bool {
	for range maxShort {
		switch in := &b.prog[pc]; in.op {
		case iMatch:
			return true
		case iSplit, iRun:
			return false
		case iJmp:
			pc = in.x
		default:
			pc++
		}
	}
	return false
}

// joins reports for each instruction whether more than one way leads to the
// same place there: after a jump from elsewhere, a run or a back reference.
func (b *backref) joins() []bool {
	many := make([]bool, len(b.prog))
	from := make([]int, len(b.prog)+1)
	from[0]++
	for pc, in := range b.prog {
		switch in.op {
		case iJmp:
			from[in.x]++
		case iSplit:
			from[in.x]++
			from[in.y]++
		case iMatch:
		default:
			from[pc+1]++
			if in.op == iRun || in.op == iBackref {
				from[pc+1]++
			}
		}
	}
	for pc := range many {
		op := b.prog[pc].op
		many[pc] = from[pc] > 1 && op != iMatch && op != iJmp
	}
	return many
}

// memo is the memory of a search: a table of the states that it tried. Two
// states have the same hash more often than not only when they are equal, and
// the memory compares them in full, so that the hash decides no answer.
type memo struct {
	plan *memoPlan
	// tab holds entries of plan.width values each. The first value of an
	// entry is its generation, and an entry of another generation than gen
	// is free.
	tab []int32
	gen int32
	// mask is the number of entries less one, and used the number of those
	// that hold a state.
	mask, used int
	key        []int32
	// looks and hits count the looks and those that found a state. thin is
	// true while few of them do, and then the memory holds only one state in
	// thinPart, which its hash picks.
	looks, hits int
	thin        bool
}

// newMemo returns an empty memory for plan, or nil when plan is nil.
func newMemo(plan *memoPlan) *memo {
	if plan == nil {
		return nil
	}
	const entries = 1 << 8
	return &memo{
		plan: plan,
		tab:  make([]int32, entries*max(plan.width, memoHead)),
		gen:  1,
		mask: entries - 1,
		key:  make([]int32, max(plan.width, memoHead)),
	}
}

// forget removes every state.
func (o *memo) forget() {
	if o == nil {
		return
	}
	o.used = 0
	if o.gen++; o.gen < 0 {
		clear(o.tab)
		o.gen = 1
	}
}

// seen records the state at the instruction pc and the place pos, and
// reports whether the search was in it before.
func (m *backMatcher) seen(pc, pos int) bool {
	o := m.memo
	st := o.plan.at[pc]
	key := o.key
	clear(key)
	key[0], key[1], key[2] = o.gen, int32(pc), int32(pos)
	for i, slot := range st.loops {
		if m.slots[slot] == pos {
			key[3] |= 1 << i
		}
	}
	k := memoHead
	for _, g := range st.groups {
		s, e := m.slots[2*g], m.slots[2*g+1]
		if s < 0 || e < 0 {
			// No back reference can match a group with no text.
			key[k], key[k+1] = -1, -1
		} else if e > s {
			key[k], key[k+1] = int32(s), int32(e-s)
		}
		k += 2
	}
	for _, g := range st.open {
		key[k] = int32(m.slots[2*g])
		k++
	}
	hash := m.hash(key)
	if o.thin && hash%thinPart != 0 {
		return false
	}
	m.step(memoSteps)
	if o.looks++; o.looks == thinLooks {
		o.thin = o.hits < thinLooks/thinHits
		o.looks, o.hits = 0, 0
	}
	home := int(hash/thinPart) & o.mask
	for i := range maxProbes {
		e := (home + i) & o.mask
		entry := o.tab[e*len(key) : (e+1)*len(key)]
		if entry[0] != o.gen {
			copy(entry, key)
			o.used++
			if o.used > o.mask/4*3 {
				m.grow()
			}
			return false
		}
		if entry[1] == key[1] && entry[2] == key[2] && entry[3] == key[3] && m.sameGroups(st, entry, key) {
			o.hits++
			return true
		}
	}
	copy(o.tab[home*len(key):], key)
	return false
}

// hash returns the hash of an entry. It takes a part of the text of a group
// only. Groups with the same text in other places are the same state.
func (m *backMatcher) hash(entry []int32) uint32 {
	runes := m.t.runes
	st := m.memo.plan.at[entry[1]]
	h := mix(uint64(entry[1])<<32|uint64(entry[2]), uint64(entry[3]))
	k := memoHead
	for range st.groups {
		if s, n := entry[k], entry[k+1]; n > 0 {
			h = mix(h, uint64(runes[s])<<32|uint64(runes[s+n-1]))
			h = mix(h, uint64(runes[s+n/2])<<32|uint64(runes[s+n/3]))
		}
		h = mix(h, uint64(uint32(entry[k+1])))
		k += 2
	}
	for range st.open {
		h = mix(h, uint64(uint32(entry[k])))
		k++
	}
	return uint32(h >> 32)
}

// grow doubles the memory, up to the most that the plan allows.
func (m *backMatcher) grow() {
	o, width := m.memo, len(m.memo.key)
	if 2*len(o.tab) > o.plan.most {
		return
	}
	old := o.tab
	o.tab = make([]int32, 2*len(old))
	o.mask = 2*o.mask + 1
	for ; len(old) > 0; old = old[width:] {
		entry := old[:width]
		if entry[0] != o.gen {
			continue
		}
		home := int(m.hash(entry)/thinPart) & o.mask
		// An entry that finds no free place in its probes goes. The
		// search then tries that state again.
		for i := range maxProbes {
			to := o.tab[(home+i)&o.mask*width:][:width]
			if to[0] != o.gen {
				copy(to, entry)
				break
			}
		}
	}
}

// sameGroups reports whether the entries a and b, for the state st, hold the
// same text for each group, and the same start for each open one.
func (m *backMatcher) sameGroups(st *memoState, a, b []int32) bool {
	k := memoHead
	for range st.groups {
		if a[k+1] != b[k+1] {
			return false
		}
		if a[k] != b[k] && !m.equal(int(a[k]), int(b[k]), int(a[k+1])) {
			return false
		}
		k += 2
	}
	for range st.open {
		if a[k] != b[k] {
			return false
		}
		k++
	}
	return true
}

// mix returns the hash h with the value v in it.
func mix(h, v uint64) uint64 {
	h = (h ^ v) * 0x9e3779b97f4a7c15
	return h ^ h>>29
}
