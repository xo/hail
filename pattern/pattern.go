package pattern

// This file ports src/pattern.rs of brush-parser and the matching of
// src/patterns.rs of brush-core. brush turns a pattern into a regular
// expression. This file reads the pattern into a list of parts and matches
// the parts by hand, as bash does.

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Mode selects how a pattern is read and matched.
type Mode uint

const (
	// ExtGlob reads the forms ?(...), *(...), +(...), @(...) and !(...),
	// as shopt -s extglob does.
	ExtGlob Mode = 1 << iota
	// NoCase matches a letter in either case, as shopt -s nocasematch and
	// nocaseglob do.
	NoCase
	// UTF8 matches characters of UTF-8, as bash does in a UTF-8 locale:
	// "?" matches one character, and a bracket expression holds
	// characters. When the pattern or the text is not valid UTF-8, the
	// match is on bytes, as in bash.
	UTF8
)

// kind is the kind of a part of a pattern.
type kind uint8

// The kinds of part.
const (
	// partLiteral matches one character.
	partLiteral kind = iota
	// partAny is "?", which matches any character.
	partAny
	// partStar is "*", which matches any text.
	partStar
	// partSet is a bracket expression, which matches one character of a
	// set.
	partSet
	// partExt is a form of extglob.
	partExt
)

// part is a part of a compiled pattern.
type part struct {
	kind kind
	// c is the character of a literal: a byte, or a code point when the
	// pattern matches characters of UTF-8.
	c rune
	// set is the set of a bracket expression.
	set *charSet
	// op is the operator of a form of extglob: '?', '*', '+', '@' or '!'.
	op byte
	// alts are the patterns of a form of extglob.
	alts [][]part
}

// Pattern is a compiled pattern.
type Pattern struct {
	// parts match bytes.
	parts []part
	// chars is true when the pattern can match characters of UTF-8. Then
	// cparts match them.
	chars  bool
	cparts []part
	mode   Mode
	// literal is true when the pattern holds only literal characters.
	// Then text holds them.
	literal bool
	text    string
}

// Compile reads the pattern pat. It never fails: text that starts no valid
// form matches itself, as in bash.
func Compile(pat string, mode Mode) *Pattern {
	p := &Pattern{mode: mode, literal: true}
	p.parts = (&compiler{pat: pat, mode: mode}).seq(0, len(pat))
	if mode&UTF8 != 0 && utf8.ValidString(pat) {
		p.chars = true
		p.cparts = (&compiler{pat: pat, mode: mode, chars: true}).seq(0, len(pat))
	}
	var b strings.Builder
	for _, pt := range p.parts {
		if pt.kind != partLiteral {
			p.literal = false
			break
		}
		b.WriteByte(byte(pt.c))
	}
	if p.literal {
		p.text = b.String()
	}
	return p
}

// compiler reads a pattern into parts.
type compiler struct {
	pat  string
	mode Mode
	// chars reads characters of UTF-8, and not bytes.
	chars bool
}

// char returns the character at the offset i of the pattern, and its
// length.
func (c *compiler) char(i int) (rune, int) {
	if c.chars {
		return utf8.DecodeRuneInString(c.pat[i:])
	}
	return rune(c.pat[i]), 1
}

// seq reads the parts of pat[start:end].
func (c *compiler) seq(start, end int) []part {
	var parts []part
	p := c.pat
	for i := start; i < end; {
		ch := p[i]
		if c.mode&ExtGlob != 0 && isExtOp(ch) && i+1 < end && p[i+1] == '(' {
			bars, close := c.extScan(i+1, end)
			if close < 0 {
				// bash compares the rest of a pattern whose form does
				// not close with the text, as it is.
				for j := i; j < end; {
					r, size := c.char(j)
					parts = append(parts, part{kind: partLiteral, c: r})
					j += size
				}
				return parts
			}
			var alts [][]part
			from := i + 2
			for _, bar := range bars {
				alts = append(alts, c.seq(from, bar))
				from = bar + 1
			}
			alts = append(alts, c.seq(from, close))
			parts = append(parts, part{kind: partExt, op: ch, alts: alts})
			i = close + 1
			continue
		}
		switch ch {
		case '\\':
			if i+1 < end {
				r, size := c.char(i + 1)
				parts = append(parts, part{kind: partLiteral, c: r})
				i += 1 + size
				continue
			}
			parts = append(parts, part{kind: partLiteral, c: '\\'})
		case '*':
			// Two stars in a row match what one does.
			if n := len(parts); n == 0 || parts[n-1].kind != partStar {
				parts = append(parts, part{kind: partStar})
			}
		case '?':
			parts = append(parts, part{kind: partAny})
		case '[':
			if set, next, ok := parseBracket(p[:end], i, c.chars, c.mode&NoCase != 0); ok {
				parts = append(parts, part{kind: partSet, set: set})
				i = next
				continue
			}
			parts = append(parts, part{kind: partLiteral, c: '['})
		default:
			r, size := c.char(i)
			parts = append(parts, part{kind: partLiteral, c: r})
			i += size
			continue
		}
		i++
	}
	return parts
}

// isExtOp reports whether c starts a form of extglob before "(".
func isExtOp(c byte) bool {
	return c == '?' || c == '*' || c == '+' || c == '@' || c == '!'
}

// extScan returns the offsets of the "|" that separate the patterns of the
// form of extglob whose "(" is at the offset open, and the offset of the
// ")" that closes it, or -1, as glob_patscan of bash finds them in
// pat[:end]. It skips escapes. A "[" starts a bracket expression up to
// its "]", even one that is not valid, so in "*(a|b[)" no ")" closes the
// form.
func (c *compiler) extScan(open, end int) ([]int, int) {
	p := c.pat
	var bars []int
	pnest, bnest := 0, 0
	bfirst := -1
	for s := open + 1; s < end; s++ {
		switch p[s] {
		case '\\':
			s++
		case '[':
			if bnest == 0 {
				bfirst = s + 1
				if bfirst < end && (p[bfirst] == '!' || p[bfirst] == '^') {
					bfirst++
				}
				bnest++
			} else if s+1 < end && (p[s+1] == ':' || p[s+1] == '.' || p[s+1] == '=') {
				if t, ok := subBracket(p[:end], s+1); ok {
					s = t + 1
				}
			}
		case ']':
			if bnest > 0 && s != bfirst {
				bnest--
				bfirst = -1
			}
		case '(':
			if bnest == 0 {
				pnest++
			}
		case ')':
			if bnest == 0 {
				if pnest == 0 {
					return bars, s
				}
				pnest--
			}
		case '|':
			if bnest == 0 && pnest == 0 {
				bars = append(bars, s)
			}
		}
	}
	return nil, -1
}

// Match reports whether the whole of s matches pat.
func Match(pat, s string, mode Mode) bool {
	return Compile(pat, mode).Match(s)
}

// Match reports whether the whole of s matches the pattern.
func (p *Pattern) Match(s string) bool {
	if p.literal {
		return p.equal(s)
	}
	return p.reach(s, 0)[len(s)]
}

// equal reports whether s is the text of a literal pattern.
func (p *Pattern) equal(s string) bool {
	switch {
	case p.mode&NoCase == 0:
		return p.text == s
	case p.charsFor(s):
		return runeEqualFold(p.text, s)
	}
	return asciiEqualFold(p.text, s)
}

// charsFor reports whether the pattern matches s by characters of UTF-8,
// and not by bytes.
func (p *Pattern) charsFor(s string) bool {
	return p.chars && utf8.ValidString(s)
}

// Next returns the offset after the character at the offset i of s, as
// the pattern counts characters in s: one byte, or one UTF-8 sequence.
func (p *Pattern) Next(s string, i int) int {
	if p.charsFor(s) {
		_, size := utf8.DecodeRuneInString(s[i:])
		return i + size
	}
	return i + 1
}

// MatchPrefix returns the length of the shortest prefix of s that the
// pattern matches, or of the longest one when longest is true. The bool is
// false when no prefix matches.
func (p *Pattern) MatchPrefix(s string, longest bool) (int, bool) {
	ends := p.reach(s, 0)
	if longest {
		for j := len(s); j >= 0; j-- {
			if ends[j] {
				return j, true
			}
		}
		return 0, false
	}
	for j, ok := range ends {
		if ok {
			return j, true
		}
	}
	return 0, false
}

// MatchSuffix returns the offset of the shortest suffix of s that the
// pattern matches, or of the longest one when longest is true. The bool is
// false when no suffix matches. A suffix starts at a character.
func (p *Pattern) MatchSuffix(s string, longest bool) (int, bool) {
	chars := p.charsFor(s)
	if longest {
		for i := 0; i <= len(s); i++ {
			if (!chars || isStart(s, i)) && p.reach(s, i)[len(s)] {
				return i, true
			}
		}
		return 0, false
	}
	for i := len(s); i >= 0; i-- {
		if (!chars || isStart(s, i)) && p.reach(s, i)[len(s)] {
			return i, true
		}
	}
	return 0, false
}

// Find returns the first match of the pattern in s at or after the offset
// start: the match that starts first, and of those the longest, as bash
// finds the text that ${x/pattern/text} replaces. The bool is false when
// the pattern matches nowhere.
func (p *Pattern) Find(s string, start int) (int, int, bool) {
	chars := p.charsFor(s)
	for i := start; i <= len(s); i++ {
		if chars && !isStart(s, i) {
			continue
		}
		ends := p.reach(s, i)
		for j := len(s); j >= i; j-- {
			if ends[j] {
				return i, j, true
			}
		}
	}
	return 0, 0, false
}

// isStart reports whether the offset i of s starts a character of UTF-8,
// or is the end of s.
func isStart(s string, i int) bool {
	return i == len(s) || utf8.RuneStart(s[i])
}

// MatchName reports whether the name of a file matches the pattern, as
// bash matches a name that it reads from a directory. With period, a "."
// at the start of the name matches only a "." of the pattern. Without it,
// the names "." and ".." match only a "." of the pattern.
func (p *Pattern) MatchName(name string, period bool) bool {
	if p.literal {
		return p.equal(name)
	}
	m := matcher{s: name}
	if period {
		m.lead = name != "" && name[0] == '.'
	} else {
		m.lead = isDotName(name)
	}
	return p.reachWith(m, 0)[len(name)]
}

// isDotName reports whether name is "." or "..".
func isDotName(name string) bool {
	return name == "." || name == ".."
}

// MatchPath reports whether path matches the pattern, where "*", "?" and a
// bracket expression do not match a "/", as a pattern of GLOBIGNORE
// matches. A "*" at the end of the pattern still matches any text, as in
// bash.
func (p *Pattern) MatchPath(path string) bool {
	if p.literal {
		return p.equal(path)
	}
	return p.reachWith(matcher{s: path, slash: true}, 0)[len(path)]
}

// reach returns the set of offsets in s where a match of the pattern that
// starts at start can end.
func (p *Pattern) reach(s string, start int) []bool {
	return p.reachWith(matcher{s: s}, start)
}

// reachWith is reach with the matcher m, which holds the text.
func (p *Pattern) reachWith(m matcher, start int) []bool {
	from := make([]bool, len(m.s)+1)
	from[start] = true
	m.fold = p.mode&NoCase != 0
	parts := p.parts
	if p.charsFor(m.s) {
		m.chars = true
		parts = p.cparts
	}
	if m.slash && len(parts) > 0 && parts[len(parts)-1].kind == partStar {
		m.lastStar = &parts[len(parts)-1]
	}
	return m.seq(parts, from)
}

// matcher matches parts of a pattern against the text s.
type matcher struct {
	s    string
	fold bool
	// chars matches characters of UTF-8, and not bytes.
	chars bool
	// lead is true when "*", "?", a bracket expression and !(...) cannot
	// match at the start of the text, as for a name that starts with "."
	// in bash.
	lead bool
	// slash is true when "*", "?" and a bracket expression cannot match a
	// "/". lastStar is the "*" that ends the pattern, which can.
	slash    bool
	lastStar *part
}

// seq returns the offsets that the parts reach from the offsets in from.
func (m *matcher) seq(parts []part, from []bool) []bool {
	cur := from
	for i := range parts {
		cur = m.step(&parts[i], cur)
		if !anySet(cur) {
			return cur
		}
	}
	return cur
}

// step returns the offsets that the part pt reaches from the offsets in
// from.
func (m *matcher) step(pt *part, from []bool) []bool {
	s := m.s
	to := make([]bool, len(from))
	if pt.kind == partStar {
		on := false
		for i := range from {
			on = on || from[i] && (i > 0 || !m.lead)
			to[i] = on && (!m.chars || isStart(s, i))
			if m.slash && pt != m.lastStar && i < len(s) && s[i] == '/' {
				on = false
			}
		}
		return to
	}
	if pt.kind == partExt {
		m.ext(pt, from, to)
		return to
	}
	for i := 0; i < len(s); i++ {
		if !from[i] {
			continue
		}
		if pt.kind != partLiteral && (i == 0 && m.lead || m.slash && s[i] == '/') {
			continue
		}
		c, size := rune(s[i]), 1
		if m.chars && c >= utf8.RuneSelf {
			c, size = utf8.DecodeRuneInString(s[i:])
		}
		var ok bool
		switch pt.kind {
		case partLiteral:
			ok = m.eq(c, pt.c)
		case partAny:
			ok = true
		case partSet:
			if m.chars {
				ok = pt.set.hasRune(c)
			} else {
				ok = pt.set.hasByte(s[i])
			}
		}
		if ok {
			to[i+size] = true
		}
	}
	return to
}

// ext sets in to the offsets that a form of extglob reaches from the
// offsets in from.
func (m *matcher) ext(pt *part, from, to []bool) {
	switch pt.op {
	case '@':
		orInto(to, m.alts(pt.alts, from))
	case '?':
		orInto(to, from)
		orInto(to, m.alts(pt.alts, from))
	case '+':
		orInto(to, m.closure(pt.alts, m.alts(pt.alts, from)))
	case '*':
		orInto(to, m.closure(pt.alts, from))
	case '!':
		one := make([]bool, len(from))
		for i, ok := range from {
			if !ok || i == 0 && m.lead {
				continue
			}
			one[i] = true
			ends := m.alts(pt.alts, one)
			one[i] = false
			for j := i; j < len(from); j++ {
				if !ends[j] && (!m.chars || isStart(m.s, j)) {
					to[j] = true
				}
			}
		}
	}
}

// alts returns the offsets that any of the patterns alts reaches from the
// offsets in from.
func (m *matcher) alts(alts [][]part, from []bool) []bool {
	out := make([]bool, len(from))
	for _, alt := range alts {
		orInto(out, m.seq(alt, from))
	}
	return out
}

// closure returns the offsets that zero or more matches of the patterns
// alts reach from the offsets in from.
func (m *matcher) closure(alts [][]part, from []bool) []bool {
	reach := append([]bool(nil), from...)
	frontier := from
	for {
		next := m.alts(alts, frontier)
		added := false
		for i, ok := range next {
			if ok && !reach[i] {
				reach[i] = true
				added = true
			} else {
				next[i] = false
			}
		}
		if !added {
			return reach
		}
		frontier = next
	}
}

// eq reports whether the character a of the text matches the literal b.
// With fold, letters match in either case: ASCII letters for bytes, and
// any letter for characters of UTF-8, as towlower folds them in bash.
func (m *matcher) eq(a, b rune) bool {
	if a == b {
		return true
	}
	if !m.fold {
		return false
	}
	if m.chars {
		return unicode.ToLower(a) == unicode.ToLower(b)
	}
	return a < utf8.RuneSelf && b < utf8.RuneSelf && lower(byte(a)) == lower(byte(b))
}

// runeEqualFold reports whether a and b, which are valid UTF-8, are equal
// when each character is folded to lowercase.
func runeEqualFold(a, b string) bool {
	for a != "" && b != "" {
		ra, na := utf8.DecodeRuneInString(a)
		rb, nb := utf8.DecodeRuneInString(b)
		if ra != rb && unicode.ToLower(ra) != unicode.ToLower(rb) {
			return false
		}
		a, b = a[na:], b[nb:]
	}
	return a == b
}

// orInto sets in dst each offset that src holds.
func orInto(dst, src []bool) {
	for i, ok := range src {
		if ok {
			dst[i] = true
		}
	}
}

// anySet reports whether the set holds an offset.
func anySet(set []bool) bool {
	for _, ok := range set {
		if ok {
			return true
		}
	}
	return false
}

// lower returns the lowercase of an ASCII letter, and other bytes as they
// are.
func lower(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + 'a' - 'A'
	}
	return c
}

// asciiEqualFold reports whether a and b are equal when ASCII letters are
// folded to one case.
func asciiEqualFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		if lower(a[i]) != lower(b[i]) {
			return false
		}
	}
	return true
}

// specials are the bytes that Quote escapes: the bytes that are special in
// a pattern, with or without extglob, and "/", "-" and "^". A quoted "/"
// does not end a bracket expression of a word that names files, as in bash.
// In a bracket expression, a quoted "-" makes no range, and a quoted "^"
// does not negate, as in bash, where [a\-z] and ["a-z"] match a, - and z.
const specials = `*?[]\()|!+@/-^`

// Quote returns s with a backslash before each byte that is special in a
// pattern, so that the pattern matches s and nothing else.
func Quote(s string) string {
	if !strings.ContainsAny(s, specials) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if strings.IndexByte(specials, s[i]) >= 0 {
			b.WriteByte('\\')
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// Unescape returns pat with the backslash of each escape removed: the text
// that a pattern with no special part matches.
func Unescape(pat string) string {
	if !strings.Contains(pat, `\`) {
		return pat
	}
	var b strings.Builder
	for i := 0; i < len(pat); i++ {
		if pat[i] == '\\' && i+1 < len(pat) {
			i++
		}
		b.WriteByte(pat[i])
	}
	return b.String()
}

// HasMeta reports whether pat holds a special character of a pattern, as
// unquoted_glob_pattern_p of bash does: a "*" or a "?" with no backslash
// before it, a "[" with a "]" after it and no "/" between them, or with
// ExtGlob a form of extglob. A word that holds none names itself, and
// needs no filename expansion.
func HasMeta(pat string, mode Mode) bool {
	open := false
	for i := 0; i < len(pat); i++ {
		switch c := pat[i]; c {
		case '\\':
			i++
		case '*', '?':
			return true
		case '[':
			open = true
		case ']':
			if open {
				return true
			}
		case '/':
			open = false
		case '+', '@', '!':
			if mode&ExtGlob != 0 && i+1 < len(pat) && pat[i+1] == '(' {
				return true
			}
		}
	}
	return false
}
