// Package fnmatch matches a text with a pattern of the shell, as fnmatch(3) of
// glibc does in a locale of UTF-8 (D108).
//
// The module pattern of hail matches as bash does, which has a matcher of its
// own. So tmux keeps this one (W285). Only here does ?? match an é, does a \ at
// the end of a pattern match nothing, and does a class that does not exist spoil
// its bracket expression. TestThePatternsOfBashDiffer holds the cases.
package fnmatch

import (
	"unicode"
	"unicode/utf8"
)

// Match reports whether pattern matches all of text. A star matches a slash
// and a period too, because tmux passes no flag for paths. With fold, a
// letter matches in either case, as FNM_CASEFOLD does.
func Match(pattern, text string, fold bool) bool {
	if utf8.ValidString(pattern) && utf8.ValidString(text) {
		m := matcher{fold: fold, pattern: []rune(pattern), text: []rune(text)}
		if m.match() {
			return true
		}
	}
	// glibc then tries again byte by byte, so ?? matches an é too.
	m := matcher{fold: fold, bytes: true, pattern: bytesOf(pattern), text: bytesOf(text)}
	return m.match()
}

func bytesOf(s string) []rune {
	r := make([]rune, len(s))
	for i := range len(s) {
		r[i] = rune(s[i])
	}
	return r
}

type matcher struct {
	pattern, text []rune
	fold          bool
	bytes         bool
}

// match goes back only to the last star, because an earlier star can match
// nothing that the last one cannot. So the time is at most the product of
// the two lengths.
func (m *matcher) match() bool {
	p, t := 0, 0
	star, from := -1, 0
	for {
		if p < len(m.pattern) && m.pattern[p] == '*' {
			p++
			star, from = p, t
			continue
		}
		if p == len(m.pattern) && t == len(m.text) {
			return true
		}
		if p < len(m.pattern) && t < len(m.text) {
			if next, ok := m.one(p, m.text[t]); ok {
				p, t = next, t+1
				continue
			}
		}
		if star < 0 || from >= len(m.text) {
			return false
		}
		from++
		p, t = star, from
	}
}

// one matches the character c with the part of the pattern at p, and returns
// where the next part starts.
func (m *matcher) one(p int, c rune) (int, bool) {
	switch m.pattern[p] {
	case '?':
		return p + 1, true
	case '[':
		if next, in, ok := m.bracket(p+1, c); ok {
			return next, in
		}
		// A bracket with no end is an ordinary character.
	case '\\':
		if p+1 == len(m.pattern) {
			return p, false
		}
		p++
	}
	return p + 1, m.lower(m.pattern[p]) == m.lower(c)
}

func (m *matcher) lower(c rune) rune {
	switch {
	case !m.fold, m.bytes && c >= utf8.RuneSelf:
		return c
	}
	return unicode.ToLower(c)
}

// bracket matches c with the bracket expression whose content starts at p. It
// returns the place after the expression and whether c is in it. ok is false
// when the expression has no end.
func (m *matcher) bracket(p int, c rune) (next int, in, ok bool) {
	at := func(i int) rune {
		if i < len(m.pattern) {
			return m.pattern[i]
		}
		return 0
	}
	not := at(p) == '!' || at(p) == '^'
	if not {
		p++
	}
	fc := m.lower(c)
	valid := true
	for first := true; ; first = false {
		if p >= len(m.pattern) {
			return 0, false, false
		}
		if m.pattern[p] == ']' && !first {
			return p + 1, valid && in != not, true
		}
		if m.pattern[p] == '[' && at(p+1) == ':' {
			if name, end := m.class(p + 2); end > 0 {
				is, known := classes[name]
				valid = valid && (known || in)
				in = in || known && m.is(is, c)
				p = end
				continue
			}
		}
		same := m.pattern[p] == '[' && at(p+1) == '='
		low, end, good := m.element(p)
		if end == 0 {
			return 0, false, false
		}
		if same && end > p+1 {
			// glibc does not fold the case of [=x=].
			in, valid, p = in || low == c, valid && (good || in), end
			continue
		}
		valid = valid && (good || in)
		p = end
		high := low
		if at(p) == '-' && p+1 < len(m.pattern) && at(p+1) != ']' {
			high, end, good = m.element(p + 1)
			if end == 0 {
				return 0, false, false
			}
			valid = valid && (good || in)
			p = end
		}
		in = in || m.lower(low) <= fc && fc <= m.lower(high)
	}
}

// element reads one character of a bracket expression, which can be [.x.] or
// [=x=]. It returns the place after it, or 0 when the pattern ends. good is
// false for a name of more than one character, which UTF-8 does not have.
func (m *matcher) element(p int) (c rune, next int, good bool) {
	switch m.pattern[p] {
	case '\\':
		if p+1 >= len(m.pattern) {
			return 0, 0, false
		}
		return m.pattern[p+1], p + 2, true
	case '[':
		if p+1 >= len(m.pattern) || m.pattern[p+1] != '.' && m.pattern[p+1] != '=' {
			break
		}
		for i := p + 2; i+1 < len(m.pattern); i++ {
			if m.pattern[i] == m.pattern[p+1] && m.pattern[i+1] == ']' && i > p+2 {
				return m.pattern[p+2], i + 2, i == p+3
			}
		}
	}
	return m.pattern[p], p + 1, true
}

// class reads the name of a class such as [:alpha:] and returns the place
// after it, or 0 when there is no such name.
func (m *matcher) class(p int) (string, int) {
	for i := p; i+1 < len(m.pattern); i++ {
		switch c := m.pattern[i]; {
		case c == ':' && m.pattern[i+1] == ']':
			return string(m.pattern[p:i]), i + 2
		case c < 'a' || c > 'z':
			return "", 0
		}
	}
	return "", 0
}

func (m *matcher) is(class func(rune) bool, c rune) bool {
	if m.bytes && c >= utf8.RuneSelf {
		return false
	}
	return class(c)
}

var classes = map[string]func(rune) bool{
	"alnum":  func(c rune) bool { return unicode.IsLetter(c) || unicode.IsNumber(c) },
	"alpha":  func(c rune) bool { return unicode.IsLetter(c) || c >= utf8.RuneSelf && unicode.IsNumber(c) },
	"blank":  func(c rune) bool { return c == ' ' || c == '\t' },
	"cntrl":  unicode.IsControl,
	"digit":  func(c rune) bool { return c >= '0' && c <= '9' },
	"graph":  func(c rune) bool { return unicode.IsGraphic(c) && !unicode.IsSpace(c) },
	"lower":  unicode.IsLower,
	"print":  unicode.IsGraphic,
	"punct":  func(c rune) bool { return unicode.IsPunct(c) || unicode.IsSymbol(c) },
	"space":  unicode.IsSpace,
	"upper":  unicode.IsUpper,
	"xdigit": func(c rune) bool { return c < utf8.RuneSelf && unicode.Is(unicode.ASCII_Hex_Digit, c) },
}
