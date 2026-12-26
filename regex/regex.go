package regex

import (
	"bytes"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Flags change how an expression compiles and matches.
type Flags uint

// The flags.
const (
	// Extended reads an ERE, as REG_EXTENDED. Without it, the expression
	// is a BRE.
	Extended Flags = 1 << iota
	// ICase matches a letter in either case, as REG_ICASE.
	ICase
	// UTF8 reads the expression and the text as UTF-8, as in a locale of
	// UTF-8. Without it, each byte is a character, as in the C locale.
	UTF8
	// Word matches only where no word character is just before the match
	// or just after it, as grep -w does. Of the matches at one place it
	// takes the longest that holds this.
	Word
	// Line matches only the whole text, as grep -x does.
	Line
	// GrepSyntax follows GNU grep. It takes a { that starts no interval
	// as a literal, gives warnings such as "stray \ before x", and refuses
	// a bracket such as [:space:].
	GrepSyntax
	// ExprSyntax follows GNU expr. It takes a \{ at the start of a BRE as
	// a literal, and a range such as [b-a] as one that holds no character.
	ExprSyntax
	// Anchored matches only at the start of the text, as re_match does.
	Anchored
	// Fixed reads the expression as a string with no special characters,
	// as grep -F does.
	Fixed
	// NewlineAnchor matches ^ also just after a newline, and $ also just
	// before one, as the field newline_anchor of a pattern of glibc does.
	// A newline is still an ordinary character for the other parts of the
	// expression.
	NewlineAnchor
	// EmacsSyntax follows the syntax that GNU tac gives to glibc, the
	// syntax of Emacs. In a BRE, + and ? repeat as * does, and \+, \?,
	// \{ and \} are literals. A bracket holds no class such as
	// [:alpha:], and a range that runs backward holds no character. A .
	// matches any character but a newline.
	EmacsSyntax
	// NotNewline keeps a . and a bracket that starts with ^ from matching
	// a newline, as REG_NEWLINE of glibc does with the syntax bits
	// RE_DOT_NEWLINE clear and RE_HAT_LISTS_NOT_NEWLINE set. GNU sed gives
	// it to an expression with the flag M, with NewlineAnchor.
	NotNewline
	// ParenError refuses a ) that closes no group in an ERE, as GNU sed
	// does. Without it, such a ) is a literal, as in GNU grep.
	ParenError
	// ParenOrdinary takes a \) that closes no group in a BRE as a
	// literal ), as RE_UNMATCHED_RIGHT_PAREN_ORD of glibc does. GNU sed
	// gives it under --posix and POSIXLY_CORRECT.
	ParenOrdinary
	// NoGNUOps takes \<, \>, \b, \B, \`, \', \w, \W, \s and \S as the
	// character after the backslash, as RE_NO_GNU_OPS of glibc does. GNU
	// sed gives it under --posix.
	NoGNUOps
	// LimitedOps takes \+, \? and \| of a BRE as the character after the
	// backslash, as RE_LIMITED_OPS of glibc does. GNU sed gives it under
	// --posix.
	LimitedOps
	// InvalidDup refuses a * or a \{ just after a repetition in a BRE, as
	// RE_CONTEXT_INVALID_DUP of glibc does. GNU sed gives it under
	// --posix.
	InvalidDup
)

// Regexp is a compiled expression.
type Regexp struct {
	flags    Flags
	ngroups  int
	warnings []string
	// limit is the limit of Limit, or 0.
	limit int
	// re is the expression of the package regexp, or nil when the
	// expression runs only on the backtracking matcher. src is its text.
	re  *regexp.Regexp
	src string
	// prog is the program of the backtracking matcher. It also matches a
	// text that is not valid UTF-8 in a locale of UTF-8, where the package
	// regexp would take each bad byte as U+FFFD. back takes its place for an
	// expression with a back reference, and prog is nil then.
	prog []inst
	back *backref
	// must holds texts that each match holds, in lower case with the flag
	// ICase. It is nil when none is known, and for an expression that the
	// package regexp matches.
	must []string
	// none is true when the expression matches nothing.
	none bool
	// lit is the text of an expression that is only a string of ASCII
	// characters, in lower case with the flag ICase. isLit is true for such
	// an expression. Match finds it without a matcher.
	lit   string
	isLit bool
	// strs finds the strings of a list of expressions that are each only
	// a string of ASCII characters, or is nil.
	strs *stringsMatcher
	// texts finds the branches of an expression that are each only a
	// string of ASCII characters, with or without a ^ and a $, or is nil.
	texts *textMatcher
	// isWordLit is true for an expression that is only a string of ASCII
	// characters, which is not empty, with the flag Word. lit holds it.
	isWordLit bool
	// starts holds the bytes that can start a match that is not empty.
	// It is nil when any byte can, or when the expression matches the
	// empty string.
	starts *[256]bool
	// root is the parsed expression, for ends, when re is not nil. hasBOL
	// and hasEOL are true when it holds a ^ or a $.
	root           *node
	hasBOL, hasEOL bool
	ends           lineEnds
}

// renumber adds k to the number of each group and back reference in n.
func renumber(n *node, k int) {
	if n.op == opGroup || n.op == opBackref {
		n.n += k
	}
	for _, s := range n.subs {
		renumber(s, k)
	}
}

// Compile compiles the expression expr with the flags flags. A fault
// gives an *Error with the message of glibc.
func Compile(expr string, flags Flags) (*Regexp, error) {
	return CompileAll([]string{expr}, flags)
}

// CompileAll compiles the expressions exprs as one expression that matches
// where any of them matches, as grep reads a list of patterns. The groups
// of each expression follow those of the expressions before it, and a back
// reference refers to a group of its own expression. With no expressions,
// the result matches nothing.
func CompileAll(exprs []string, flags Flags) (*Regexp, error) {
	re := &Regexp{flags: flags}
	var alts []*node
	backrefs := false
	for _, expr := range exprs {
		n, p, err := parse(expr, flags)
		if err != nil {
			return nil, err
		}
		if re.ngroups > 0 {
			renumber(n, re.ngroups)
		}
		alts = append(alts, n)
		re.ngroups += p.ngroups
		re.warnings = append(re.warnings, p.warnings...)
		backrefs = backrefs || p.backrefs
	}
	var root *node
	switch len(alts) {
	case 0:
		// An empty bracket matches no character.
		root = &node{op: opClass, class: &charClass{}}
		re.none = true
	case 1:
		root = alts[0]
	default:
		root = &node{op: opAlt, subs: alts}
	}
	if flags&(Line|Anchored|Word) == 0 {
		re.lit, re.isLit = literalText(root, flags&ICase != 0)
		if len(alts) > 1 {
			re.strs = stringsOf(alts, flags&ICase != 0)
		}
		// With NewlineAnchor, a ^ and a $ also match inside the text.
		if !re.isLit && re.strs == nil && !re.none && flags&NewlineAnchor == 0 {
			re.texts = textsOf(root, flags&ICase != 0)
		}
	}
	if flags&(Line|Anchored|Word) == Word {
		re.lit, re.isWordLit = literalText(root, flags&ICase != 0)
		re.isWordLit = re.isWordLit && re.lit != ""
	}
	if flags&Line != 0 {
		root = &node{op: opConcat, subs: []*node{{op: opBufStart}, root, {op: opBufEnd}}}
	}
	if flags&Anchored != 0 {
		root = &node{op: opConcat, subs: []*node{{op: opBufStart}, root}}
	}
	if flags&Word != 0 {
		root = &node{op: opConcat, subs: []*node{{op: opNotWordBefore}, root, {op: opNotWordAfter}}}
	}
	if !needsBacktrack(root) {
		var b strings.Builder
		b.WriteString(prefix(flags))
		re.translate(&b, root, false, false)
		if r, err := regexp.Compile(b.String()); err == nil {
			r.Longest()
			re.re = r
			re.src = b.String()
			re.root = root
			re.hasBOL, re.hasEOL = holds(root, opBOL), holds(root, opEOL)
		}
	}
	var set [256]bool
	if nullable, any := firstBytes(root, flags, &set); !nullable && !any {
		re.starts = &set
	}
	if needsBacktrack(root) {
		groups := make([]*node, re.ngroups+1)
		findGroups(root, groups)
		re.must = mustHold(root, flags, groups)
		if backrefs {
			if programSize(root) >= maxProg {
				return nil, errESpace
			}
			re.back = newBackref(root, flags, groups)
			return re, nil
		}
	}
	c := &compiler{}
	c.emit(root, flags)
	c.add(inst{op: iMatch})
	if len(c.prog) > maxProg {
		return nil, errESpace
	}
	re.prog = c.prog
	return re, nil
}

// StartBytes returns the bytes that can start a match that is not empty.
// ok is false when it does not know, or when the expression matches the
// empty string, which it can do at any place.
func (re *Regexp) StartBytes() (set [256]bool, ok bool) {
	if re.starts == nil {
		return set, false
	}
	return *re.starts, true
}

// firstBytes adds to set the bytes that can start a match of n that is not
// empty. It reports whether n matches the empty string, and whether any
// byte can start a match. It is generous: it adds every byte from 0x80 up
// for a character outside ASCII, and for a letter with the flag ICase.
func firstBytes(n *node, flags Flags, set *[256]bool) (nullable, any bool) {
	high := func() {
		for c := 0x80; c < 0x100; c++ {
			set[c] = true
		}
	}
	add := func(c rune) {
		switch {
		case c >= 0x80:
			high()
		case flags&ICase != 0 && ('a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'):
			set[c|0x20], set[c&^0x20] = true, true
			high()
		default:
			set[c] = true
		}
	}
	switch n.op {
	case opLit:
		add(n.r)
		return false, false
	case opAny:
		return false, true
	case opClass:
		cc := n.class
		if cc.negate {
			return false, true
		}
		for i := 0; i+1 < len(cc.ranges); i += 2 {
			lo, hi := cc.ranges[i], cc.ranges[i+1]
			for c := lo; c <= min(hi, 0x7f); c++ {
				add(c)
			}
			if hi >= 0x80 {
				high()
			}
		}
		for _, name := range cc.names {
			for c := rune(0); c < 0x80; c++ {
				if inClass(name, c, flags&UTF8 != 0) {
					add(c)
				}
			}
			high()
		}
		return false, false
	case opGroup:
		return firstBytes(n.subs[0], flags, set)
	case opConcat:
		for _, s := range n.subs {
			nul, a := firstBytes(s, flags, set)
			any = any || a
			if !nul {
				return false, any
			}
		}
		return true, any
	case opAlt:
		for _, s := range n.subs {
			nul, a := firstBytes(s, flags, set)
			nullable, any = nullable || nul, any || a
		}
		return nullable, any
	case opRepeat:
		if n.max == 0 {
			return true, false
		}
		nul, a := firstBytes(n.subs[0], flags, set)
		return nul || n.min == 0, a
	case opBackref:
		return true, true
	}
	// The empty expression and the assertions match no character.
	return true, false
}

// maxProg is the largest program of the backtracking matcher.
const maxProg = 1 << 20

// needsBacktrack reports whether the expression n needs the backtracking
// matcher: it holds a back reference or an assertion that the package
// regexp lacks.
func needsBacktrack(n *node) bool {
	switch n.op {
	case opBackref, opWordStart, opWordEnd, opNotWordBefore, opNotWordAfter:
		return true
	}
	for _, s := range n.subs {
		if needsBacktrack(s) {
			return true
		}
	}
	return false
}

// NumSubexp returns the number of groups of the expression.
func (re *Regexp) NumSubexp() int {
	return re.ngroups
}

// Limit changes the most steps of each later search from DefaultMaxSteps to
// steps, as [Options.MaxSteps] counts them. It must not run while a search
// runs. A program that cannot wait for a slow search calls it.
func (re *Regexp) Limit(steps int) {
	re.limit = steps
}

// Warnings returns the warnings that GNU grep gives for the expression,
// such as "stray \ before x".
func (re *Regexp) Warnings() []string {
	return re.warnings
}

// Match reports whether the text s holds a match. The error is ErrLimit when
// it stopped before it knew, which only an expression with a back reference
// can do.
func (re *Regexp) Match(s string) (bool, error) {
	if re.isWordLit && litWorks(re, s) {
		if m, ok := wordLitMatch(re, s); ok {
			return m, nil
		}
	}
	if re.strs != nil && litWorks(re, s) {
		return stringsMatch(re.strs, s), nil
	}
	if re.texts != nil && litWorks(re, s) {
		return textMatch(re.texts, s), nil
	}
	if re.isLit && litWorks(re, s) {
		return indexLit(s, re.lit, re.flags&ICase != 0) >= 0, nil
	}
	if re.re != nil && !re.none && (re.flags&UTF8 != 0 && utf8.ValidString(s) || isASCII(s)) {
		return re.re.MatchString(s), nil
	}
	return match(re, s)
}

// MatchBytes reports whether the text b holds a match, as Match does for
// string(b). It does not copy b when it can avoid it.
func (re *Regexp) MatchBytes(b []byte) (bool, error) {
	if re.isWordLit && litWorks(re, b) {
		if m, ok := wordLitMatch(re, b); ok {
			return m, nil
		}
	}
	if re.strs != nil && litWorks(re, b) {
		return stringsMatch(re.strs, b), nil
	}
	if re.texts != nil && litWorks(re, b) {
		return textMatch(re.texts, b), nil
	}
	if re.isLit && litWorks(re, b) {
		return indexLit(b, re.lit, re.flags&ICase != 0) >= 0, nil
	}
	if re.re != nil && !re.none && (re.flags&UTF8 != 0 && utf8.Valid(b) || isASCII(b)) {
		return re.re.Match(b), nil
	}
	return match(re, b)
}

// match reports whether s holds a match, for an expression or a text that the
// package regexp and the matchers of strings do not take.
func match[T string | []byte](re *Regexp, s T) (bool, error) {
	if re.none || lacks(re, s) {
		return false, nil
	}
	text := string(s)
	if re.re != nil && (re.flags&UTF8 == 0 || utf8.ValidString(text)) {
		return findAllRegexp(re.re, text, 1, re.flags&UTF8 != 0) != nil, nil
	}
	return re.newScan(newText(text, re.flags&UTF8 != 0)).matches()
}

// litWorks reports whether the expression, a string of ASCII characters,
// matches in s where indexLit finds it. An ASCII character never matches
// inside a character of UTF-8. With the flag ICase in a locale of UTF-8,
// a letter such as k also matches a character outside ASCII, such as the
// Kelvin sign, so s must then be ASCII.
func litWorks[T string | []byte](re *Regexp, s T) bool {
	return re.flags&(ICase|UTF8) != ICase|UTF8 || isASCII(s)
}

// stringsOf returns the matcher of the expressions alts when each is only
// a string of ASCII characters, or nil.
func stringsOf(alts []*node, icase bool) *stringsMatcher {
	lits := make([]string, len(alts))
	for i, n := range alts {
		s, ok := literalText(n, icase)
		if !ok {
			return nil
		}
		lits[i] = s
	}
	return newStringsMatcher(lits, icase)
}

// wordLitMatch reports whether s holds the string of the expression, with
// no character of a word just before it or just after it, as the flag
// Word asks. ok is false when it cannot tell, because a byte next to the
// string is not ASCII in a locale of UTF-8, where it can be part of a
// letter.
func wordLitMatch[T string | []byte](re *Regexp, s T) (match, ok bool) {
	icase := re.flags&ICase != 0
	isUTF8 := re.flags&UTF8 != 0
	for i := 0; i+len(re.lit) <= len(s); {
		k := indexLit(s[i:], re.lit, icase)
		if k < 0 {
			return false, true
		}
		start, end := i+k, i+k+len(re.lit)
		before, after := byte(' '), byte(' ')
		if start > 0 {
			before = s[start-1]
		}
		if end < len(s) {
			after = s[end]
		}
		if isUTF8 && (before >= utf8.RuneSelf || after >= utf8.RuneSelf) {
			return false, false
		}
		if !isWordByte(before) && !isWordByte(after) {
			return true, true
		}
		i = start + 1
	}
	return false, true
}

// isWordByte reports whether the byte c is a character of a word in the C
// locale: a letter, a digit or an underscore.
func isWordByte(c byte) bool {
	return c == '_' || '0' <= c && c <= '9' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
}

// literalText returns the text of the expression n, when n is only a
// string of ASCII characters, in lower case when icase is set.
func literalText(n *node, icase bool) (string, bool) {
	var subs []*node
	switch n.op {
	case opEmpty:
	case opLit:
		subs = []*node{n}
	case opConcat:
		subs = n.subs
	default:
		return "", false
	}
	b := make([]byte, 0, len(subs))
	for _, s := range subs {
		if s.op != opLit || s.r >= utf8.RuneSelf {
			return "", false
		}
		c := byte(s.r)
		if icase && 'A' <= c && c <= 'Z' {
			c += 'a' - 'A'
		}
		b = append(b, c)
	}
	return string(b), true
}

// indexLit returns the index of the first place in s that holds lit, or
// -1. With icase, an ASCII letter of s matches in either case, and lit is
// in lower case.
func indexLit[T string | []byte](s T, lit string, icase bool) int {
	if !icase {
		switch v := any(s).(type) {
		case string:
			return strings.Index(v, lit)
		case []byte:
			return bytes.Index(v, []byte(lit))
		}
	}
	if lit == "" {
		return 0
	}
	lo, up := lit[0], lit[0]
	if 'a' <= lo && lo <= 'z' {
		up = lo - 'a' + 'A'
	}
	// nextLo and nextUp are the next places of the first byte of lit in
	// each case at i or after it, or len(s) where there is none, so that
	// each byte of s is looked at a few times only.
	nextLo, nextUp := -1, -1
	if up == lo {
		nextUp = len(s)
	}
	for i := 0; i+len(lit) <= len(s); {
		if nextLo < i {
			nextLo = indexByteFrom(s, lo, i)
		}
		if nextUp < i {
			nextUp = indexByteFrom(s, up, i)
		}
		i = min(nextLo, nextUp)
		if i+len(lit) > len(s) {
			return -1
		}
		if equalFoldASCII(s[i+1:i+len(lit)], lit[1:]) {
			return i
		}
		i++
	}
	return -1
}

// indexByteFrom returns the index of the first c in s at i or after it, or
// len(s).
func indexByteFrom[T string | []byte](s T, c byte, i int) int {
	k := -1
	switch v := any(s).(type) {
	case string:
		k = strings.IndexByte(v[i:], c)
	case []byte:
		k = bytes.IndexByte(v[i:], c)
	}
	if k < 0 {
		return len(s)
	}
	return i + k
}

// equalFoldASCII reports whether s equals lit, which is in lower case,
// when the ASCII letters of s are folded to lower case.
func equalFoldASCII[T string | []byte](s T, lit string) bool {
	for i := range len(lit) {
		c := s[i]
		if 'A' <= c && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lit[i] {
			return false
		}
	}
	return true
}

// Find returns the leftmost longest match in s, as pairs of byte offsets:
// the match, and then each group, with -1 for a group that did not take
// part. It returns nil when s holds no match. The error is ErrLimit when it
// stopped before it knew, which only an expression with a back reference can
// do.
func (re *Regexp) Find(s string) ([]int, error) {
	m, err := re.FindAll(s, 1)
	if m == nil {
		return nil, err
	}
	return m[0], nil
}

// FindAll returns the matches in s, one after another, as Find gives each,
// up to n of them, or all when n is negative. An empty match just after
// another match is left out. An error is that of Find, and no match comes
// with it.
func (re *Regexp) FindAll(s string, n int) ([][]int, error) {
	if re.none || lacks(re, s) {
		return nil, nil
	}
	if re.re != nil && (re.flags&UTF8 == 0 || utf8.ValidString(s)) {
		return findAllRegexp(re.re, s, n, re.flags&UTF8 != 0), nil
	}
	t := newText(s, re.flags&UTF8 != 0)
	sc := re.newScan(t)
	var out [][]int
	prevEnd := -1
	for pos := 0; pos <= len(t.runes) && (n < 0 || len(out) < n); {
		m, err := sc.find(pos, 0)
		if err != nil {
			return nil, err
		}
		if m == nil {
			break
		}
		if m[1] == m[0] && m[0] == prevEnd {
			pos = m[0] + 1
			continue
		}
		out = append(out, t.offsets(m))
		prevEnd = m[1]
		if m[1] > m[0] {
			pos = m[1]
		} else {
			pos = m[1] + 1
		}
	}
	return out, nil
}

// findAllRegexp is FindAll through the expression r of the package regexp.
func findAllRegexp(r *regexp.Regexp, s string, n int, isUTF8 bool) [][]int {
	if isUTF8 || isASCII(s) {
		return r.FindAllStringSubmatchIndex(s, n)
	}
	// Outside UTF-8 each byte is a character: the text goes to the
	// package regexp as Latin-1, and the offsets come back.
	var b strings.Builder
	back := make([]int, 0, len(s)*2+1)
	for i := 0; i < len(s); i++ {
		c := s[i]
		back = append(back, i)
		if c < utf8.RuneSelf {
			b.WriteByte(c)
			continue
		}
		b.WriteRune(rune(c))
		back = append(back, i)
	}
	back = append(back, len(s))
	ms := r.FindAllStringSubmatchIndex(b.String(), n)
	for _, m := range ms {
		for i, v := range m {
			if v >= 0 {
				m[i] = back[v]
			}
		}
	}
	return ms
}

// isASCII reports whether s holds only ASCII.
func isASCII[T string | []byte](s T) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// prefix returns the flags of the package regexp for the flags flags.
func prefix(flags Flags) string {
	if flags&ICase != 0 {
		return "(?i)(?s)"
	}
	return "(?s)"
}

// never is an expression of the package regexp that matches nothing.
const never = `[^\x{0}-\x{10ffff}]`

// translate writes the expression n in the syntax of the package regexp.
// With notBOL, a ^ matches nowhere, and with notEOL, a $ matches nowhere.
func (re *Regexp) translate(b *strings.Builder, n *node, notBOL, notEOL bool) {
	switch n.op {
	case opEmpty:
		b.WriteString("(?:)")
	case opLit:
		b.WriteString(literal(n.r))
	case opAny:
		b.WriteByte('.')
	case opClass:
		re.translateClass(b, n.class)
	case opBOL:
		if notBOL {
			b.WriteString(never)
		} else if re.flags&NewlineAnchor != 0 {
			b.WriteString("(?m:^)")
		} else {
			b.WriteByte('^')
		}
	case opEOL:
		if notEOL {
			b.WriteString(never)
		} else if re.flags&NewlineAnchor != 0 {
			b.WriteString("(?m:$)")
		} else {
			b.WriteByte('$')
		}
	case opBufStart:
		b.WriteString(`\A`)
	case opBufEnd:
		b.WriteString(`\z`)
	case opWordB:
		b.WriteString(`\b`)
	case opNotWordB:
		b.WriteString(`\B`)
	case opGroup:
		b.WriteByte('(')
		re.translate(b, n.subs[0], notBOL, notEOL)
		b.WriteByte(')')
	case opConcat:
		for _, s := range n.subs {
			re.translate(b, s, notBOL, notEOL)
		}
	case opAlt:
		b.WriteString("(?:")
		for i, s := range n.subs {
			if i > 0 {
				b.WriteByte('|')
			}
			re.translate(b, s, notBOL, notEOL)
		}
		b.WriteByte(')')
	case opRepeat:
		b.WriteString("(?:")
		re.translate(b, n.subs[0], notBOL, notEOL)
		b.WriteByte(')')
		switch {
		case n.min == 0 && n.max == -1:
			b.WriteByte('*')
		case n.min == 1 && n.max == -1:
			b.WriteByte('+')
		case n.min == 0 && n.max == 1:
			b.WriteByte('?')
		case n.max == -1:
			b.WriteString("{" + strconv.Itoa(n.min) + ",}")
		case n.min == n.max:
			b.WriteString("{" + strconv.Itoa(n.min) + "}")
		default:
			b.WriteString("{" + strconv.Itoa(n.min) + "," + strconv.Itoa(n.max) + "}")
		}
	}
}

// literal returns the character r in the syntax of the package regexp.
func literal(r rune) string {
	if r >= invalidByte {
		return `\x{fffd}`
	}
	return regexp.QuoteMeta(string(r))
}

// classRune returns the character r inside a bracket of the package
// regexp.
func classRune(r rune) string {
	if r >= invalidByte {
		return `\x{fffd}`
	}
	return `\x{` + strconv.FormatInt(int64(r), 16) + `}`
}

// utf8Classes holds, for each class of POSIX, the classes of Unicode that
// it adds in a locale of UTF-8. A digit and a hex digit are ASCII only, as
// in glibc.
func utf8Class(name string) string {
	switch name {
	case "alnum":
		return `\p{L}\p{Nl}\p{Nd}`
	case "alpha":
		return `\p{L}\p{Nl}`
	case "blank":
		return `\x{1680}\x{2000}-\x{2006}\x{2008}-\x{200a}\x{205f}\x{3000}`
	case "cntrl":
		return `\p{Cc}\x{2028}\x{2029}`
	case "graph":
		return `\p{L}\p{M}\p{N}\p{P}\p{S}`
	case "lower":
		return `\p{Ll}`
	case "print":
		return `\p{L}\p{M}\p{N}\p{P}\p{S}\p{Zs}`
	case "punct":
		return `\p{M}\p{Nl}\p{No}\p{P}\p{S}`
	case "space":
		return `\x{85}\x{1680}\x{2000}-\x{2006}\x{2008}-\x{200a}\x{2028}\x{2029}\x{205f}\x{3000}`
	case "upper":
		return `\p{Lu}`
	}
	return ""
}

// translateClass writes the bracket cc in the syntax of the package
// regexp.
func (re *Regexp) translateClass(b *strings.Builder, cc *charClass) {
	b.WriteByte('[')
	if cc.negate {
		b.WriteByte('^')
	}
	for i := 0; i < len(cc.ranges); i += 2 {
		b.WriteString(classRune(cc.ranges[i]))
		if cc.ranges[i+1] != cc.ranges[i] {
			b.WriteByte('-')
			b.WriteString(classRune(cc.ranges[i+1]))
		}
	}
	for _, name := range cc.names {
		b.WriteString("[:" + name + ":]")
		if re.flags&UTF8 != 0 {
			b.WriteString(utf8Class(name))
		}
	}
	if len(cc.ranges) == 0 && len(cc.names) == 0 {
		// An empty set cannot be written. It matches nothing, or
		// anything when negated.
		b.WriteString(`\x{10ffff}`)
	}
	b.WriteByte(']')
}

// text is the text of a match by the backtracking matcher: its
// characters, and the byte offset of each.
type text struct {
	runes []rune
	// off is nil when each character is one byte, and raw is the text then.
	off  []int
	raw  string
	utf8 bool
	// notBOL and notEOL are the options of the search.
	notBOL, notEOL bool
}

// newText splits s into characters.
func newText(s string, isUTF8 bool) *text {
	t := &text{utf8: isUTF8}
	if !isUTF8 || isASCII(s) {
		t.raw, t.runes = s, make([]rune, len(s))
		for i := range t.runes {
			t.runes[i] = rune(s[i])
		}
		return t
	}
	for i := 0; i < len(s); {
		t.off = append(t.off, i)
		r, n := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && n == 1 {
			r = rune(s[i]) | invalidByte
		}
		t.runes = append(t.runes, r)
		i += n
	}
	t.off = append(t.off, len(s))
	return t
}

// part returns the characters from lo to hi as a text of their own. Its
// offsets are those in t, less the offset of lo when t has no offsets.
func (t *text) part(lo, hi int) (part *text, shift int) {
	part = &text{runes: t.runes[lo:hi], utf8: t.utf8}
	if t.off == nil {
		part.raw = t.raw[lo:hi]
		return part, lo
	}
	part.off = t.off[lo : hi+1]
	return part, 0
}

// offsets turns a match in characters into byte offsets.
func (t *text) offsets(m []int) []int {
	if t.off == nil {
		return m
	}
	out := make([]int, len(m))
	for i, v := range m {
		if v < 0 {
			out[i] = -1
		} else {
			out[i] = t.off[v]
		}
	}
	return out
}

// isWord reports whether r is a word character: a letter, a digit or _.
func (t *text) isWord(r rune) bool {
	if r == '_' {
		return true
	}
	if !t.utf8 || r < utf8.RuneSelf {
		return r < utf8.RuneSelf && (r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9')
	}
	return r < invalidByte && (unicode.IsLetter(r) || unicode.IsDigit(r))
}

// wordAt reports whether the character at i is a word character.
func (t *text) wordAt(i int) bool {
	return i >= 0 && i < len(t.runes) && t.isWord(t.runes[i])
}
