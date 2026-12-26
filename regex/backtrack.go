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

	// The instructions of a backref and of a filter only.
	iRun  // from min to max characters that one takes, the most first
	iStar // any number of characters that one takes
	iAll  // any character, and a byte that is not UTF-8
)

// The things that can follow an iRun.
const (
	lookNone    = iota // anything
	lookChar           // the character lookR
	lookGroup          // the text of group n
	lookClosing        // the text of group n, which ends where the run ends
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

	// single is the kind of the characters of an iRun, an iStar, or an
	// instruction for one character: iChar, iAny, iClass or iAll. min and
	// max are the counts of an iRun, with no limit for max -1. look says
	// what follows it.
	single   instOp
	min, max int
	look     int
	lookR    rune
	// ascii holds the answers of a class for ASCII, or is nil.
	ascii *[utf8.RuneSelf]bool
}

// one reports whether the instruction, which takes characters, takes r.
func (in *inst) one(r rune) bool {
	switch in.single {
	case iChar:
		return matchChar(in, r)
	case iAny:
		return r < invalidByte
	case iClass:
		if in.ascii != nil && r < utf8.RuneSelf {
			return in.ascii[r]
		}
		return in.class.match(r, in.icase, in.utf8)
	}
	return true
}

// compiler turns a parsed expression into a program.
type compiler struct {
	prog  []inst
	loops int

	// runs asks for iRun, as the matcher of back references takes it, and
	// for the answers of each class for ASCII, which tables holds.
	runs   bool
	tables map[*charClass]*[utf8.RuneSelf]bool

	// relax asks for a filter. groups holds the groups by their number.
	// at gets the index of each instruction that the same expression has
	// without relax. copying is the depth inside a copy of a group, and
	// copied counts the instructions of the copies.
	relax   bool
	groups  []*node
	at      []int32
	copying int
	copied  int
}

// add adds the instruction i and returns its index.
func (c *compiler) add(i inst) int {
	c.note()
	return c.put(i)
}

// note records in at that the next instruction stands for one of the
// program without relax.
func (c *compiler) note() {
	if c.relax && c.copying == 0 {
		c.at = append(c.at, int32(len(c.prog)))
	}
}

// put adds the instruction i, which stands for no instruction of its own.
func (c *compiler) put(i inst) int {
	if c.copying > 0 {
		c.copied++
	}
	c.prog = append(c.prog, i)
	return len(c.prog) - 1
}

// empty adds the instruction i, which takes no character. A filter leaves it
// out.
func (c *compiler) empty(i inst) {
	if c.relax {
		c.note()
		return
	}
	c.add(i)
}

// char returns the instruction for the expression n of one character, or
// false when n is another expression.
func (c *compiler) char(n *node, flags Flags) (inst, bool) {
	in := inst{icase: flags&ICase != 0, utf8: flags&UTF8 != 0}
	switch n.op {
	case opLit:
		in.op, in.r = iChar, n.r
	case opAny:
		in.op = iAny
	case opClass:
		in.op, in.class = iClass, n.class
		if c.runs {
			in.ascii = c.tables[n.class]
			if in.ascii == nil {
				in.ascii = new([utf8.RuneSelf]bool)
				for r := range in.ascii {
					in.ascii[r] = n.class.match(rune(r), in.icase, in.utf8)
				}
				c.tables[n.class] = in.ascii
			}
		}
	default:
		return inst{}, false
	}
	in.single = in.op
	return in, true
}

// run adds the program of a repetition of the character in, from low to high
// times, with no limit for high -1.
func (c *compiler) run(in inst, low, high int) {
	if !c.relax {
		in.op, in.min, in.max = iRun, low, high
		c.add(in)
		return
	}
	c.note()
	for range min(low, maxRunCopy) {
		c.put(in)
	}
	if high < 0 || high-low > maxRunCopy || low > maxRunCopy {
		in.op = iStar
		c.put(in)
		return
	}
	end := len(c.prog) + 2*(high-low)
	for range high - low {
		split := c.put(inst{op: iSplit, y: end})
		c.prog[split].x = split + 1
		c.put(in)
	}
}

// reference adds the program of a back reference to the group n. A filter
// gets a copy of the group, or any text when the copies grow too long.
func (c *compiler) reference(n int, flags Flags) {
	if !c.relax {
		c.add(inst{op: iBackref, n: n})
		return
	}
	c.note()
	if c.copied > maxFilterCopy {
		c.put(inst{op: iStar, single: iAll})
		return
	}
	c.copying++
	c.emit(c.groups[n].subs[0], flags)
	c.copying--
}

// emit adds the program of the expression n.
func (c *compiler) emit(n *node, flags Flags) {
	if len(c.prog) > maxProg {
		return
	}
	if in, ok := c.char(n, flags); ok {
		c.add(in)
		return
	}
	switch n.op {
	case opEmpty:
	case opGroup:
		c.empty(inst{op: iSave, n: 2 * n.n})
		c.emit(n.subs[0], flags)
		c.empty(inst{op: iSave, n: 2*n.n + 1})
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
		if c.runs && n.max != 0 {
			if in, ok := c.char(n.subs[0], flags); ok {
				c.run(in, n.min, n.max)
				return
			}
		}
		for i := 0; i < n.min; i++ {
			c.emit(n.subs[0], flags)
		}
		if n.max == -1 {
			slot := c.loops
			c.loops++
			top := c.add(inst{op: iSplit})
			c.prog[top].x = len(c.prog)
			c.empty(inst{op: iProgress, n: slot})
			c.emit(n.subs[0], flags)
			c.empty(inst{op: iCheck, n: slot})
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
		c.reference(n.n, flags)
	default:
		if c.copying > 0 {
			// The text of a group matches again without the assertions.
			return
		}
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

// visits records the pairs of an instruction and a place that a run of
// the backtracking matcher tried, so that it tries no pair twice. The
// record grows with the places that the run reaches, so that a short run
// in a long text takes little time.
type visits struct {
	nprog int
	// base is the place that the record starts at.
	base int
	bits []uint32
	// used is the number of words of bits that the run set.
	used int
}

// reset clears the record for a run at base or after it.
func (v *visits) reset(base int) {
	clear(v.bits[:v.used])
	v.used = 0
	v.base = base
}

// visit records the instruction pc at the place pos, and reports whether
// the run tried it before.
func (v *visits) visit(pc, pos int) bool {
	k := (pos-v.base)*v.nprog + pc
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
// with the first groups found for that length. The expression has no back
// reference, so it tries each instruction at each place once. With any, it
// returns the first match that it finds.
func (re *Regexp) run(t *text, start int, slots []int, nslots int, v *visits, any bool) []int {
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
			if v.visit(pc, pos) {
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
			case iMatch:
				if best == nil || pos > best[1] {
					best = make([]int, nslots)
					copy(best, slots[:nslots])
					best[0], best[1] = start, pos
					if pos == len(t.runes) || any {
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
