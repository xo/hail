package regex

import "testing"

// reference is the matcher that the package had for back references before
// W253: it tries every way to match, and keeps no memory of what it tried.
// Its answers are those that the matcher of backref.go must give. left is
// the number of steps that it can still take, and an answer after them does
// not count.
type reference struct {
	flags    Flags
	prog     []inst
	ngroups  int
	backrefs bool
	left     int
}

// newReference returns the reference for re.
func newReference(re *Regexp) *reference {
	r := &reference{flags: re.flags, prog: re.prog, ngroups: re.ngroups}
	if re.back != nil {
		c := &compiler{}
		c.emit(re.back.root, re.flags)
		c.add(inst{op: iMatch})
		r.prog, r.backrefs = c.prog, true
	}
	return r
}

// find returns the leftmost longest match in t at pos or after it. ok is
// false when it took more than steps steps.
func (r *reference) find(t *text, pos, steps int) (m []int, ok bool) {
	r.left = steps
	nslots, loops := 2*(r.ngroups+1), 0
	for _, in := range r.prog {
		if in.op == iProgress || in.op == iCheck {
			loops = max(loops, in.n+1)
		}
	}
	slots := make([]int, nslots+loops)
	for start := pos; start <= len(t.runes); start++ {
		if start > 0 && r.flags&(Anchored|Line) != 0 {
			break
		}
		for i := range slots {
			slots[i] = -1
		}
		var v *visits
		if !r.backrefs {
			v = &visits{nprog: len(r.prog), base: start}
		}
		m := r.run(t, start, slots, nslots, v)
		if r.left < 0 {
			return nil, false
		}
		if m != nil {
			return m, true
		}
	}
	return nil, true
}

// run tries every way to match at start, and returns the longest match,
// with the first groups found for that length.
func (r *reference) run(t *text, start int, slots []int, nslots int, v *visits) []int {
	var best []int
	stack := []job{{pc: 0, pos: start}}
	for len(stack) > 0 {
		j := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if j.restore {
			slots[j.n] = j.pos
			continue
		}
		pc, pos := j.pc, j.pos
	thread:
		for {
			if r.left--; r.left < 0 {
				return nil
			}
			if v != nil && v.visit(pc, pos) {
				break
			}
			in := &r.prog[pc]
			switch in.op {
			case iChar:
				if pos >= len(t.runes) || !matchChar(in, t.runes[pos]) {
					break thread
				}
				pc, pos = pc+1, pos+1
			case iAny:
				// In UTF-8, a byte that is not UTF-8 is no character,
				// and only itself matches it.
				if pos >= len(t.runes) || t.runes[pos] >= invalidByte {
					break thread
				}
				pc, pos = pc+1, pos+1
			case iClass:
				if pos >= len(t.runes) || !in.class.match(t.runes[pos], in.icase, in.utf8) {
					break thread
				}
				pc, pos = pc+1, pos+1
			case iSplit:
				stack = append(stack, job{pc: in.y, pos: pos})
				pc = in.x
			case iJmp:
				pc = in.x
			case iSave, iProgress:
				n := in.n
				if in.op == iProgress {
					n += nslots
				}
				stack = append(stack, job{restore: true, n: n, pos: slots[n]})
				slots[n] = pos
				pc++
			case iCheck:
				if slots[nslots+in.n] == pos {
					break thread
				}
				pc++
			case iAssert:
				if !t.assert(in.assert, pos) {
					break thread
				}
				pc++
			case iBackref:
				s, e := slots[2*in.n], slots[2*in.n+1]
				if s < 0 || e < 0 {
					break thread
				}
				n := e - s
				if pos+n > len(t.runes) {
					break thread
				}
				for k := 0; k < n; k++ {
					a, b := t.runes[s+k], t.runes[pos+k]
					if a != b && !(r.flags&ICase != 0 && foldEqual(a, b)) {
						break thread
					}
				}
				pc, pos = pc+1, pos+n
			case iMatch:
				if best == nil || pos > best[1] {
					best = make([]int, nslots)
					copy(best, slots[:nslots])
					best[0], best[1] = start, pos
					if pos == len(t.runes) {
						return best
					}
				}
				break thread
			}
		}
	}
	return best
}

// depth says from where on the matcher of back references uses the table and
// the memory.
type depth int

const (
	// quick uses them after the first steps, as a search does.
	quick depth = iota
	// deep uses them from the first step.
	deep
	// small is deep with no table, and with the smallest memory, so that new
	// states take the place of old ones.
	small
)

// set gives sc the depth d.
func (d depth) set(sc *scan) {
	if sc.back == nil || d == quick {
		return
	}
	sc.back.quick = 0
	sc.back.b.prepare()
	sc.back.b.filter.most, sc.back.b.memo.most = maxTable, maxMemo
	if d == small {
		sc.back.b.filter.most, sc.back.b.memo.most = 0, 0
	}
}

// sameMatch compares the matcher of re with the reference in s, for each match in
// s, one after another. It returns false when the reference gave no answer.
func sameMatch(t *testing.T, re *Regexp, expr, s string, opt Options, deep depth) bool {
	t.Helper()
	txt := newText(s, re.flags&UTF8 != 0)
	txt.notBOL, txt.notEOL = opt.NotBOL, opt.NotEOL
	ref, sc := newReference(re), re.newScan(txt)
	deep.set(sc)
	if want, ok := ref.find(txt, 0, 1_000_000); ok {
		one := re.newScan(txt)
		deep.set(one)
		if got, err := one.matches(); err != nil || got != (want != nil) {
			t.Errorf("%q, flags %#x, in %q: a match %v, %v, want %v", expr, re.flags, s, got, err, want)
		}
	}
	for pos := 0; pos <= len(txt.runes); {
		want, ok := ref.find(txt, pos, 1_000_000)
		if !ok {
			return false
		}
		got, err := sc.find(pos, 0)
		if err != nil {
			t.Errorf("%q, flags %#x, in %q at %d: %v", expr, re.flags, s, pos, err)
			return true
		}
		if !equalInts(got, want) {
			t.Errorf("%q, flags %#x, in %q at %d, %+v, depth %d: got %v, want %v", expr, re.flags, s, pos, opt, deep, got, want)
			return true
		}
		if want != nil && lacks(re, s) {
			t.Errorf("%q, flags %#x, in %q: a match, and the text lacks %q", expr, re.flags, s, re.must)
		}
		if want == nil {
			break
		}
		pos = max(want[1], pos+1)
	}
	return true
}

// equalInts reports whether a and b hold the same numbers, and whether both
// are nil or neither is.
func equalInts(a, b []int) bool {
	if len(a) != len(b) || (a == nil) != (b == nil) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
