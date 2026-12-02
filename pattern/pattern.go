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
	// PathName matches as strmatch of bash does with FNM_PATHNAME: "*",
	// "?" and a bracket expression do not match a "/", and a bracket
	// expression that holds a "/" is not one, so that its "[" matches
	// only a "[". The rules follow the order in which bash tries the
	// parts of a pattern, as in lib/glob/sm_loop.c. So "*" at the end
	// of a pattern matches a "/", and "*@(/)" never matches one. It
	// changes Match only.
	PathName
	// Period matches as strmatch of bash does with FNM_PERIOD: a "." at
	// the start of the text, or after a "/" with PathName, matches only
	// a "." of the pattern. It changes Match only.
	Period
	// Big5 matches characters of Big5, as bash does in a Big5 locale such
	// as zh_TW.big5, as UTF8 does for UTF-8. A character of Big5 is
	// matched as its Unicode code point, as the C library of bash sees
	// it. UTF8 wins when both are set.
	Big5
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
	// partNone matches nothing.
	partNone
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
	// chars is true when the pattern can match characters of the locale,
	// UTF-8 or Big5. Then cparts match them.
	chars  bool
	cparts []part
	mode   Mode
	// literal is true when the pattern holds only literal characters.
	// Then text holds them.
	literal bool
	text    string
	// src is the pattern as it was written.
	src string
}

// Compile reads the pattern pat. It never fails: text that starts no valid
// form matches itself, as in bash.
func Compile(pat string, mode Mode) *Pattern {
	p := &Pattern{mode: mode, literal: true, src: pat}
	p.parts = endBackslash(pat, (&compiler{pat: pat, mode: mode}).seq(0, len(pat)))
	if cm := mode.charMode(); cm != 0 && ValidString(pat, cm) {
		p.chars = true
		c := &compiler{pat: pat, mode: mode, chars: true}
		if cm == Big5 {
			c.text = big5Text(pat, true)
		}
		p.cparts = endBackslash(pat, c.seq(0, len(pat)))
	}
	var b strings.Builder
	for _, pt := range p.parts {
		if pt.kind != partLiteral {
			p.literal = false
			break
		}
		b.WriteByte(byte(pt.c))
	}
	if p.literal && p.chars && mode.charMode() == Big5 && !isASCII(pat) {
		// A trail byte of Big5 can be a special byte, so the bytes and
		// the characters of the pattern can read different parts.
		p.literal = false
	}
	if p.literal {
		p.text = b.String()
	}
	return p
}

// endBackslash returns the parts of the pattern pat. When pat ends with a
// "\" that escapes nothing after a run of "*" and "?" that holds a "*",
// the pattern matches nothing, as in bash: after a "*", bash compares the
// text with the character that the "\" escapes, which is the NUL at the
// end of the pattern.
func endBackslash(pat string, parts []part) []part {
	n := len(parts)
	if n < 2 || !strings.HasSuffix(pat, `\`) || parts[n-1].kind != partLiteral || parts[n-1].c != '\\' {
		return parts
	}
	// An odd number of "\" at the end leaves the last one alone.
	k := len(pat) - len(strings.TrimRight(pat, `\`))
	if k%2 == 0 {
		return parts
	}
	star := false
	for i := n - 2; i >= 0 && (parts[i].kind == partStar || parts[i].kind == partAny); i-- {
		star = star || parts[i].kind == partStar
	}
	if !star {
		return parts
	}
	return append(parts[:n-1:n-1], part{kind: partNone})
}

// compiler reads a pattern into parts.
type compiler struct {
	pat  string
	mode Mode
	// chars reads characters of the locale, and not bytes. text holds
	// the characters of a pattern of Big5.
	chars bool
	text  *charText
}

// char returns the character at the offset i of the pattern, and its
// length.
func (c *compiler) char(i int) (rune, int) {
	if c.text != nil {
		return c.text.runes[i], int(c.text.sizes[i])
	}
	if c.chars {
		return DecodeRune(c.pat[i:], c.mode)
	}
	return rune(c.pat[i]), 1
}

// charMode returns the mode of the characters that the compiler reads, or
// 0 for bytes.
func (c *compiler) charMode() Mode {
	if c.chars {
		return c.mode.charMode()
	}
	return 0
}

// decoder returns the function that reads the character at an offset of
// the pattern, or nil when the compiler reads bytes.
func (c *compiler) decoder() func(int) (rune, int) {
	if !c.chars {
		return nil
	}
	return c.char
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
			if set, next, ok := parseBracket(p[:end], i, c.charMode(), c.decoder(), c.mode&NoCase != 0); ok {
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
	big5 := c.text != nil
	for s := open + 1; s < end; s++ {
		if big5 && p[s] >= utf8.RuneSelf {
			// The trail byte of a character of Big5 is not special.
			s += int(c.text.sizes[s]) - 1
			continue
		}
		switch p[s] {
		case '\\':
			s++
			if big5 && s < end && p[s] >= utf8.RuneSelf {
				s += int(c.text.sizes[s]) - 1
			}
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
	if p.mode&(PathName|Period) != 0 {
		return p.strmatch(s, p.mode)
	}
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
		return runeEqualFold(p.text, s, p.mode)
	}
	return asciiEqualFold(p.text, s)
}

// charsFor reports whether the pattern matches s by characters of the
// locale, and not by bytes.
func (p *Pattern) charsFor(s string) bool {
	return p.chars && ValidString(s, p.mode)
}

// textFor returns the matcher for the text s: by bytes, or by the
// characters of the locale when the pattern and s allow it. With split, a
// text of Big5 is read as bash reads the text of a match, as big5Text
// says.
func (p *Pattern) textFor(s string, split bool) matcher {
	m := matcher{s: s, fold: p.mode&NoCase != 0}
	if !p.charsFor(s) {
		return m
	}
	m.chars = true
	if p.mode.charMode() == Big5 {
		m.text = big5Text(s, split)
	}
	return m
}

// isStart reports whether a character starts at the offset i of the text
// of m, or i is its end.
func (m *matcher) isStart(i int) bool {
	switch {
	case !m.chars:
		return true
	case m.text != nil:
		return m.text.start(i)
	}
	return i == len(m.s) || utf8.RuneStart(m.s[i])
}

// Next returns the offset after the character at the offset i of s, as
// the pattern counts characters in s: one byte, or one UTF-8 sequence.
func (p *Pattern) Next(s string, i int) int {
	if p.charsFor(s) {
		_, size := DecodeRune(s[i:], p.mode)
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
	m := p.textFor(s, true)
	if longest {
		for i := 0; i <= len(s); i++ {
			if m.isStart(i) && p.reachWith(m, i)[len(s)] {
				return i, true
			}
		}
		return 0, false
	}
	for i := len(s); i >= 0; i-- {
		if m.isStart(i) && p.reachWith(m, i)[len(s)] {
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
	// bash reads the text of ${x/pattern/text} whole, and does not split
	// it as big5Text says.
	m := p.textFor(s, false)
	for i := start; i <= len(s); i++ {
		if !m.isStart(i) {
			continue
		}
		ends := p.reachWith(m, i)
		for j := len(s); j >= i; j-- {
			if ends[j] {
				return i, j, true
			}
		}
	}
	return 0, 0, false
}

// MatchName reports whether the name of a file matches the pattern, as
// bash matches a name that it reads from a directory. With period, a "."
// at the start of the name matches only a "." of the pattern. Without it,
// the names "." and ".." match only a "." of the pattern.
func (p *Pattern) MatchName(name string, period bool) bool {
	if p.literal {
		return p.equal(name)
	}
	m := p.textFor(name, true)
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

// MatchPath reports whether path matches the pattern as a pattern of
// GLOBIGNORE matches, which is Match with [PathName]: "*", "?" and a
// bracket expression do not match a "/". A "*" at the end of the pattern
// still matches any text, as in bash.
func (p *Pattern) MatchPath(path string) bool {
	return p.strmatch(path, p.mode|PathName)
}

// reach returns the set of offsets in s where a match of the pattern that
// starts at start can end.
func (p *Pattern) reach(s string, start int) []bool {
	return p.reachWith(p.textFor(s, true), start)
}

// reachWith is reach with the matcher m, which textFor made for the text.
func (p *Pattern) reachWith(m matcher, start int) []bool {
	from := make([]bool, len(m.s)+1)
	from[start] = true
	parts := p.parts
	if m.chars {
		parts = p.cparts
	}
	return m.seq(parts, from)
}

// matcher matches parts of a pattern against the text s.
type matcher struct {
	s    string
	fold bool
	// chars matches characters of the locale, and not bytes: of UTF-8,
	// or of Big5 when text holds them.
	chars bool
	text  *charText
	// lead is true when "*", "?", a bracket expression and !(...) cannot
	// match at the start of the text, as for a name that starts with "."
	// in bash.
	lead bool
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
			to[i] = on && m.isStart(i)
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
		if pt.kind != partLiteral && i == 0 && m.lead {
			continue
		}
		c, size := rune(s[i]), 1
		if m.text != nil {
			c, size = m.text.runes[i], int(m.text.sizes[i])
		} else if m.chars && c >= utf8.RuneSelf {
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
				if !ends[j] && m.isStart(j) {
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

// runeEqualFold reports whether a and b, which are valid characters of
// mode, are equal when each character is folded to lowercase.
func runeEqualFold(a, b string, mode Mode) bool {
	for a != "" && b != "" {
		ra, na := DecodeRune(a, mode)
		rb, nb := DecodeRune(b, mode)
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
	big5 := mode.charMode() == Big5 && !isASCII(pat) && ValidString(pat, Big5)
	open := false
	for i := 0; i < len(pat); i++ {
		if big5 && pat[i] >= utf8.RuneSelf {
			// The trail byte of a character of Big5 is not special.
			_, size := decodeBig5(pat[i:])
			i += size - 1
			continue
		}
		switch c := pat[i]; c {
		case '\\':
			i++
			if big5 && i < len(pat) && pat[i] >= utf8.RuneSelf {
				_, size := decodeBig5(pat[i:])
				i += size - 1
			}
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
