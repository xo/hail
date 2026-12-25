package regex

import (
	"unicode"
	"unicode/utf8"
)

// instOp is the kind of an instruction of the backtracking matcher.
type instOp int

// The kinds of instructions.
const (
	iChar     instOp = iota // the character r
	iAny                    // any character
	iClass                  // a character of class
	iSplit                  // go on at x, and later at y
	iJmp                    // go on at x
	iSave                   // record the place in slot n
	iAssert                 // the zero-width test assert
	iBackref                // the text of group n
	iProgress               // record the place in progress slot n
	iCheck                  // fail when the place is the one in progress slot n
	iMatch                  // the end of a match
)

// inst is an instruction of the backtracking matcher.
type inst struct {
	op     instOp
	r      rune
	class  *charClass
	x, y   int
	n      int
	assert op
	icase  bool
	utf8   bool
}

// compiler turns a parsed expression into a program.
type compiler struct {
	prog  []inst
	loops int
}

// add adds the instruction i and returns its index.
func (c *compiler) add(i inst) int {
	c.prog = append(c.prog, i)
	return len(c.prog) - 1
}

// emit adds the program of the expression n.
func (c *compiler) emit(n *node, flags Flags) {
	if len(c.prog) > maxProg {
		return
	}
	icase, isUTF8 := flags&ICase != 0, flags&UTF8 != 0
	switch n.op {
	case opEmpty:
	case opLit:
		c.add(inst{op: iChar, r: n.r, icase: icase, utf8: isUTF8})
	case opAny:
		c.add(inst{op: iAny})
	case opClass:
		c.add(inst{op: iClass, class: n.class, icase: icase, utf8: isUTF8})
	case opGroup:
		c.add(inst{op: iSave, n: 2 * n.n})
		c.emit(n.subs[0], flags)
		c.add(inst{op: iSave, n: 2*n.n + 1})
	case opConcat:
		for _, s := range n.subs {
			c.emit(s, flags)
		}
	case opAlt:
		var jumps []int
		for i, s := range n.subs {
			if i < len(n.subs)-1 {
				split := c.add(inst{op: iSplit})
				c.prog[split].x = len(c.prog)
				c.emit(s, flags)
				jumps = append(jumps, c.add(inst{op: iJmp}))
				c.prog[split].y = len(c.prog)
				continue
			}
			c.emit(s, flags)
		}
		for _, j := range jumps {
			c.prog[j].x = len(c.prog)
		}
	case opRepeat:
		for i := 0; i < n.min; i++ {
			c.emit(n.subs[0], flags)
		}
		if n.max == -1 {
			slot := c.loops
			c.loops++
			top := c.add(inst{op: iSplit})
			c.prog[top].x = len(c.prog)
			c.add(inst{op: iProgress, n: slot})
			c.emit(n.subs[0], flags)
			c.add(inst{op: iCheck, n: slot})
			c.add(inst{op: iJmp, x: top})
			c.prog[top].y = len(c.prog)
			return
		}
		var splits []int
		for i := n.min; i < n.max; i++ {
			split := c.add(inst{op: iSplit})
			c.prog[split].x = len(c.prog)
			splits = append(splits, split)
			c.emit(n.subs[0], flags)
		}
		for _, s := range splits {
			c.prog[s].y = len(c.prog)
		}
	case opBackref:
		c.add(inst{op: iBackref, n: n.n})
	default:
		o := n.op
		if flags&NewlineAnchor != 0 {
			switch o {
			case opBOL:
				o = opLineStart
			case opEOL:
				o = opLineEnd
			}
		}
		c.add(inst{op: iAssert, assert: o})
	}
}

// job is an entry of the stack of the backtracking matcher: go on at pc
// and pos, or, when restore is true, put back slot n to the value pos.
type job struct {
	pc, pos int
	restore bool
	n       int
}

// maxSteps bounds the work with back references, which can take time that
// grows without bound. Search takes at most this many steps, unless its
// options say otherwise. Any other search takes them at each start of a
// match, and goes on to the next start with what it found.
const maxSteps = 50_000_000

// search finds the leftmost longest match in t at pos or after it, and
// returns the match and the groups as indices of characters. It returns nil
// when it passes the limit of b for the whole search.
func (re *Regexp) search(t *text, pos int, b *budget) []int {
	nslots := 2 * (re.ngroups + 1)
	loops := 0
	for _, in := range re.prog {
		if (in.op == iProgress || in.op == iCheck) && in.n+1 > loops {
			loops = in.n + 1
		}
	}
	var v *visits
	if !re.backrefs {
		v = &visits{nprog: len(re.prog)}
	}
	slots := make([]int, nslots+loops)
	for start := pos; start <= len(t.runes); start++ {
		if start > 0 && re.flags&(Anchored|Line) != 0 {
			// The expression matches only at the start of the text.
			break
		}
		for i := range slots {
			slots[i] = -1
		}
		v.reset()
		if !b.whole {
			b.left = maxSteps
		}
		best := re.run(t, start, slots, nslots, v, b)
		if b.whole && b.passed {
			return nil
		}
		if best != nil {
			return best
		}
	}
	return nil
}

// visits records the pairs of an instruction and a place that a run of
// the backtracking matcher tried, so that it tries no pair twice. The
// record grows with the places that the run reaches, so that a short run
// in a long text takes little time.
type visits struct {
	nprog int
	bits  []uint32
	// used is the number of words of bits that the run set.
	used int
}

// reset clears the record for a run at another start.
func (v *visits) reset() {
	if v != nil {
		clear(v.bits[:v.used])
		v.used = 0
	}
}

// visit records the instruction pc at the place pos, counted from the
// start of the run, and reports whether the run tried it before.
func (v *visits) visit(pc, pos int) bool {
	k := pos*v.nprog + pc
	w := k / 32
	if w >= len(v.bits) {
		v.bits = append(v.bits, make([]uint32, max(w+1-len(v.bits), len(v.bits)))...)
	}
	if w >= v.used {
		v.used = w + 1
	}
	if v.bits[w]&(1<<(k%32)) != 0 {
		return true
	}
	v.bits[w] |= 1 << (k % 32)
	return false
}

// run tries every way to match at start, and returns the longest match,
// with the first groups found for that length. It stops when b is used up,
// with the longest match so far.
func (re *Regexp) run(t *text, start int, slots []int, nslots int, v *visits, b *budget) []int {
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
			if !b.none {
				if b.left <= 0 {
					b.passed = true
					return best
				}
				b.left--
			}
			if v != nil && v.visit(pc, pos-start) {
				break
			}
			in := &re.prog[pc]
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
				if b.whole {
					// The text of a group can be long, so each
					// character of it is a step.
					b.left -= n
				}
				for k := 0; k < n; k++ {
					a, b := t.runes[s+k], t.runes[pos+k]
					if a != b && !(re.flags&ICase != 0 && foldEqual(a, b)) {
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

// assert reports whether the zero-width test o holds at pos.
func (t *text) assert(o op, pos int) bool {
	before, after := t.wordAt(pos-1), t.wordAt(pos)
	switch o {
	case opBufStart:
		return pos == 0
	case opBufEnd:
		return pos == len(t.runes)
	case opBOL:
		return pos == 0 && !t.notBOL
	case opEOL:
		return pos == len(t.runes) && !t.notEOL
	case opLineStart:
		return pos == 0 && !t.notBOL || pos > 0 && t.runes[pos-1] == '\n'
	case opLineEnd:
		return pos == len(t.runes) && !t.notEOL || pos < len(t.runes) && t.runes[pos] == '\n'
	case opWordB:
		return before != after
	case opNotWordB:
		return before == after
	case opWordStart:
		return !before && after
	case opWordEnd:
		return before && !after
	case opNotWordBefore:
		return !before
	case opNotWordAfter:
		return !after
	}
	return false
}

// matchChar reports whether the instruction in, a character, matches r.
func matchChar(in *inst, r rune) bool {
	return r == in.r || in.icase && foldEqual(r, in.r)
}

// foldEqual reports whether a and b are the same letter in another case.
func foldEqual(a, b rune) bool {
	if a >= invalidByte || b >= invalidByte {
		return false
	}
	for f := unicode.SimpleFold(a); f != a; f = unicode.SimpleFold(f) {
		if f == b {
			return true
		}
	}
	return false
}

// match reports whether the class cc matches r.
func (cc *charClass) match(r rune, icase, isUTF8 bool) bool {
	if r >= invalidByte {
		return false
	}
	in := cc.contains(r, isUTF8)
	if !in && icase {
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			if cc.contains(f, isUTF8) {
				in = true
				break
			}
		}
	}
	return in != cc.negate
}

// contains reports whether r is in the set of cc, before negation.
func (cc *charClass) contains(r rune, isUTF8 bool) bool {
	for i := 0; i < len(cc.ranges); i += 2 {
		if r >= cc.ranges[i] && r <= cc.ranges[i+1] {
			return true
		}
	}
	for _, name := range cc.names {
		if inClass(name, r, isUTF8) {
			return true
		}
	}
	return false
}

// inClass reports whether r is in the class of POSIX name. Outside UTF-8,
// and for ASCII, the classes are those of the C locale.
func inClass(name string, r rune, isUTF8 bool) bool {
	if r >= invalidByte {
		return false
	}
	if r < utf8.RuneSelf || !isUTF8 {
		if r >= utf8.RuneSelf {
			return false
		}
		c := byte(r)
		switch name {
		case "alnum":
			return isAlpha(c) || isDigit(c)
		case "alpha":
			return isAlpha(c)
		case "blank":
			return c == ' ' || c == '\t'
		case "cntrl":
			return c < 0x20 || c == 0x7f
		case "digit":
			return isDigit(c)
		case "graph":
			return c > 0x20 && c < 0x7f
		case "lower":
			return c >= 'a' && c <= 'z'
		case "print":
			return c >= 0x20 && c < 0x7f
		case "punct":
			return c > 0x20 && c < 0x7f && !isAlpha(c) && !isDigit(c)
		case "space":
			return c == ' ' || c >= '\t' && c <= '\r'
		case "upper":
			return c >= 'A' && c <= 'Z'
		case "xdigit":
			return isDigit(c) || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
		}
		return false
	}
	switch name {
	case "alnum":
		return unicode.IsLetter(r) || unicode.Is(unicode.Nl, r) || unicode.Is(unicode.Nd, r)
	case "alpha":
		return unicode.IsLetter(r) || unicode.Is(unicode.Nl, r)
	case "blank":
		return r == 0x1680 || r >= 0x2000 && r <= 0x2006 || r >= 0x2008 && r <= 0x200a || r == 0x205f || r == 0x3000
	case "cntrl":
		return unicode.Is(unicode.Cc, r) || r == 0x2028 || r == 0x2029
	case "graph":
		return unicode.IsLetter(r) || unicode.IsMark(r) || unicode.IsNumber(r) || unicode.IsPunct(r) || unicode.IsSymbol(r)
	case "lower":
		return unicode.IsLower(r)
	case "print":
		return unicode.IsLetter(r) || unicode.IsMark(r) || unicode.IsNumber(r) || unicode.IsPunct(r) || unicode.IsSymbol(r) || unicode.Is(unicode.Zs, r)
	case "punct":
		return unicode.IsMark(r) || unicode.Is(unicode.Nl, r) || unicode.Is(unicode.No, r) || unicode.IsPunct(r) || unicode.IsSymbol(r)
	case "space":
		return r == 0x85 || r == 0x1680 || r >= 0x2000 && r <= 0x2006 || r >= 0x2008 && r <= 0x200a || r == 0x2028 || r == 0x2029 || r == 0x205f || r == 0x3000
	case "upper":
		return unicode.IsUpper(r)
	}
	return false
}

// isAlpha reports whether c is an ASCII letter.
func isAlpha(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// isDigit reports whether c is an ASCII digit.
func isDigit(c byte) bool {
	return c >= '0' && c <= '9'
}
