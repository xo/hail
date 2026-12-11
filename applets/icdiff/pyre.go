package icdiff

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// errPattern is a pattern of -E that the applet does not read: one that Go
// cannot run, such as a backreference or a lookaround, or one that Python
// refuses (W133).
var errPattern = errors.New("not a pattern that this applet reads")

// The classes of Python for text, written for Go.
const (
	pyDigit = `\p{Nd}`
	pyWord  = `\p{L}\p{N}_`
	pySpace = `\t\n\v\f\r\x1c-\x20\x{85}\x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}`
)

// compilePattern turns the pattern p of the module re of Python into a
// regular expression of Go, for a search in a line with its line end.
func compilePattern(p string) (*regexp.Regexp, error) {
	t := &translator{src: []rune(p)}
	s, err := t.translate()
	if err != nil {
		return nil, err
	}
	re, err := regexp.Compile(s)
	if err != nil {
		return nil, errPattern
	}
	return re, nil
}

// translator turns a pattern of Python into one of Go.
type translator struct {
	src []rune
	at  int
	out strings.Builder
	// multiline and ascii are the flags m and a of the whole pattern.
	multiline, ascii bool
	// groups counts the open groups.
	groups int
}

// peek returns the character at k past the place, or -1.
func (t *translator) peek(k int) rune {
	if t.at+k < len(t.src) {
		return t.src[t.at+k]
	}
	return -1
}

// literal writes the character r so that Go reads it as itself.
func literal(b *strings.Builder, r rune) {
	if r < 0x80 && (unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_') {
		b.WriteRune(r)
		return
	}
	fmt.Fprintf(b, `\x{%x}`, r)
}

// translate writes the whole pattern.
func (t *translator) translate() (string, error) {
	t.flagsAtStart()
	// canRepeat is true after an item that a quantifier can follow.
	canRepeat := false
	for t.at < len(t.src) {
		c := t.src[t.at]
		switch c {
		case '\\':
			if err := t.escape(); err != nil {
				return "", err
			}
			canRepeat = true
			continue
		case '[':
			if err := t.class(); err != nil {
				return "", err
			}
			canRepeat = true
			continue
		case '(':
			if err := t.group(); err != nil {
				return "", err
			}
			canRepeat = false
			continue
		case ')':
			if t.groups == 0 {
				return "", errPattern
			}
			t.groups--
			t.out.WriteByte(')')
			t.at++
			canRepeat = true
			continue
		case '*', '+', '?':
			if !canRepeat {
				return "", errPattern
			}
			t.out.WriteRune(c)
			t.at++
			if err := t.lazyOrPossessive(); err != nil {
				return "", err
			}
			canRepeat = false
			continue
		case '{':
			if q, n, ok := t.repeat(); ok {
				if !canRepeat {
					return "", errPattern
				}
				t.out.WriteString(q)
				t.at += n
				if err := t.lazyOrPossessive(); err != nil {
					return "", err
				}
				canRepeat = false
				continue
			}
			literal(&t.out, c)
		case '$':
			if t.multiline {
				t.out.WriteString(`(?m:$)`)
			} else {
				t.out.WriteString(`(?:\n?\z)`)
			}
		case '^':
			if t.multiline {
				t.out.WriteString(`(?m:^)`)
			} else {
				t.out.WriteString(`\A`)
			}
		case '.', '|':
			t.out.WriteRune(c)
		default:
			literal(&t.out, c)
		}
		t.at++
		canRepeat = c != '|' && c != '^' && c != '$'
	}
	if t.groups != 0 {
		return "", errPattern
	}
	return t.out.String(), nil
}

// lazyOrPossessive copies the mark ? of a lazy quantifier, and refuses
// the mark + of a possessive one.
func (t *translator) lazyOrPossessive() error {
	switch t.peek(0) {
	case '?':
		t.out.WriteByte('?')
		t.at++
	case '+':
		return errPattern
	}
	return nil
}

// repeat reads a quantifier {m}, {m,}, {,n} or {m,n} at the place. It
// returns the quantifier for Go and its length in the pattern, or false
// when the brace is a plain character.
func (t *translator) repeat() (string, int, bool) {
	k := t.at + 1
	digits := func() string {
		start := k
		for k < len(t.src) && t.src[k] >= '0' && t.src[k] <= '9' {
			k++
		}
		return string(t.src[start:k])
	}
	lo := digits()
	hi, comma := lo, false
	if k < len(t.src) && t.src[k] == ',' {
		comma = true
		k++
		hi = digits()
	}
	if k >= len(t.src) || t.src[k] != '}' || (lo == "" && !comma) {
		return "", 0, false
	}
	if lo == "" {
		lo = "0"
	}
	n := k + 1 - t.at
	if !comma {
		return "{" + lo + "}", n, true
	}
	return "{" + lo + "," + hi + "}", n, true
}

// flagsAtStart reads the global flags at the start of the pattern, such
// as (?im).
func (t *translator) flagsAtStart() {
	for t.peek(0) == '(' && t.peek(1) == '?' {
		k := t.at + 2
		var flags []rune
		for k < len(t.src) && strings.ContainsRune("aiLmsux", t.src[k]) {
			flags = append(flags, t.src[k])
			k++
		}
		if k >= len(t.src) || t.src[k] != ')' || len(flags) == 0 {
			return
		}
		var keep strings.Builder
		for _, f := range flags {
			switch f {
			case 'i', 's':
				keep.WriteRune(f)
			case 'm':
				t.multiline = true
			case 'a':
				t.ascii = true
			case 'u':
			default:
				// L and x are refused in translate, as the rest of the
				// pattern.
				return
			}
		}
		if keep.Len() > 0 {
			t.out.WriteString("(?" + keep.String() + ")")
		}
		t.at = k + 1
	}
}

// group writes the start of a group.
func (t *translator) group() error {
	if t.peek(1) != '?' {
		t.groups++
		t.out.WriteByte('(')
		t.at++
		return nil
	}
	switch t.peek(2) {
	case ':':
		t.groups++
		t.out.WriteString("(?:")
		t.at += 3
		return nil
	case '#':
		for t.at < len(t.src) && t.src[t.at] != ')' {
			t.at++
		}
		if t.at == len(t.src) {
			return errPattern
		}
		t.at++
		return nil
	case 'P':
		if t.peek(3) != '<' {
			return errPattern
		}
		end := t.at + 4
		for end < len(t.src) && t.src[end] != '>' {
			end++
		}
		if end == len(t.src) {
			return errPattern
		}
		name := string(t.src[t.at+4 : end])
		if !isName(name) {
			return errPattern
		}
		t.groups++
		t.out.WriteString("(?P<" + name + ">")
		t.at = end + 1
		return nil
	case '<':
		if r := t.peek(3); r != '=' && r != '!' && r != -1 {
			end := t.at + 3
			for end < len(t.src) && t.src[end] != '>' {
				end++
			}
			if end == len(t.src) {
				return errPattern
			}
			name := string(t.src[t.at+3 : end])
			if !isName(name) {
				return errPattern
			}
			t.groups++
			t.out.WriteString("(?P<" + name + ">")
			t.at = end + 1
			return nil
		}
		return errPattern
	}
	// Scoped flags, as in (?i:...) or (?-i:...).
	k := t.at + 2
	var on, off strings.Builder
	minus := false
	for k < len(t.src) && t.src[k] != ':' {
		switch f := t.src[k]; {
		case f == '-' && !minus:
			minus = true
		case f == 'i' || f == 's' || f == 'm':
			if minus {
				off.WriteRune(f)
			} else {
				on.WriteRune(f)
			}
		default:
			return errPattern
		}
		k++
	}
	if k == len(t.src) || on.Len()+off.Len() == 0 {
		return errPattern
	}
	if strings.ContainsRune(on.String()+off.String(), 'm') {
		// $ and ^ depend on the flag m, which the translation reads
		// only for the whole pattern.
		return errPattern
	}
	flags := on.String()
	if off.Len() > 0 {
		flags += "-" + off.String()
	}
	t.groups++
	t.out.WriteString("(?" + flags + ":")
	t.at = k + 1
	return nil
}

// isName reports whether s is a name of a group that both Go and Python
// take.
func isName(s string) bool {
	if s == "" || s[0] >= '0' && s[0] <= '9' {
		return false
	}
	for _, r := range s {
		if !(r == '_' || r < 0x80 && (unicode.IsLetter(r) || unicode.IsDigit(r))) {
			return false
		}
	}
	return true
}

// classItem returns the class of Go for the escape \c of Python, as items
// of a bracket expression, and whether the class is negated.
func (t *translator) classItem(c rune) (string, bool, bool) {
	switch c {
	case 'd', 'D':
		if t.ascii {
			return `0-9`, c == 'D', true
		}
		return pyDigit, c == 'D', true
	case 'w', 'W':
		if t.ascii {
			return `0-9A-Za-z_`, c == 'W', true
		}
		return pyWord, c == 'W', true
	case 's', 'S':
		if t.ascii {
			return `\t\n\v\f\r `, c == 'S', true
		}
		return pySpace, c == 'S', true
	}
	return "", false, false
}

// escapedRune reads the escape of one character at the place, after the
// backslash, and returns the character. It returns false for an escape
// that is not one character.
func (t *translator) escapedRune(inClass bool) (rune, bool, error) {
	c := t.peek(0)
	simple := map[rune]rune{'a': '\a', 'f': '\f', 'n': '\n', 'r': '\r', 't': '\t', 'v': '\v'}
	if r, ok := simple[c]; ok {
		t.at++
		return r, true, nil
	}
	switch {
	case c == 'b' && inClass:
		t.at++
		return '\b', true, nil
	case c == 'x' || c == 'u' || c == 'U':
		n := map[rune]int{'x': 2, 'u': 4, 'U': 8}[c]
		if t.at+1+n > len(t.src) {
			return 0, false, errPattern
		}
		v, err := strconv.ParseUint(string(t.src[t.at+1:t.at+1+n]), 16, 32)
		if err != nil || v > unicode.MaxRune {
			return 0, false, errPattern
		}
		t.at += 1 + n
		return rune(v), true, nil
	case c == '0':
		k := 1
		v := 0
		for k < 3 && t.peek(k) >= '0' && t.peek(k) <= '7' {
			v = v*8 + int(t.peek(k)-'0')
			k++
		}
		t.at += k
		return rune(v), true, nil
	case c >= '1' && c <= '7' && t.peek(1) >= '0' && t.peek(1) <= '7' && t.peek(2) >= '0' && t.peek(2) <= '7':
		v := int(c-'0')*64 + int(t.peek(1)-'0')*8 + int(t.peek(2)-'0')
		if v > 0o377 {
			return 0, false, errPattern
		}
		t.at += 3
		return rune(v), true, nil
	case c >= '1' && c <= '9':
		if inClass {
			return 0, false, errPattern
		}
		// A backreference, which Go cannot run.
		return 0, false, errPattern
	case c < 0x80 && (unicode.IsLetter(c) || unicode.IsDigit(c)):
		return 0, false, nil
	case c == -1:
		return 0, false, errPattern
	}
	t.at++
	return c, true, nil
}

// escape writes an escape outside a class.
func (t *translator) escape() error {
	t.at++
	c := t.peek(0)
	if items, neg, ok := t.classItem(c); ok {
		t.at++
		if neg {
			t.out.WriteString("[^" + items + "]")
		} else {
			t.out.WriteString("[" + items + "]")
		}
		return nil
	}
	switch c {
	case 'A':
		t.out.WriteString(`\A`)
		t.at++
		return nil
	case 'Z', 'z':
		t.out.WriteString(`\z`)
		t.at++
		return nil
	case 'b', 'B':
		t.out.WriteRune('\\')
		t.out.WriteRune(c)
		t.at++
		return nil
	}
	r, ok, err := t.escapedRune(false)
	if err != nil {
		return err
	}
	if !ok {
		return errPattern
	}
	literal(&t.out, r)
	return nil
}

// class writes a bracket expression.
func (t *translator) class() error {
	t.at++
	var items strings.Builder
	negate := false
	if t.peek(0) == '^' {
		negate = true
		t.at++
	}
	// negItems holds a negated class escape, such as \W, which Go can
	// write only as a whole class.
	negItems := ""
	count := 0
	first := true
	for {
		c := t.peek(0)
		switch {
		case c == -1:
			return errPattern
		case c == ']' && !first:
			t.at++
			return t.writeClass(items.String(), negItems, negate, count)
		}
		first = false
		lo, ok, err := t.classRune()
		if err != nil {
			return err
		}
		if !ok {
			esc := t.peek(1)
			cls, neg, _ := t.classItem(esc)
			t.at += 2
			count++
			if t.peek(0) == '-' && t.peek(1) != ']' && t.peek(1) != -1 {
				// Python refuses a range from a class, as in [\d-z].
				return errPattern
			}
			if neg {
				if negItems != "" {
					return errPattern
				}
				negItems = cls
				continue
			}
			items.WriteString(cls)
			continue
		}
		count++
		if t.peek(0) == '-' && t.peek(1) != ']' && t.peek(1) != -1 {
			t.at++
			hi, ok, err := t.classRune()
			if err != nil || !ok || hi < lo {
				return errPattern
			}
			literal(&items, lo)
			items.WriteByte('-')
			literal(&items, hi)
			continue
		}
		literal(&items, lo)
	}
}

// classRune reads one character of a class. It returns false, with the
// place unchanged, at a class escape such as \d.
func (t *translator) classRune() (rune, bool, error) {
	c := t.peek(0)
	if c != '\\' {
		t.at++
		return c, true, nil
	}
	if _, _, ok := t.classItem(t.peek(1)); ok {
		return 0, false, nil
	}
	t.at++
	r, ok, err := t.escapedRune(true)
	if err != nil {
		return 0, false, err
	}
	if !ok {
		return 0, false, errPattern
	}
	return r, true, nil
}

// writeClass writes a class of the items items, and of the negated class
// neg.
func (t *translator) writeClass(items, neg string, negate bool, count int) error {
	switch {
	case neg == "":
		if negate {
			t.out.WriteString("[^" + items + "]")
		} else {
			t.out.WriteString("[" + items + "]")
		}
	case count == 1 && negate:
		t.out.WriteString("[" + neg + "]")
	case count == 1:
		t.out.WriteString("[^" + neg + "]")
	case negate:
		// [^\Wx] is a word character other than x.
		return errPattern
	default:
		t.out.WriteString("(?:[^" + neg + "]|[" + items + "])")
	}
	return nil
}
