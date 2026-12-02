package syntax

// This file follows src/escape.rs of brush-core, for the escapes of ANSI-C
// quotes. It is not a port of brush-parser. It is in syntax, and not in
// expand, because the tokenizer reads the tag of a here-document written
// as $'...', as bash does (W29). expand and the builtin echo use it too.

import (
	"fmt"
	"strings"
)

// Codeset is how the locale reads and writes its characters, for the
// escapes of ANSI-C quotes and of echo -e. A nil *Codeset is UTF-8, whose
// characters of more than one byte hold no ASCII byte.
type Codeset struct {
	// CharLen returns the length of the character at the start of s,
	// whose first byte is 0x80 or more, or 1 when no valid character
	// starts there.
	CharLen func(s string) int
	// Encode writes the character r, and reports whether the codeset has
	// it.
	Encode func(r rune) (string, bool)
}

// ANSIC returns the text of an ANSI-C quote, $'...', with its escapes
// expanded. text is the text between the quotes.
//
// The escapes are \a, \b, \e, \E, \f, \n, \r, \t, \v, \\, \', \", \?, an
// octal number of one to three digits, \x and one or two hex digits, \u
// and one to four hex digits, \U and one to eight hex digits, and \c and a
// character for a control character. A backslash before another character
// stays, with the character. A NUL character ends the text, as in bash.
func ANSIC(text string) string {
	s, _ := unescape(text, false, nil)
	return s
}

// ANSICWith is ANSIC in the codeset cs, as ansicstr of bash does in the
// locale: a character of more than one byte is copied whole, so that its
// trail byte escapes nothing, and \u and \U write their character in cs,
// as u32cconv of bash does. A character that cs lacks is written as the
// escape of ISO C, such as \u00E9, as in bash. A nil cs is UTF-8, as for
// ANSIC.
func ANSICWith(text string, cs *Codeset) string {
	s, _ := unescape(text, false, cs)
	return s
}

// EchoEscapes returns text with the escapes of echo -e expanded, and
// whether the text held \c, which ends the output of echo. The escapes are
// those of [ANSIC], except that an octal number starts with \0 and has up
// to three more digits, and \c ends the text.
func EchoEscapes(text string) (string, bool) {
	return unescape(text, true, nil)
}

// EchoEscapesWith is EchoEscapes in the codeset cs, as ANSICWith is
// ANSIC.
func EchoEscapesWith(text string, cs *Codeset) (string, bool) {
	return unescape(text, true, cs)
}

// WriteChar writes the character v of an escape \u or \U to b, as
// u32cconv of bash does: an ASCII character as it is, and any other in the
// codeset cs, or as UTF-8 with a nil cs. A character that cs lacks is
// written as the escape of ISO C.
func WriteChar(b *strings.Builder, v rune, cs *Codeset) {
	if cs == nil || v < 0x80 {
		// Past U+10FFFF, bash writes the old forms of UTF-8 of five and
		// six bytes (UnicodeText).
		b.WriteString(UnicodeText(uint32(v)))
		return
	}
	if s, ok := cs.Encode(v); ok {
		b.WriteString(s)
		return
	}
	if v < 0x10000 {
		fmt.Fprintf(b, "\\u%04X", v)
	} else {
		fmt.Fprintf(b, "\\U%08X", v)
	}
}

// unescape expands the escapes of text in the codeset cs. echo selects
// the rules of echo -e. The bool is true when the text held \c for echo.
func unescape(text string, echo bool, cs *Codeset) (string, bool) {
	if !strings.Contains(text, `\`) {
		return text, false
	}
	var b strings.Builder
	for i := 0; i < len(text); i++ {
		c := text[i]
		if c >= 0x80 && cs != nil {
			// A character of more than one byte is copied whole.
			n := cs.CharLen(text[i:])
			b.WriteString(text[i : i+n])
			i += n - 1
			continue
		}
		if c != '\\' || i+1 >= len(text) {
			b.WriteByte(c)
			continue
		}
		i++
		c = text[i]
		switch c {
		case 'a':
			b.WriteByte('\a')
		case 'b':
			b.WriteByte('\b')
		case 'e', 'E':
			b.WriteByte(0x1b)
		case 'f':
			b.WriteByte('\f')
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 't':
			b.WriteByte('\t')
		case 'v':
			b.WriteByte('\v')
		case '\\':
			b.WriteByte('\\')
		case '\'', '"', '?':
			if echo {
				b.WriteByte('\\')
			}
			b.WriteByte(c)
		case 'c':
			if echo {
				return b.String(), true
			}
			if i+1 >= len(text) {
				b.WriteString(`\c`)
				continue
			}
			i++
			b.WriteByte(control(text[i]))
			// \c\\ is the control character of a backslash, and takes both
			// backslashes.
			if text[i] == '\\' && i+1 < len(text) && text[i+1] == '\\' {
				i++
			}
		case 'x':
			if !echo && i+1 < len(text) && text[i+1] == '{' {
				// \x{HH...} takes any number of hex digits, and the "}" if
				// it follows them. The value is cut to a byte.
				v, n := digits(text[i+2:], 16, len(text))
				b.WriteByte(byte(v))
				i += n + 1
				if i+1 < len(text) && text[i+1] == '}' {
					i++
				}
				continue
			}
			v, n := digits(text[i+1:], 16, 2)
			if n == 0 {
				b.WriteString(`\x`)
				continue
			}
			b.WriteByte(byte(v))
			i += n
		case 'u', 'U':
			limit := 4
			if c == 'U' {
				limit = 8
			}
			v, n := digits(text[i+1:], 16, limit)
			if n == 0 {
				b.WriteByte('\\')
				b.WriteByte(c)
				continue
			}
			WriteChar(&b, rune(v), cs)
			i += n
		case '0', '1', '2', '3', '4', '5', '6', '7':
			if echo {
				if c != '0' {
					b.WriteByte('\\')
					b.WriteByte(c)
					continue
				}
				v, n := digits(text[i+1:], 8, 3)
				b.WriteByte(byte(v))
				i += n
				continue
			}
			v, n := digits(text[i:], 8, 3)
			b.WriteByte(byte(v))
			i += n - 1
		default:
			b.WriteByte('\\')
			b.WriteByte(c)
		}
	}
	s := b.String()
	if !echo {
		// A NUL byte ends a string of bash.
		if i := strings.IndexByte(s, 0); i >= 0 {
			s = s[:i]
		}
	}
	return s, false
}

// UnicodeText returns the text that bash gives for the escape \u or \U
// with the value v, in a UTF-8 locale. bash encodes each value below
// 0x80000000 in the old form of UTF-8 (u32toutf8), which has sequences of
// up to six bytes. So a surrogate, such as 0xd800, and a value past
// 0x10ffff get bytes too, where Go gives U+FFFD. A larger value gives no
// text.
func UnicodeText(v uint32) string {
	switch {
	case v < 0x80:
		return string([]byte{byte(v)})
	case v < 0x800:
		return string([]byte{byte(v>>6) | 0xc0, byte(v&0x3f) | 0x80})
	case v < 0x10000:
		return string([]byte{byte(v>>12) | 0xe0, byte(v>>6&0x3f) | 0x80, byte(v&0x3f) | 0x80})
	case v < 0x200000:
		return string([]byte{byte(v>>18) | 0xf0, byte(v>>12&0x3f) | 0x80, byte(v>>6&0x3f) | 0x80, byte(v&0x3f) | 0x80})
	case v < 0x4000000:
		return string([]byte{byte(v>>24) | 0xf8, byte(v>>18&0x3f) | 0x80, byte(v>>12&0x3f) | 0x80,
			byte(v>>6&0x3f) | 0x80, byte(v&0x3f) | 0x80})
	case v < 0x80000000:
		return string([]byte{byte(v>>30) | 0xfc, byte(v>>24&0x3f) | 0x80, byte(v>>18&0x3f) | 0x80,
			byte(v>>12&0x3f) | 0x80, byte(v>>6&0x3f) | 0x80, byte(v&0x3f) | 0x80})
	}
	return ""
}

// control returns the control character of c, as \c gives it.
func control(c byte) byte {
	if c == '?' {
		return 0x7f
	}
	return c & 0x1f
}

// digits reads up to limit digits of the base at the start of s. It returns
// the value and the count of digits.
func digits(s string, base, limit int) (int, int) {
	v, n := 0, 0
	for n < limit && n < len(s) {
		d := digitValue(s[n])
		if d < 0 || d >= base {
			break
		}
		v = v*base + d
		n++
	}
	return v, n
}

// digitValue returns the value of the hex digit c, or -1.
func digitValue(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}
