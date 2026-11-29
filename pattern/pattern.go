package pattern

// This file ports src/pattern.rs of brush-parser and the matching of
// src/patterns.rs of brush-core. brush turns a pattern into a regular
// expression. This file reads the pattern into a list of parts and matches
// the parts by hand, as bash does.

import "strings"

// Mode selects how a pattern is read and matched.
type Mode uint

const (
	// ExtGlob reads the forms ?(...), *(...), +(...), @(...) and !(...),
	// as shopt -s extglob does.
	ExtGlob Mode = 1 << iota
	// NoCase matches a letter in either case, as shopt -s nocasematch and
	// nocaseglob do.
	NoCase
)

// kind is the kind of a part of a pattern.
type kind uint8

// The kinds of part.
const (
	// partLiteral matches one byte.
	partLiteral kind = iota
	// partAny is "?", which matches any byte.
	partAny
	// partStar is "*", which matches any text.
	partStar
	// partSet is a bracket expression, which matches one byte of a set.
	partSet
	// partExt is a form of extglob.
	partExt
)

// part is a part of a compiled pattern.
type part struct {
	kind kind
	// c is the byte of a literal.
	c byte
	// set is the set of a bracket expression.
	set *byteSet
	// op is the operator of a form of extglob: '?', '*', '+', '@' or '!'.
	op byte
	// alts are the patterns of a form of extglob.
	alts [][]part
}

// Pattern is a compiled pattern.
type Pattern struct {
	parts []part
	mode  Mode
	// literal is true when the pattern holds only literal bytes. Then text
	// holds them.
	literal bool
	text    string
}

// Compile reads the pattern pat. It never fails: text that starts no valid
// form matches itself, as in bash.
func Compile(pat string, mode Mode) *Pattern {
	c := &compiler{pat: pat, mode: mode}
	parts := c.seq(0, len(pat))
	p := &Pattern{parts: parts, mode: mode, literal: true}
	var b strings.Builder
	for _, pt := range parts {
		if pt.kind != partLiteral {
			p.literal = false
			break
		}
		b.WriteByte(pt.c)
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
}

// seq reads the parts of pat[start:end].
func (c *compiler) seq(start, end int) []part {
	var parts []part
	p := c.pat
	for i := start; i < end; {
		ch := p[i]
		if c.mode&ExtGlob != 0 && isExtOp(ch) && i+1 < end && p[i+1] == '(' {
			if close := c.closeParen(i+1, end); close >= 0 {
				var alts [][]part
				from := i + 2
				for _, bar := range c.bars(from, close) {
					alts = append(alts, c.seq(from, bar))
					from = bar + 1
				}
				alts = append(alts, c.seq(from, close))
				parts = append(parts, part{kind: partExt, op: ch, alts: alts})
				i = close + 1
				continue
			}
		}
		switch ch {
		case '\\':
			if i+1 < end {
				parts = append(parts, part{kind: partLiteral, c: p[i+1]})
				i += 2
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
			if set, next, ok := parseBracket(p[:end], i, c.mode&NoCase != 0); ok {
				parts = append(parts, part{kind: partSet, set: set})
				i = next
				continue
			}
			parts = append(parts, part{kind: partLiteral, c: '['})
		default:
			parts = append(parts, part{kind: partLiteral, c: ch})
		}
		i++
	}
	return parts
}

// isExtOp reports whether c starts a form of extglob before "(".
func isExtOp(c byte) bool {
	return c == '?' || c == '*' || c == '+' || c == '@' || c == '!'
}

// closeParen returns the offset of the ")" that closes the "(" at open, or
// -1. It skips escapes and bracket expressions, and counts nested
// parentheses.
func (c *compiler) closeParen(open, end int) int {
	p := c.pat
	depth := 0
	for i := open; i < end; i++ {
		switch p[i] {
		case '\\':
			i++
		case '[':
			if _, next, ok := parseBracket(p[:end], i, false); ok {
				i = next - 1
			}
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// bars returns the offsets of the "|" in pat[start:end] that separate the
// patterns of a form of extglob, outside nested parentheses.
func (c *compiler) bars(start, end int) []int {
	p := c.pat
	var out []int
	depth := 0
	for i := start; i < end; i++ {
		switch p[i] {
		case '\\':
			i++
		case '[':
			if _, next, ok := parseBracket(p[:end], i, false); ok {
				i = next - 1
			}
		case '(':
			depth++
		case ')':
			depth--
		case '|':
			if depth == 0 {
				out = append(out, i)
			}
		}
	}
	return out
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
	if p.mode&NoCase != 0 {
		return asciiEqualFold(p.text, s)
	}
	return p.text == s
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
// false when no suffix matches.
func (p *Pattern) MatchSuffix(s string, longest bool) (int, bool) {
	if longest {
		for i := 0; i <= len(s); i++ {
			if p.reach(s, i)[len(s)] {
				return i, true
			}
		}
		return 0, false
	}
	for i := len(s); i >= 0; i-- {
		if p.reach(s, i)[len(s)] {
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
	for i := start; i <= len(s); i++ {
		ends := p.reach(s, i)
		for j := len(s); j >= i; j-- {
			if ends[j] {
				return i, j, true
			}
		}
	}
	return 0, 0, false
}

// reach returns the set of offsets in s where a match of the pattern that
// starts at start can end.
func (p *Pattern) reach(s string, start int) []bool {
	from := make([]bool, len(s)+1)
	from[start] = true
	m := matcher{s: s, fold: p.mode&NoCase != 0}
	return m.seq(p.parts, from)
}

// matcher matches parts of a pattern against the text s.
type matcher struct {
	s    string
	fold bool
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
	switch pt.kind {
	case partLiteral:
		for i := 0; i < len(s); i++ {
			if from[i] && m.eq(s[i], pt.c) {
				to[i+1] = true
			}
		}
	case partAny:
		for i := 0; i < len(s); i++ {
			if from[i] {
				to[i+1] = true
			}
		}
	case partSet:
		for i := 0; i < len(s); i++ {
			if from[i] && pt.set.has(s[i]) {
				to[i+1] = true
			}
		}
	case partStar:
		on := false
		for i := range from {
			on = on || from[i]
			to[i] = on
		}
	case partExt:
		m.ext(pt, from, to)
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
			if !ok {
				continue
			}
			one[i] = true
			ends := m.alts(pt.alts, one)
			one[i] = false
			for j := i; j < len(from); j++ {
				if !ends[j] {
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

// eq reports whether the byte a of the text matches the literal b.
func (m *matcher) eq(a, b byte) bool {
	if a == b {
		return true
	}
	return m.fold && lower(a) == lower(b)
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

// upper returns the uppercase of an ASCII letter, and other bytes as they
// are.
func upper(c byte) byte {
	if c >= 'a' && c <= 'z' {
		return c - ('a' - 'A')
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
// a pattern, with or without extglob.
const specials = `*?[]\()|!+@`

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

// HasMeta reports whether pat holds a part that is not literal: a "*" or a
// "?" with no backslash before it, a "[" that starts a bracket expression,
// or with ExtGlob a form of extglob. A word that holds no such part names
// itself, and needs no filename expansion.
func HasMeta(pat string, mode Mode) bool {
	for i := 0; i < len(pat); i++ {
		switch c := pat[i]; c {
		case '\\':
			i++
		case '*', '?':
			return true
		case '[':
			if _, _, ok := parseBracket(pat, i, false); ok {
				return true
			}
		case '+', '@', '!':
			if mode&ExtGlob != 0 && i+1 < len(pat) && pat[i+1] == '(' {
				return true
			}
		}
	}
	return false
}
