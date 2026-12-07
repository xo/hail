package file

import (
	"strings"
	"unicode/utf8"

	"github.com/xo/hail/applets/internal/width"
)

// decode returns the character at the start of s, its length in bytes, and
// whether it is a valid character of the locale, as mbrtowc of glibc reads
// it. In the C locale a character is one byte below 0x80.
func decode(s string, isUTF8 bool) (rune, int, bool) {
	if !isUTF8 {
		return rune(s[0]), 1, s[0] < 0x80
	}
	r, n := utf8.DecodeRuneInString(s)
	if r == utf8.RuneError && n <= 1 {
		return rune(s[0]), 1, false
	}
	return r, n, true
}

// printable reports whether the character r prints, as iswprint of glibc
// says.
func printable(r rune) bool {
	return width.Rune(r) >= 0
}

// octal writes the byte c as a backslash and three octal digits.
func octal(b *strings.Builder, c byte) {
	b.WriteByte('\\')
	b.WriteByte('0' + c>>6&7)
	b.WriteByte('0' + c>>3&7)
	b.WriteByte('0' + c&7)
}

// quoteName returns the name s as file prints it before the separator: a
// character that does not print, and a byte that is not a character, is a
// backslash and three octal digits. For a character that does not print,
// file writes the low byte of the character only.
func quoteName(s string, isUTF8 bool) string {
	var b strings.Builder
	for len(s) > 0 {
		r, n, ok := decode(s, isUTF8)
		switch {
		case !ok:
			octal(&b, s[0])
		case printable(r):
			b.WriteString(s[:n])
		default:
			octal(&b, byte(r))
		}
		s = s[n:]
	}
	return b.String()
}

// nameWidth returns the columns that file gives the name s when it pads
// the names: 4 for a byte that is not a character, 4 for a character that
// does not print unless raw is set, and the width of the character, at
// least 1, for the others.
func nameWidth(s string, isUTF8, raw bool) int {
	w := 0
	for len(s) > 0 {
		r, n, ok := decode(s, isUTF8)
		switch {
		case !ok:
			w += 4
		case raw || printable(r):
			w += max(width.Rune(r), 1)
		default:
			w += 4
		}
		s = s[n:]
	}
	return w
}

// quoteText returns the text s of a type as libmagic gives it without
// MAGIC_RAW. When s is valid in the locale, each character that does not
// print becomes octal escapes, one for each of its bytes. Otherwise each
// byte that does not print alone becomes an escape.
func quoteText(s string, isUTF8 bool) string {
	var b strings.Builder
	valid := true
	for t := s; len(t) > 0; {
		r, n, ok := decode(t, isUTF8)
		if !ok {
			valid = false
			break
		}
		if printable(r) {
			b.WriteString(t[:n])
		} else {
			for i := range n {
				octal(&b, t[i])
			}
		}
		t = t[n:]
	}
	if valid {
		return b.String()
	}
	b.Reset()
	for i := range len(s) {
		if c := s[i]; c >= 0x20 && c < 0x7f {
			b.WriteByte(c)
		} else {
			octal(&b, c)
		}
	}
	return b.String()
}
