package pattern

// This file ports the bracket expressions of src/pattern.rs of
// brush-parser, with the rules of BRACKMATCH in lib/glob/sm_loop.c of
// bash: classes, equivalence classes, collating symbols and ranges.

import (
	"unicode"
	"unicode/utf8"
)

// byteSet is a set of bytes.
type byteSet [4]uint64

// add adds c to the set.
func (s *byteSet) add(c byte) {
	s[c>>6] |= 1 << (c & 63)
}

// has reports whether c is in the set.
func (s *byteSet) has(c byte) bool {
	return s[c>>6]&(1<<(c&63)) != 0
}

// itemKind is the kind of a member of a bracket expression.
type itemKind uint8

// The kinds of member.
const (
	// itemChar is one character.
	itemChar itemKind = iota
	// itemRange is a range of characters, such as a-z.
	itemRange
	// itemClass is a character class, such as [:alpha:].
	itemClass
)

// bracketItem is a member of a bracket expression.
type bracketItem struct {
	kind itemKind
	// lo and hi are the character of itemChar, and the ends of itemRange.
	lo, hi rune
	// class is the name of the class of itemClass.
	class string
}

// charSet is a bracket expression: a set of characters. A character is a
// byte, or with chars a Unicode code point.
type charSet struct {
	// bytes holds the bytes of the set, after negate, in the mode of
	// bytes, and the ASCII characters of the set with chars.
	bytes  byteSet
	chars  bool
	negate bool
	fold   bool
	items  []bracketItem
}

// hasByte reports whether the byte c is in the set, in the mode of bytes.
func (s *charSet) hasByte(c byte) bool {
	return s.bytes.has(c)
}

// hasRune reports whether the character r is in the set, with chars.
func (s *charSet) hasRune(r rune) bool {
	if r >= 0 && r < utf8.RuneSelf {
		return s.bytes.has(byte(r))
	}
	return s.member(r) != s.negate
}

// member reports whether a member of the set matches the character r,
// before negate. As in bash, a letter is folded to lowercase with fold,
// except for a class, which sees the character as it is.
func (s *charSet) member(r rune) bool {
	t := r
	if s.fold {
		t = s.lower(r)
	}
	for _, it := range s.items {
		switch it.kind {
		case itemChar:
			if t == it.lo {
				return true
			}
		case itemRange:
			if t >= it.lo && t <= it.hi {
				return true
			}
		case itemClass:
			if s.inClass(it.class, r) {
				return true
			}
		}
	}
	return false
}

// lower returns the lowercase of r: of an ASCII letter for bytes, and of
// any letter with chars.
func (s *charSet) lower(r rune) rune {
	if s.chars {
		return unicode.ToLower(r)
	}
	if r >= 'A' && r <= 'Z' {
		return r + 'a' - 'A'
	}
	return r
}

// inClass reports whether r is in the class name. A byte of 0x80 or more
// is in no class, as in the C locale. A character of a UTF-8 locale is
// classed by Unicode.
func (s *charSet) inClass(name string, r rune) bool {
	if r < 0 {
		// The lead byte of a character of Big5 that bash reads alone is
		// in no class.
		return false
	}
	if r < utf8.RuneSelf || !s.chars {
		return r < 0x100 && inClass(name, byte(r))
	}
	return inRuneClass(name, r)
}

// invalidChar is the character of a collating symbol with no name, which
// matches no character. In the mode of bytes it is 0xff, because bash
// keeps it in an unsigned char there.
const invalidChar = -1

// parseBracket reads the bracket expression that starts at the "[" at the
// offset i of p, as bash does. It returns the set, the offset after the
// "]", and whether p holds a valid expression there. Without a "]" that
// closes it, the "[" is a literal, as in bash.
//
// After the "[", a "!" or a "^" negates the set, and a "]" right after
// either is a member. A member is a character, a range such as a-z, a
// class such as [:alpha:], an equivalence class such as [=a=], or a
// collating symbol such as [.a.] or [.space.]. A collating symbol can
// end a range. A backslash makes the next character a member. A range
// whose end comes before its start matches nothing, and the rest of the
// expression still counts.
//
// With cmode UTF8 or Big5, a character is a character of that mode in p,
// which must be valid, and dec reads the character at an offset of p.
// With fold, letters match in either case, as nocasematch asks.
func parseBracket(p string, i int, cmode Mode, dec func(int) (rune, int), fold bool) (*charSet, int, bool) {
	chars := cmode != 0
	set := &charSet{chars: chars, fold: fold}
	j := i + 1
	if j < len(p) && (p[j] == '!' || p[j] == '^') {
		set.negate = true
		j++
	}
	if j >= len(p) {
		return nil, 0, false
	}
	read := func() rune {
		if chars {
			r, size := dec(j)
			j += size
			return r
		}
		j++
		return rune(p[j-1])
	}
	c := read()
	for {
		cstart := c
		if c == '[' && j < len(p) && (p[j] == '=' || p[j] == ':') {
			if end, ok := subBracket(p, j); ok {
				name := p[j+1 : end]
				if p[j] == '=' {
					// In the C locale, a character is equal only to
					// itself.
					set.addChar(set.collate(name, cmode))
				} else if validClass(Unescape(name)) {
					set.items = append(set.items, bracketItem{kind: itemClass, class: Unescape(name)})
				}
				j = end + 2
				if j >= len(p) {
					return nil, 0, false
				}
				if c = read(); c == ']' {
					return set.finish(), j, true
				}
				continue
			}
		}
		if c == '[' && j < len(p) && p[j] == '.' {
			if end, ok := subBracket(p, j); ok {
				cstart = set.collate(p[j+1:end], cmode)
				j = end + 2
			}
		}
		if c == '\\' {
			if j >= len(p) {
				return nil, 0, false
			}
			cstart = read()
		}
		if j >= len(p) {
			return nil, 0, false
		}
		c = read()
		if c == '-' && j < len(p) && p[j] != ']' {
			cend := read()
			if cend == '\\' {
				if j >= len(p) {
					return nil, 0, false
				}
				cend = read()
			}
			if cend == '[' && j < len(p) && p[j] == '.' {
				if end, ok := subBracket(p, j); ok {
					cend = set.collate(p[j+1:end], cmode)
					j = end + 2
				}
			}
			if j >= len(p) {
				return nil, 0, false
			}
			c = read()
			lo, hi := set.foldChar(cstart), set.foldChar(cend)
			if lo <= hi {
				set.items = append(set.items, bracketItem{kind: itemRange, lo: lo, hi: hi})
			}
		} else {
			set.addChar(cstart)
		}
		if c == ']' {
			return set.finish(), j, true
		}
	}
}

// addChar adds the character c to the set.
func (s *charSet) addChar(c rune) {
	s.items = append(s.items, bracketItem{kind: itemChar, lo: s.foldChar(c)})
}

// foldChar returns c as the set compares it: in lowercase with fold. In
// the mode of bytes, the invalid character is 0xff.
func (s *charSet) foldChar(c rune) rune {
	if c == invalidChar {
		if s.chars {
			return c
		}
		c = 0xff
	}
	if s.fold {
		return s.lower(c)
	}
	return c
}

// collate returns the character that the name of a collating symbol or of
// an equivalence class names: one character, or a name of the portable
// character set of POSIX, such as space or hyphen. Another name gives
// [invalidChar].
func (s *charSet) collate(name string, cmode Mode) rune {
	if c, ok := collatingNames[name]; ok {
		return rune(c)
	}
	if cmode != 0 {
		if r, size := DecodeRune(name, cmode); size == len(name) && size > 0 {
			return r
		}
	} else if len(name) == 1 {
		return rune(name[0])
	}
	return invalidChar
}

// finish fills the byte set from the members, and returns the set.
func (s *charSet) finish() *charSet {
	n := 256
	if s.chars {
		n = utf8.RuneSelf
	}
	for b := range n {
		if s.member(rune(b)) != s.negate {
			s.bytes.add(byte(b))
		}
	}
	return s
}

// subBracket returns the offset of the ".]", "=]" or ":]" that closes the
// symbol, class or equivalence class whose "." , "=" or ":" is at the
// offset j of p. A "]" ends a class or an equivalence class, but can be in
// the name of a collating symbol, as in bash.
func subBracket(p string, j int) (int, bool) {
	delim := p[j]
	for k := j + 1; k < len(p); k++ {
		if p[k] == delim && k+1 < len(p) && p[k+1] == ']' {
			return k, true
		}
		if delim != '.' && p[k] == ']' {
			return 0, false
		}
	}
	return 0, false
}

// bracketEnd returns the offset after the "]" that ends the bracket
// expression at the offset i of p, and whether one ends it.
func bracketEnd(p string, i int) (int, bool) {
	_, end, ok := parseBracket(p, i, 0, nil, false)
	return end, ok
}

// collatingNames are the names of the characters of the portable
// character set of POSIX, which a collating symbol such as [.space.] can
// use, as bash does.
var collatingNames = map[string]byte{
	"NUL": 0, "SOH": 1, "STX": 2, "ETX": 3, "EOT": 4, "ENQ": 5, "ACK": 6,
	"alert": 7, "BS": 8, "backspace": 8, "HT": 9, "tab": 9, "LF": 10,
	"newline": 10, "VT": 11, "vertical-tab": 11, "FF": 12, "form-feed": 12,
	"CR": 13, "carriage-return": 13, "SO": 14, "SI": 15, "DLE": 16,
	"DC1": 17, "DC2": 18, "DC3": 19, "DC4": 20, "NAK": 21, "SYN": 22,
	"ETB": 23, "CAN": 24, "EM": 25, "SUB": 26, "ESC": 27, "IS4": 28,
	"FS": 28, "IS3": 29, "GS": 29, "IS2": 30, "RS": 30, "IS1": 31, "US": 31,
	"space": ' ', "exclamation-mark": '!', "quotation-mark": '"',
	"number-sign": '#', "dollar-sign": '$', "percent-sign": '%',
	"ampersand": '&', "apostrophe": '\'', "left-parenthesis": '(',
	"right-parenthesis": ')', "asterisk": '*', "plus-sign": '+',
	"comma": ',', "hyphen": '-', "hyphen-minus": '-', "minus": '-',
	"dash": '-', "period": '.', "full-stop": '.', "slash": '/',
	"solidus": '/', "zero": '0', "one": '1', "two": '2', "three": '3',
	"four": '4', "five": '5', "six": '6', "seven": '7', "eight": '8',
	"nine": '9', "colon": ':', "semicolon": ';', "less-than-sign": '<',
	"equals-sign": '=', "greater-than-sign": '>', "question-mark": '?',
	"commercial-at": '@', "left-square-bracket": '[', "backslash": '\\',
	"reverse-solidus": '\\', "right-square-bracket": ']',
	"circumflex": '^', "circumflex-accent": '^', "underscore": '_',
	"grave-accent": '`', "left-brace": '{', "left-curly-bracket": '{',
	"vertical-line": '|', "right-brace": '}', "right-curly-bracket": '}',
	"tilde": '~', "DEL": 0x7f,
}

// validClass reports whether name is the name of a character class.
func validClass(name string) bool {
	switch name {
	case "alnum", "alpha", "ascii", "blank", "cntrl", "digit", "graph",
		"lower", "print", "punct", "space", "upper", "xdigit", "word":
		return true
	}
	return false
}

// inClass reports whether c is in the character class name of the C
// locale.
func inClass(name string, c byte) bool {
	alpha := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
	digit := c >= '0' && c <= '9'
	switch name {
	case "alnum":
		return alpha || digit
	case "alpha":
		return alpha
	case "ascii":
		return c < 0x80
	case "blank":
		return c == ' ' || c == '\t'
	case "cntrl":
		return c < 0x20 || c == 0x7f
	case "digit":
		return digit
	case "graph":
		return c > 0x20 && c < 0x7f
	case "lower":
		return c >= 'a' && c <= 'z'
	case "print":
		return c >= 0x20 && c < 0x7f
	case "punct":
		return c > 0x20 && c < 0x7f && !alpha && !digit
	case "space":
		return c == ' ' || c >= '\t' && c <= '\r'
	case "upper":
		return c >= 'A' && c <= 'Z'
	case "xdigit":
		return digit || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
	case "word":
		return alpha || digit || c == '_'
	}
	return false
}

// inRuneClass reports whether the character r, which is not ASCII, is in
// the class name of a UTF-8 locale. Unicode stands in for the tables of
// the C library: a digit and a hex digit are ASCII only, as in glibc.
func inRuneClass(name string, r rune) bool {
	switch name {
	case "alnum", "alpha":
		return unicode.IsLetter(r) || unicode.Is(unicode.Nl, r) || unicode.IsDigit(r) && name == "alnum"
	case "blank":
		return r != 0xa0 && r != 0x2007 && r != 0x202f && unicode.Is(unicode.Zs, r)
	case "cntrl":
		return unicode.IsControl(r) || r == 0x2028 || r == 0x2029
	case "graph":
		return unicode.IsGraphic(r) && !unicode.IsSpace(r)
	case "lower":
		return unicode.IsLower(r)
	case "print":
		return unicode.IsPrint(r) || unicode.IsGraphic(r)
	case "punct":
		return unicode.IsGraphic(r) && !unicode.IsSpace(r) && !unicode.IsLetter(r) && !unicode.IsDigit(r)
	case "space":
		return r != 0xa0 && r != 0x2007 && r != 0x202f && unicode.IsSpace(r)
	case "upper":
		return unicode.IsUpper(r)
	case "word":
		return unicode.IsLetter(r) || unicode.IsDigit(r)
	}
	return false
}
