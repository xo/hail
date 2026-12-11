package regex

import (
	"strings"
	"unicode/utf8"
)

// op is the kind of a node of a parsed expression.
type op int

// The kinds of nodes.
const (
	opEmpty         op = iota // matches the empty string
	opLit                     // the character r
	opAny                     // any character
	opClass                   // a bracket expression
	opBOL                     // ^
	opEOL                     // $
	opBufStart                // \`
	opBufEnd                  // \'
	opWordB                   // \b
	opNotWordB                // \B
	opWordStart               // \<
	opWordEnd                 // \>
	opNotWordBefore           // no word character before, for Word
	opNotWordAfter            // no word character after, for Word
	opGroup                   // a subexpression, numbered n
	opConcat                  // subs in order
	opAlt                     // one of subs
	opRepeat                  // subs[0], from min to max times, with no limit for max -1
	opBackref                 // the text of group n
	opLineStart               // ^ with NewlineAnchor: the start, or after a newline
	opLineEnd                 // $ with NewlineAnchor: the end, or before a newline
)

// node is a node of a parsed expression.
type node struct {
	op       op
	r        rune
	class    *charClass
	subs     []*node
	min, max int
	n        int
}

// charClass is a bracket expression.
type charClass struct {
	negate bool
	// ranges holds pairs of the first and last character of each range.
	ranges []rune
	// names holds the names of the classes, such as "alpha".
	names []string
}

// validClass reports whether name names a class of POSIX.
func validClass(name string) bool {
	switch name {
	case "alnum", "alpha", "blank", "cntrl", "digit", "graph", "lower", "print", "punct", "space", "upper", "xdigit":
		return true
	}
	return false
}

// dupMax is RE_DUP_MAX of glibc, the largest count of an interval.
const dupMax = 0x7fff

// parser reads one expression.
type parser struct {
	src      string
	i        int
	flags    Flags
	ngroups  int
	closed   []bool
	warnings []string
	backrefs bool
}

// parse parses the expression src.
func parse(src string, flags Flags) (*node, *parser, error) {
	p := &parser{src: src, flags: flags, closed: []bool{true}}
	if flags&Fixed != 0 {
		return p.fixed(), p, nil
	}
	n, err := p.alt(0)
	if err != nil {
		return nil, nil, err
	}
	if p.i < len(p.src) {
		// Only an unmatched close of a group stops the top level.
		return nil, nil, errUnmatchedRparen
	}
	return n, p, nil
}

// ere reports whether the expression is extended.
func (p *parser) ere() bool {
	return p.flags&Extended != 0
}

// grep reports whether the expression follows the syntax of GNU grep,
// which takes a { that starts no interval as a literal, and a repetition at
// the start of an ERE with a warning.
func (p *parser) grep() bool {
	return p.flags&GrepSyntax != 0
}

// expr reports whether the expression follows the syntax of GNU expr,
// which takes a \{ at the start of a BRE as a literal, and a range that
// runs backward as an empty one.
func (p *parser) expr() bool {
	return p.flags&ExprSyntax != 0
}

// emacs reports whether the expression follows the syntax of Emacs, as
// GNU tac reads it.
func (p *parser) emacs() bool {
	return p.flags&EmacsSyntax != 0
}

// bvbar reports whether the parser is at a \| that splits the branches of
// a BRE.
func (p *parser) bvbar() bool {
	return !p.ere() && p.flags&LimitedOps == 0 && p.peek(`\|`)
}

// gnuOps reports whether the expression takes the operators of GNU, such
// as \< and \w.
func (p *parser) gnuOps() bool {
	return p.flags&NoGNUOps == 0
}

// peek reports whether the text at the parser starts with s.
func (p *parser) peek(s string) bool {
	return strings.HasPrefix(p.src[p.i:], s)
}

// atAltEnd reports whether the parser is at the end of a branch.
func (p *parser) atAltEnd(depth int) bool {
	if p.i >= len(p.src) {
		return true
	}
	if p.ere() {
		return p.src[p.i] == '|' || depth > 0 && p.src[p.i] == ')'
	}
	return p.bvbar() || depth > 0 && p.peek(`\)`)
}

// alt parses branches split by | in an ERE, or \| in a BRE.
func (p *parser) alt(depth int) (*node, error) {
	var branches []*node
	for {
		b, err := p.concat(depth)
		if err != nil {
			return nil, err
		}
		branches = append(branches, b)
		switch {
		case p.ere() && p.peek("|"):
			p.i++
		case p.bvbar():
			p.i += 2
		default:
			if len(branches) == 1 {
				return branches[0], nil
			}
			return &node{op: opAlt, subs: branches}, nil
		}
	}
}

// concat parses the pieces of one branch.
func (p *parser) concat(depth int) (*node, error) {
	var items []*node
	start := true
	for !p.atAltEnd(depth) {
		if !p.ere() && p.peek(`\)`) && p.flags&ParenOrdinary == 0 {
			return nil, errUnmatchedRparen
		}
		n, err := p.piece(start, depth)
		if err != nil {
			return nil, err
		}
		if n != nil {
			items = append(items, n)
			// After a leading ^ of a BRE, a * is still literal.
			start = start && !p.ere() && n.op == opBOL
		}
	}
	switch len(items) {
	case 0:
		return &node{op: opEmpty}, nil
	case 1:
		return items[0], nil
	}
	return &node{op: opConcat, subs: items}, nil
}

// piece parses an atom and its repetitions. start is true at the start of
// a branch, where a repetition has nothing to repeat.
func (p *parser) piece(start bool, depth int) (*node, error) {
	if p.ere() && start && !p.grep() && p.i < len(p.src) && strings.IndexByte("*+?{", p.src[p.i]) >= 0 {
		return nil, errBadRpt
	}
	if p.ere() && start {
		// A repetition at the start of a branch of an ERE repeats nothing,
		// and GNU grep warns about it.
		for p.i < len(p.src) {
			c := p.src[p.i]
			if c == '*' || c == '+' || c == '?' {
				p.warn(string(c) + " at start of expression")
				p.i++
				continue
			}
			if c == '{' {
				if _, _, n, ok, _ := p.interval(p.i + 1); ok {
					p.warn("{...} at start of expression")
					p.i = n
					continue
				}
			}
			break
		}
		if p.atAltEnd(depth) {
			return nil, nil
		}
	}
	if !p.ere() && start && p.peek(`\{`) && !p.grep() && !p.expr() && !p.emacs() {
		return nil, errBadRpt
	}
	atom, err := p.atom(start, depth)
	if err != nil || atom == nil {
		return atom, err
	}
	repeated := false
	for p.i < len(p.src) {
		min, max := -2, 0
		c := p.src[p.i]
		if repeated && !p.ere() && p.flags&InvalidDup != 0 && (c == '*' || p.peek(`\{`)) {
			return nil, errBadRpt
		}
		switch {
		case c == '*', p.emacs() && (c == '+' || c == '?'):
			if atom.op == opBOL && !p.ere() {
				return atom, nil
			}
			min, max = 0, -1
			switch c {
			case '+':
				min = 1
			case '?':
				max = 1
			}
			p.i++
		case p.ere() && c == '+', !p.ere() && !p.emacs() && p.flags&LimitedOps == 0 && p.peek(`\+`):
			min, max = 1, -1
			p.i += len(`\+`) - boolInt(p.ere())
		case p.ere() && c == '?', !p.ere() && !p.emacs() && p.flags&LimitedOps == 0 && p.peek(`\?`):
			min, max = 0, 1
			p.i += len(`\?`) - boolInt(p.ere())
		case p.ere() && c == '{':
			lo, hi, end, ok, err := p.interval(p.i + 1)
			if err != nil {
				return nil, err
			}
			if !ok {
				// A { that starts no interval is a literal.
				return atom, nil
			}
			min, max = lo, hi
			p.i = end
		case !p.ere() && !p.emacs() && p.peek(`\{`):
			if atom.op == opBOL && (p.grep() || p.expr()) {
				// The next piece takes the \{ as a literal.
				return atom, nil
			}
			lo, hi, end, ok, err := p.interval(p.i + 2)
			if err != nil {
				return nil, err
			}
			if !ok {
				return nil, errBadBR
			}
			min, max = lo, hi
			p.i = end
		}
		if min == -2 {
			return atom, nil
		}
		if isAnchor(atom.op) {
			if p.ere() && !p.grep() && atom.op == opBOL {
				return nil, errBadRpt
			}
			// A repeated anchor matches as the anchor.
			continue
		}
		atom = &node{op: opRepeat, subs: []*node{atom}, min: min, max: max}
		repeated = true
	}
	return atom, nil
}

// boolInt returns 1 for true.
func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// isAnchor reports whether a node of the kind o matches no character.
func isAnchor(o op) bool {
	return o >= opBOL && o <= opNotWordAfter
}

// interval reads the body of an interval at i, after { or \{, and returns
// its bounds and the index after its end. ok is false when the text does
// not form an interval: in an ERE the { is then a literal.
func (p *parser) interval(i int) (lo, hi, end int, ok bool, err error) {
	closer := "}"
	if !p.ere() {
		closer = `\}`
	}
	j := i
	readNum := func() (int, bool) {
		start, n := j, 0
		for j < len(p.src) && p.src[j] >= '0' && p.src[j] <= '9' {
			if n <= dupMax {
				n = n*10 + int(p.src[j]-'0')
			}
			j++
		}
		return n, j > start
	}
	lo, hasLo := readNum()
	hi = lo
	if j < len(p.src) && p.src[j] == ',' {
		j++
		n, hasHi := readNum()
		hi = -1
		if hasHi {
			hi = n
		}
	} else if !hasLo {
		if p.ere() && p.grep() {
			return 0, 0, 0, false, nil
		}
		if strings.Contains(p.src[i:], closer) {
			return 0, 0, 0, false, errBadBR
		}
		return 0, 0, 0, false, errEBrace
	}
	if !strings.HasPrefix(p.src[j:], closer) {
		if p.ere() && p.grep() {
			return 0, 0, 0, false, nil
		}
		if j >= len(p.src) || !strings.Contains(p.src[j:], closer) {
			return 0, 0, 0, false, errEBrace
		}
		return 0, 0, 0, false, errBadBR
	}
	switch {
	case hi != -1 && hi < lo:
		return 0, 0, 0, false, errBadBR
	case lo > dupMax || hi > dupMax:
		return 0, 0, 0, false, errESize
	}
	return lo, hi, j + len(closer), true, nil
}

// atom parses one atom. It returns nil when the parser stops at a place
// that holds none.
func (p *parser) atom(start bool, depth int) (*node, error) {
	c := p.src[p.i]
	if p.ere() {
		switch c {
		case '(':
			return p.group(depth, 1)
		case ')':
			if depth == 0 {
				if p.flags&ParenError != 0 {
					return nil, errUnmatchedRparen
				}
				p.i++
				return &node{op: opLit, r: ')'}, nil
			}
		case '^':
			p.i++
			return &node{op: opBOL}, nil
		case '$':
			p.i++
			return &node{op: opEOL}, nil
		case '*':
			if start {
				p.i++
				return &node{op: opLit, r: '*'}, nil
			}
		}
	} else {
		switch {
		case p.peek(`\(`):
			return p.group(depth, 2)
		case c == '^' && start:
			p.i++
			return &node{op: opBOL}, nil
		case c == '$' && p.bracketEnd(depth):
			p.i++
			return &node{op: opEOL}, nil
		case c == '*' && start, p.emacs() && start && (c == '+' || c == '?'):
			// A repetition with nothing to repeat is a literal.
			p.i++
			return &node{op: opLit, r: rune(c)}, nil
		case p.peek(`\{`) && start:
			// GNU grep and GNU expr take a \{ that has nothing to
			// repeat as a literal, and grep warns about it.
			p.i += 2
			if p.grep() {
				p.warn("stray \\ before {")
			}
			return &node{op: opLit, r: '{'}, nil
		}
	}
	switch c {
	case '.':
		p.i++
		if p.emacs() || p.flags&NotNewline != 0 {
			return &node{op: opClass, class: &charClass{negate: true, ranges: []rune{'\n', '\n'}}}, nil
		}
		return &node{op: opAny}, nil
	case '[':
		return p.bracket()
	case '\\':
		return p.escape()
	}
	r, n := p.char(p.i)
	p.i += n
	return &node{op: opLit, r: r}, nil
}

// bracketEnd reports whether a $ at the parser of a BRE is at the end of
// the expression or of a group or a branch, where it is an anchor.
func (p *parser) bracketEnd(depth int) bool {
	rest := p.src[p.i+1:]
	return rest == "" || p.flags&LimitedOps == 0 && strings.HasPrefix(rest, `\|`) || depth > 0 && strings.HasPrefix(rest, `\)`)
}

// char returns the character at i: a byte outside UTF-8, and a character of
// UTF-8 inside it.
func (p *parser) char(i int) (rune, int) {
	if p.flags&UTF8 == 0 {
		return rune(p.src[i]), 1
	}
	r, n := utf8.DecodeRuneInString(p.src[i:])
	if r == utf8.RuneError && n == 1 {
		return rune(p.src[i]) | invalidByte, 1
	}
	return r, n
}

// invalidByte marks a byte that is not UTF-8 in a locale of UTF-8. It
// matches only itself.
const invalidByte = 0x110000

// group parses a group, whose opening is size bytes long.
func (p *parser) group(depth, size int) (*node, error) {
	p.i += size
	p.ngroups++
	n := p.ngroups
	p.closed = append(p.closed, false)
	body, err := p.alt(depth + 1)
	if err != nil {
		return nil, err
	}
	closer := ")"
	if !p.ere() {
		closer = `\)`
	}
	if !p.peek(closer) {
		return nil, errEParen
	}
	p.i += len(closer)
	p.closed[n] = true
	return &node{op: opGroup, n: n, subs: []*node{body}}, nil
}

// escape parses a backslash and what follows it.
func (p *parser) escape() (*node, error) {
	if p.i+1 >= len(p.src) {
		return nil, errEEscape
	}
	c := p.src[p.i+1]
	p.i += 2
	switch {
	case c >= '1' && c <= '9':
		n := int(c - '0')
		if n > p.ngroups || !p.closed[n] {
			return nil, errESubreg
		}
		p.backrefs = true
		return &node{op: opBackref, n: n}, nil
	case c == '<' && p.gnuOps():
		return &node{op: opWordStart}, nil
	case c == '>' && p.gnuOps():
		return &node{op: opWordEnd}, nil
	case c == 'b' && p.gnuOps():
		return &node{op: opWordB}, nil
	case c == 'B' && p.gnuOps():
		return &node{op: opNotWordB}, nil
	case c == '`' && p.gnuOps():
		return &node{op: opBufStart}, nil
	case c == '\'' && p.gnuOps():
		return &node{op: opBufEnd}, nil
	case (c == 'w' || c == 'W') && p.gnuOps():
		return &node{op: opClass, class: &charClass{negate: c == 'W', names: []string{"alnum"}, ranges: []rune{'_', '_'}}}, nil
	case (c == 's' || c == 'S') && p.gnuOps():
		return &node{op: opClass, class: &charClass{negate: c == 'S', names: []string{"space"}}}, nil
	}
	r, n := p.char(p.i - 1)
	p.i += n - 1
	switch {
	case strings.ContainsRune(`.[]\()*+?{}|^$/`, r):
	case r == ' ' || r == '\t' || r == '\n' || r == '\v' || r == '\f' || r == '\r':
		p.warn("stray \\ before white space")
	case r < 0x20 || r == 0x7f || r >= invalidByte:
		p.warn("stray \\ before unprintable character")
	default:
		p.warn("stray \\ before " + string(r))
	}
	return &node{op: opLit, r: r}, nil
}

// warn records a warning, as GNU grep gives it.
func (p *parser) warn(msg string) {
	p.warnings = append(p.warnings, msg)
}

// bracket parses a bracket expression.
func (p *parser) bracket() (*node, error) {
	start := p.i
	p.i++
	cc := &charClass{}
	if p.peek("^") {
		cc.negate = true
		p.i++
	}
	if p.i >= len(p.src) && (p.grep() || p.emacs()) {
		// GNU grep and glibc in the syntax of Emacs read a bracket
		// that holds nothing at all so.
		return nil, errInvalid
	}
	first := true
	for {
		if p.i >= len(p.src) {
			return nil, errEBrack
		}
		c := p.src[p.i]
		if c == ']' && !first {
			p.i++
			break
		}
		first = false
		var lo rune
		switch {
		case p.peek("[:") && !p.emacs():
			end := strings.Index(p.src[p.i+2:], ":]")
			if end < 0 {
				return nil, errEBrack
			}
			name := p.src[p.i+2 : p.i+2+end]
			if !validClass(name) {
				return nil, errECtype
			}
			cc.names = append(cc.names, name)
			p.i += end + 4
			continue
		case p.peek("[=") || p.peek("[."):
			closer := p.src[p.i+1:p.i+2] + "]"
			end := strings.Index(p.src[p.i+2:], closer)
			if end < 0 {
				return nil, errEBrack
			}
			// Without the tables of a locale, as in C and C.UTF-8,
			// glibc takes only one byte here.
			body := p.src[p.i+2 : p.i+2+end]
			if len(body) != 1 {
				return nil, errECollate
			}
			r, _ := p.char(p.i + 2)
			p.i += end + 4
			if closer == "=]" {
				cc.ranges = append(cc.ranges, r, r)
				continue
			}
			lo = r
		default:
			r, n := p.char(p.i)
			lo = r
			p.i += n
		}
		hi := lo
		if p.peek("-") && p.i+1 < len(p.src) && p.src[p.i+1] != ']' {
			p.i++
			switch {
			case p.peek("[."):
				end := strings.Index(p.src[p.i+2:], ".]")
				if end < 0 {
					return nil, errEBrack
				}
				body := p.src[p.i+2 : p.i+2+end]
				if len(body) != 1 {
					return nil, errECollate
				}
				hi, _ = p.char(p.i + 2)
				p.i += end + 4
			case p.peek("[=") || p.peek("[:") && !p.emacs():
				return nil, errERange
			default:
				r, n := p.char(p.i)
				hi = r
				p.i += n
			}
			if hi < lo {
				if !p.expr() && !p.emacs() {
					return nil, errERange
				}
				// GNU expr and the syntax of Emacs take a range that
				// runs backward as one that holds no character.
				continue
			}
		}
		cc.ranges = append(cc.ranges, lo, hi)
	}
	if cc.negate && p.flags&NotNewline != 0 {
		// a bracket that starts with ^ leaves out the newline too
		cc.ranges = append(cc.ranges, '\n', '\n')
	}
	if p.flags&GrepSyntax != 0 {
		body := p.src[start+1 : p.i-1]
		if len(body) >= 2 && body[0] == ':' && body[len(body)-1] == ':' {
			return nil, &Error{Msg: "character class syntax is [[:space:]], not [:space:]"}
		}
	}
	return &node{op: opClass, class: cc}, nil
}

// fixed reads the whole expression as a string.
func (p *parser) fixed() *node {
	var items []*node
	for p.i < len(p.src) {
		r, n := p.char(p.i)
		p.i += n
		items = append(items, &node{op: opLit, r: r})
	}
	switch len(items) {
	case 0:
		return &node{op: opEmpty}
	case 1:
		return items[0]
	}
	return &node{op: opConcat, subs: items}
}
