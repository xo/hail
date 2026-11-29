package expand

// This file ports the part of quote_string_for_globbing of pathexp.c of
// bash 5.3 that turns the right operand of =~ into a regular expression
// (QGLOB_REGEXP).

import "strings"

// regexChar is a byte of the right operand of =~ after expansion, and
// whether the script quoted it.
type regexChar struct {
	c      byte
	quoted bool
}

// ereChar reports whether c is special in an extended regular expression,
// as ere_char of bash decides.
func ereChar(c byte) bool {
	return strings.IndexByte(`.[\()*+?{|^$`, c) >= 0
}

// quoteRegexChars returns the regular expression of the operand chars. A
// quoted byte gets a backslash when it is special. In a bracket expression
// a quoted byte stays as it is, because a backslash there is a byte of the
// set. A "[" with no "]" after it does not start a bracket expression.
func quoteRegexChars(chars []regexChar) string {
	var b strings.Builder
	n := len(chars)
	for i := 0; i < n; i++ {
		ch := chars[i]
		switch {
		case ch.quoted:
			if ereChar(ch.c) {
				b.WriteByte('\\')
			}
			b.WriteByte(ch.c)
		case ch.c == '[':
			if end, text, ok := regexBracket(chars, i); ok {
				b.WriteString(text)
				i = end
				continue
			}
			b.WriteByte('[')
		default:
			b.WriteByte(ch.c)
		}
	}
	return b.String()
}

// regexBracket reads the bracket expression that starts at the "[" at
// index start of chars. It returns the index of its "]", and its text. ok
// is false when no "]" closes it.
func regexBracket(chars []regexChar, start int) (int, string, bool) {
	var b strings.Builder
	b.WriteByte('[')
	i := start + 1
	at := func(j int) (byte, bool) {
		if j < len(chars) {
			return chars[j].c, chars[j].quoted
		}
		return 0, false
	}
	if c, q := at(i); c == '^' && !q {
		b.WriteByte('^')
		i++
	}
	if c, q := at(i); c == ']' && !q {
		b.WriteByte(']')
		i++
	}
	var cclass, equiv, collsym bool
	for ; i < len(chars); i++ {
		c, q := chars[i].c, chars[i].quoted
		next, nextQuoted := at(i + 1)
		switch {
		case q:
			b.WriteByte(c)
		case c == ']':
			b.WriteByte(']')
			return i, b.String(), true
		case c == '[' && next == ':' && !nextQuoted:
			b.WriteString("[:")
			i++
			cclass = true
		case cclass && c == ':' && next == ']' && !nextQuoted:
			b.WriteString(":]")
			i++
			cclass = false
		case c == '[' && (next == '=' || next == '.') && !nextQuoted:
			b.WriteByte('[')
			b.WriteByte(next)
			i++
			if after, afterQuoted := at(i + 1); after == ']' && !afterQuoted {
				// A "]" can be in an equivalence class or a collating
				// symbol.
				b.WriteByte(']')
				i++
			}
			if next == '=' {
				equiv = true
			} else {
				collsym = true
			}
		case equiv && c == '=' && next == ']' && !nextQuoted:
			b.WriteString("=]")
			i++
			equiv = false
		case collsym && c == '.' && next == ']' && !nextQuoted:
			b.WriteString(".]")
			i++
			collsym = false
		default:
			b.WriteByte(c)
		}
	}
	return 0, "", false
}
