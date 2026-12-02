package pattern

// This file ports strmatch of bash, in lib/glob/sm_loop.c: GMATCH,
// BRACKMATCH, PARSE_SUBBRACKET, PATSCAN, STRCOMPARE and EXTMATCH. The
// matcher of pattern.go does not take the flags FNM_PATHNAME and
// FNM_PERIOD of strmatch, whose rules depend on the order in which bash
// tries the parts of a pattern. So a pattern with PathName or Period is
// matched by this port, which follows the code of bash step by step. It
// keeps the result of each call of gmatch once a match takes many calls,
// so that no pattern takes exponential time.

import "strings"

// smFlags are the flags of strmatch that the port follows.
type smFlags uint8

// The flags of strmatch, as FNM_PATHNAME, FNM_PERIOD, FNM_EXTMATCH and
// FNM_CASEFOLD name them in bash.
const (
	fnmPathname smFlags = 1 << iota
	fnmPeriod
	fnmExtmatch
	fnmCasefold
)

// smKey names one call of gmatch.
type smKey struct {
	str, se, pat, pe int
	flags            smFlags
	ends             bool
}

// smEnd is where a match stopped at a "*", for the caller of gmatch to go
// on from there: the offset of the "*" in the pattern and the offset in
// the text. set is false when the match did not stop at a "*".
type smEnd struct {
	pat, str int
	set      bool
}

// smResult is the result of one call of gmatch.
type smResult struct {
	ok  bool
	end smEnd
}

// memoAfter is the number of calls of gmatch after which the matcher keeps
// the result of each call.
const memoAfter = 64

// smatcher matches a pattern against a text, as strmatch of bash does. A
// character of the pattern and of the text is a byte, or a character of
// the locale with chars.
type smatcher struct {
	pat, str []rune
	chars    bool
	calls    int
	memo     map[smKey]smResult
}

// strmatch reports whether the whole of s matches the pattern, as strmatch
// of bash does with the flags that mode gives.
func (p *Pattern) strmatch(s string, mode Mode) bool {
	m := &smatcher{}
	if p.charsFor(s) {
		m.chars = true
		m.pat, m.str = decodeRunes(p.src, p.mode), decodeRunes(s, p.mode)
	} else {
		m.pat, m.str = byteRunes(p.src), byteRunes(s)
	}
	var flags smFlags
	if mode&PathName != 0 {
		flags |= fnmPathname
	}
	if mode&Period != 0 {
		flags |= fnmPeriod
	}
	if mode&ExtGlob != 0 {
		flags |= fnmExtmatch
	}
	if mode&NoCase != 0 {
		flags |= fnmCasefold
	}
	return m.gmatch(0, len(m.str), 0, len(m.pat), nil, flags)
}

// decodeRunes returns the characters of s, which are valid characters of
// mode, as bash reads them for a match.
func decodeRunes(s string, mode Mode) []rune {
	var r []rune
	if mode.charMode() == Big5 {
		t := big5Text(s, true)
		for i := 0; i < len(s); i += int(t.sizes[i]) {
			r = append(r, t.runes[i])
		}
		return r
	}
	for i := 0; i < len(s); {
		c, size := DecodeRune(s[i:], mode)
		r = append(r, c)
		i += size
	}
	return r
}

// byteRunes returns the bytes of s, one rune for each.
func byteRunes(s string) []rune {
	r := make([]rune, len(s))
	for i := 0; i < len(s); i++ {
		r[i] = rune(s[i])
	}
	return r
}

// pc returns the character of the pattern at the offset i, or 0 past its
// end, as bash reads the NUL that ends a string.
func (m *smatcher) pc(i int) rune {
	if i < len(m.pat) {
		return m.pat[i]
	}
	return 0
}

// sc returns the character of the text at the offset i, or 0 past its
// end.
func (m *smatcher) sc(i int) rune {
	if i < len(m.str) {
		return m.str[i]
	}
	return 0
}

// fold returns c in lowercase with fnmCasefold: an ASCII letter for bytes,
// and any letter for characters, as FOLD of bash does.
func (m *smatcher) fold(c rune, flags smFlags) rune {
	if flags&fnmCasefold == 0 {
		return c
	}
	return (&charSet{chars: m.chars}).lower(c)
}

// leadDot reports whether the character at the offset n of the text is a
// "." that must be matched by a "." of the pattern under fnmPeriod: at the
// start of the text str, or after a "/" with fnmPathname.
func (m *smatcher) leadDot(sc rune, n, str int, flags smFlags) bool {
	return flags&fnmPeriod != 0 && sc == '.' &&
		(n == str || flags&fnmPathname != 0 && m.str[n-1] == '/')
}

// gmatch reports whether the text str[:se] matches the pattern
// pat[:pe], as GMATCH of bash does. With ends, a match stops at the
// first "*" of the pattern and sets ends.
func (m *smatcher) gmatch(str, se, pat, pe int, ends *smEnd, flags smFlags) bool {
	key := smKey{str: str, se: se, pat: pat, pe: pe, flags: flags, ends: ends != nil}
	if r, ok := m.memo[key]; ok {
		if ends != nil {
			*ends = r.end
		}
		return r.ok
	}
	m.calls++
	if m.memo == nil && m.calls > memoAfter {
		m.memo = make(map[smKey]smResult)
	}
	var end smEnd
	var ep *smEnd
	if ends != nil {
		ep = &end
	}
	ok := m.gmatchStep(str, se, pat, pe, ep, flags)
	if m.memo != nil {
		m.memo[key] = smResult{ok: ok, end: end}
	}
	if ends != nil {
		*ends = end
	}
	return ok
}

// gmatchStep is the body of gmatch.
func (m *smatcher) gmatchStep(str, se, pat, pe int, ends *smEnd, flags smFlags) bool {
	pathname := flags&fnmPathname != 0
	extmatch := flags&fnmExtmatch != 0
	p, n := pat, str
	for p < pe {
		c := m.fold(m.pc(p), flags)
		p++
		var sc rune
		if n < se {
			sc = m.str[n]
		}
		if extmatch && m.pc(p) == '(' && c < 0x80 && isExtOp(byte(c)) {
			// EXTMATCH matches the rest of the pattern.
			lflags := flags
			if n != str {
				lflags &^= fnmPeriod
			}
			return m.extmatch(c, n, se, p, pe, lflags)
		}
		switch c {
		case '?':
			if sc == 0 || pathname && sc == '/' || m.leadDot(sc, n, str, flags) {
				return false
			}
		case '\\':
			if p == pe && sc == '\\' && n+1 == se {
				break
			}
			if p == pe {
				return false
			}
			c = m.fold(m.pc(p), flags)
			p++
			if m.fold(sc, flags) != c {
				return false
			}
		case '*':
			if ends != nil {
				*ends = smEnd{pat: p - 1, str: n, set: true}
				return true
			}
			if m.leadDot(sc, n, str, flags) {
				return false
			}
			if p == pe {
				return true
			}
			// Many "*" and "?" in a row match as one "*", but each "?"
			// takes one character.
			c = m.pc(p)
			p++
			for c == '?' || c == '*' {
				switch {
				case pathname && sc == '/':
					return false
				case extmatch && c == '?' && m.pc(p) == '(':
					if m.extmatch(c, n, se, p, pe, flags) {
						return true
					}
					p = m.skipExt(p, pe, flags)
				case c == '?':
					if sc == 0 {
						return false
					}
					n++
					sc = m.sc(n)
					if n >= se {
						sc = 0
					}
				}
				if extmatch && c == '*' && m.pc(p) == '(' {
					for next := n; next < se; next++ {
						if m.extmatch(c, next, se, p, pe, flags) {
							return true
						}
					}
					p = m.skipExt(p, pe, flags)
				}
				if p == pe {
					break
				}
				c = m.pc(p)
				p++
			}
			if c == 0 {
				// The wildcards end the pattern. With fnmPathname, the
				// rest of the text cannot hold a "/".
				return !pathname || !m.slashIn(n, se)
			}
			if p == pe && (c == '?' || c == '*') {
				return true
			}
			if n == se && extmatch && (c == '!' || c == '?') && m.pc(p) == '(' {
				p--
				if m.extmatch(c, n, se, p, pe, flags) {
					return c != '!'
				}
				return c == '!'
			}
			if c == '/' && pathname {
				// The "*" matches up to the next "/" of the text.
				for n < se && m.str[n] != '/' {
					n++
				}
				return n < se && m.gmatch(n+1, se, p, pe, nil, flags)
			}
			// The general case tries the rest of the pattern at each
			// offset, up to a "/" with fnmPathname.
			endp := se
			if pathname {
				for i := n; i < se; i++ {
					if m.str[i] == '/' {
						endp = i
						break
					}
				}
			}
			c1 := c
			if c == '\\' {
				c1 = m.pc(p)
			}
			c1 = m.fold(c1, flags)
			p--
			var end smEnd
			for ; n < endp; n++ {
				if c != '[' && m.fold(m.str[n], flags) != c1 &&
					(!extmatch || m.pc(p+1) != '(' && !strings.ContainsRune("?*+@!", m.pc(p))) {
					continue
				}
				if m.gmatch(n, se, p, pe, &end, flags&^fnmPeriod) {
					if !end.set {
						return true
					}
					break
				}
			}
			if !end.set {
				return false
			}
			// The rest matched up to a later "*", which takes over, so
			// that no match goes back to this "*".
			p, n = end.pat, end.str
			continue
		case '[':
			if sc == 0 || n == se || m.leadDot(sc, n, str, flags) || sc == '/' && pathname {
				return false
			}
			next, ok := m.brackmatch(p, sc, flags)
			if !ok {
				return false
			}
			p = next
		default:
			if c != m.fold(sc, flags) {
				return false
			}
		}
		n++
	}
	return n == se
}

// skipExt returns the offset after the form of extglob whose "(" is at
// the offset p, or pe when the form does not close.
func (m *smatcher) skipExt(p, pe int, flags smFlags) int {
	if next := m.patscan(p+1, pe, 0, flags); next >= 0 {
		return next
	}
	return pe
}

// slashIn reports whether the text str[n:se] holds a "/".
func (m *smatcher) slashIn(n, se int) bool {
	for i := n; i < se; i++ {
		if m.str[i] == '/' {
			return true
		}
	}
	return false
}

// parseSubbracket returns the offset of the ".]", "=]" or ":]" that ends
// the symbol, equivalence class or class whose ".", "=" or ":" is at the
// offset p, as PARSE_SUBBRACKET of bash does. A "/" ends the search with
// fnmPathname.
func (m *smatcher) parseSubbracket(p int, flags smFlags) (int, bool) {
	typ := m.pc(p)
	for {
		p++
		c := m.pc(p)
		if c == 0 || c == '/' && flags&fnmPathname != 0 || typ != '.' && c == ']' {
			return 0, false
		}
		if c == typ && m.pc(p+1) == ']' {
			return p, true
		}
	}
}

// collsym returns the character that the name pat[p:end] of a collating
// symbol or of an equivalence class names, as collsym of bash does.
func (m *smatcher) collsym(p, end int) rune {
	name := m.pat[p:end]
	var b strings.Builder
	for _, c := range name {
		if c >= 0x80 {
			b.Reset()
			break
		}
		b.WriteByte(byte(c))
	}
	if c, ok := collatingNames[b.String()]; ok && b.Len() == len(name) {
		return rune(c)
	}
	if len(name) == 1 {
		return name[0]
	}
	if m.chars {
		return invalidChar
	}
	// bash keeps the invalid character in an unsigned char.
	return 0xff
}

// cclass reports whether c is in the class name, as is_cclass of bash
// does. A name that is not a class holds no character.
func (m *smatcher) cclass(c rune, name string) bool {
	if !validClass(name) {
		return false
	}
	return (&charSet{chars: m.chars}).inClass(name, c)
}

// brackmatch matches the character test against the bracket expression
// whose "[" is before the offset p, as BRACKMATCH of bash does. It returns
// the offset after the expression, and false when test does not match.
// Under fnmPathname, a "/" in the expression makes the "[" a literal
// character, so that only a "[" matches it and the match goes on at p.
func (m *smatcher) brackmatch(p int, test rune, flags smFlags) (int, bool) {
	pathname := flags&fnmPathname != 0
	orig := test
	test = m.fold(orig, flags)
	savep := p
	literal := func() (int, bool) {
		if test == '[' {
			return savep, true
		}
		return 0, false
	}
	// stop reports whether c ends the expression with no "]".
	stop := func(c rune) bool {
		return c == 0 || c == '/' && pathname
	}
	not := m.pc(p) == '!' || m.pc(p) == '^'
	if not {
		p++
	}
	c := m.pc(p)
	p++
	matched := false
	for !matched {
		cstart, cend := c, c
		if c == '[' && (m.pc(p) == '=' || m.pc(p) == ':') {
			if end, ok := m.parseSubbracket(p, flags); ok {
				var hit bool
				if m.pc(p) == '=' {
					// In the C locale, a character is equal only to
					// itself.
					hit = test == m.fold(m.collsym(p+1, end), flags)
				} else {
					hit = m.cclass(orig, Unescape(m.text(p+1, end)))
				}
				p = end + 2
				if hit {
					p++
					matched = true
					break
				}
				c = m.pc(p)
				p++
				if stop(c) {
					return literal()
				}
				if c == ']' {
					break
				}
				c = m.fold(c, flags)
				continue
			}
		}
		if c == '[' && m.pc(p) == '.' {
			if end, ok := m.parseSubbracket(p, flags); ok {
				cstart = m.collsym(p+1, end)
				p = end + 2
			}
		}
		if c == '\\' {
			if stop(m.pc(p)) {
				return literal()
			}
			cstart = m.pc(p)
			p++
		}
		cstart = m.fold(cstart, flags)
		cend = cstart
		isrange := false
		if stop(c) {
			return literal()
		}
		c = m.fold(m.pc(p), flags)
		p++
		if stop(c) {
			return literal()
		}
		if c == '-' && m.pc(p) != ']' {
			cend = m.pc(p)
			p++
			if cend == '\\' {
				cend = m.pc(p)
				p++
			}
			if stop(cend) {
				return literal()
			}
			if cend == '[' && m.pc(p) == '.' {
				if end, ok := m.parseSubbracket(p, flags); ok {
					cend = m.collsym(p+1, end)
					p = end + 2
				}
			}
			cend = m.fold(cend, flags)
			c = m.pc(p)
			p++
			if cstart > cend {
				// A range whose end comes first matches nothing, and the
				// rest of the expression still counts.
				if c == ']' {
					break
				}
				c = m.fold(c, flags)
				continue
			}
			isrange = true
		}
		if !isrange && test == cstart || isrange && test >= cstart && test <= cend {
			matched = true
			break
		}
		if c == ']' {
			break
		}
	}
	if !matched {
		if not {
			return p, true
		}
		return 0, false
	}
	// Skip the rest of the expression that already matched.
	p--
	c = m.pc(p)
	for {
		if stop(c) {
			return literal()
		}
		c = m.pc(p)
		p++
		if c == '[' && (m.pc(p) == '=' || m.pc(p) == ':' || m.pc(p) == '.') {
			if end, ok := m.parseSubbracket(p, flags); ok {
				p = end + 2
			}
		} else if c == ']' {
			break
		} else if c == '\\' {
			if stop(m.pc(p)) {
				return literal()
			}
			p++
		}
	}
	if not {
		return 0, false
	}
	return p, true
}

// text returns the pattern from the offset i to end as a string.
func (m *smatcher) text(i, end int) string {
	if m.chars {
		return string(m.pat[i:end])
	}
	b := make([]byte, 0, end-i)
	for _, c := range m.pat[i:end] {
		b = append(b, byte(c))
	}
	return string(b)
}

// patscan returns the offset after the delimiter that ends the part of the
// pattern from the offset s, or -1, as PATSCAN of bash does. With delim 0,
// the part ends at the ")" that closes a form of extglob. With "|", it
// also ends at a "|" outside any parentheses. It never goes past end, and
// skips bracket expressions and escapes.
func (m *smatcher) patscan(s, end int, delim rune, flags smFlags) int {
	if s == end {
		return -1
	}
	pnest, bnest := 0, 0
	bfirst := -1
	skip := false
	for ; m.pc(s) != 0; s++ {
		if s >= end {
			return s
		}
		if skip {
			skip = false
			continue
		}
		switch m.pc(s) {
		case '\\':
			skip = true
		case '[':
			if bnest == 0 {
				bfirst = s + 1
				if c := m.pc(bfirst); c == '!' || c == '^' {
					bfirst++
				}
				bnest++
			} else if c := m.pc(s + 1); c == ':' || c == '.' || c == '=' {
				if t, ok := m.parseSubbracket(s+1, flags); ok {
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
				pnest--
				if pnest < 0 {
					return s + 1
				}
			}
		case '|':
			if bnest == 0 && pnest == 0 && delim == '|' {
				return s + 1
			}
		}
	}
	return -1
}

// strcompare reports whether the pattern pat[p:pe] is the text
// str[s:se], as STRCOMPARE of bash finds it in the C locale.
func (m *smatcher) strcompare(p, pe, s, se int) bool {
	if pe-p != se-s {
		return false
	}
	for i := range pe - p {
		if m.pc(p+i) != m.str[s+i] {
			return false
		}
	}
	return true
}

// extmatch matches the text str[s:se] against the form of extglob with
// the operator xc whose "(" is at the offset p, and the rest of the
// pattern up to pe, as EXTMATCH of bash does.
func (m *smatcher) extmatch(xc rune, s, se, p, pe int, flags smFlags) bool {
	open := p
	if m.pc(p) == '(' {
		open++
	}
	prest := m.patscan(open, pe, 0, flags)
	if prest < 0 {
		// A form that does not close is compared with the text as it is.
		return m.strcompare(p-1, pe, s, se)
	}
	// after returns the flags for a match that starts at the offset
	// srest: past the start of the text, a "." needs no "." of the
	// pattern.
	after := func(srest int) smFlags {
		if srest > s {
			return flags &^ fnmPeriod
		}
		return flags
	}
	switch xc {
	case '+', '*':
		if xc == '*' && m.gmatch(s, se, prest, pe, nil, flags) {
			return true
		}
		for psub := p + 1; ; {
			pnext := m.patscan(psub, pe, '|', flags)
			if pnext < 0 {
				return false
			}
			for srest := s; srest <= se; srest++ {
				if !m.gmatch(s, srest, psub, pnext-1, nil, flags) {
					continue
				}
				xflags := after(srest)
				if m.gmatch(srest, se, prest, pe, nil, xflags) ||
					s != srest && m.gmatch(srest, se, p-1, pe, nil, xflags) {
					return true
				}
			}
			if pnext == prest {
				break
			}
			psub = pnext
		}
		return false
	case '?', '@':
		if xc == '?' && m.gmatch(s, se, prest, pe, nil, flags) {
			return true
		}
		for psub := p + 1; ; {
			pnext := m.patscan(psub, pe, '|', flags)
			if pnext < 0 {
				return false
			}
			srest := s
			if prest == pe {
				srest = se
			}
			for ; srest <= se; srest++ {
				if m.gmatch(s, srest, psub, pnext-1, nil, flags) &&
					m.gmatch(srest, se, prest, pe, nil, after(srest)) {
					return true
				}
			}
			if pnext == prest {
				break
			}
			psub = pnext
		}
		return false
	case '!':
		for srest := s; srest <= se; srest++ {
			m1 := false
			for psub := p + 1; ; {
				pnext := m.patscan(psub, pe, '|', flags)
				if pnext < 0 {
					return false
				}
				if m1 = m.gmatch(s, srest, psub, pnext-1, nil, flags); m1 {
					break
				}
				if pnext == prest {
					break
				}
				psub = pnext
			}
			if m1 {
				continue
			}
			// A text that starts with a "." does not match, even for
			// a negation, when a "." must be matched by a ".".
			if flags&fnmPeriod != 0 && m.sc(s) == '.' {
				return false
			}
			if m.gmatch(srest, se, prest, pe, nil, after(srest)) {
				return true
			}
		}
		return false
	}
	return false
}
