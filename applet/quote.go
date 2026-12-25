package applet

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// The GNU programs quote a name in a message in two ways, through the
// quotearg module of gnulib. A message about a file, such as "cat: 'x y':
// No such file or directory", quotes the name so that a shell reads it back,
// and leaves a plain name bare. A message about a value, such as "head:
// invalid number of lines: 'x'", always quotes it, with the quotes of the
// locale. These functions give the same bytes. The tests in quote_test.go
// hold what GNU coreutils 9.12 printed on 2026-12-06.

// QuoteFile returns the name s quoted as the GNU programs quote a file name
// in a message: bare when a shell reads it as it is, and otherwise in
// quotes that a shell reads back, as in 'x y', "it's" and 'a'$'\n”b'.
// utf8 is true in a locale of UTF-8, where a valid character that is not a
// control character stays as it is. In other locales each byte past ASCII
// is escaped.
func QuoteFile(s string, utf8 bool) string {
	if s == "" {
		return "''"
	}
	needs, special, control := false, false, false
	for i := 0; i < len(s); {
		c := s[i]
		n, ok := printable(s[i:], utf8)
		switch {
		case !ok:
			needs, control = true, true
			i++
			continue
		case n > 1:
			i += n
			continue
		}
		switch c {
		case ' ', '!', '"', '$', '&', '\'', '(', ')', '*', ':', ';', '<', '=', '>', '?', '[', '\\', '^', '`', '|':
			needs = true
		case '#', '~':
			if i == 0 {
				needs = true
			}
		}
		switch c {
		case '$', '\\', '"', '!', '`':
			special = true
		}
		i++
	}
	switch {
	case !needs:
		return s
	case strings.ContainsRune(s, '\'') && !special && !control:
		return `"` + s + `"`
	}
	var b strings.Builder
	b.WriteByte('\'')
	open := true
	for i := 0; i < len(s); {
		n, ok := printable(s[i:], utf8)
		if !ok {
			if open {
				b.WriteString(`'$'`)
				open = false
			}
			b.WriteString(escape(s[i]))
			i++
			continue
		}
		if !open {
			b.WriteString(`''`)
			open = true
		}
		if s[i] == '\'' {
			b.WriteString(`'\''`)
		} else {
			b.WriteString(s[i : i+n])
		}
		i += n
	}
	// The last quote closes '...' or $'...'.
	b.WriteByte('\'')
	return b.String()
}

// printable reports whether the character at the start of s prints as it
// is, and how many bytes it takes.
func printable(s string, isUTF8 bool) (int, bool) {
	c := s[0]
	switch {
	case c < 0x20 || c == 0x7f:
		return 1, false
	case c < 0x80:
		return 1, true
	case !isUTF8:
		return 1, false
	}
	r, n := utf8.DecodeRuneInString(s)
	if r == utf8.RuneError && n <= 1 || r >= 0x80 && r < 0xa0 {
		return 1, false
	}
	return n, true
}

// escape returns the escape of the byte c inside $'...'.
func escape(c byte) string {
	switch c {
	case '\a':
		return `\a`
	case '\b':
		return `\b`
	case '\f':
		return `\f`
	case '\n':
		return `\n`
	case '\r':
		return `\r`
	case '\t':
		return `\t`
	case '\v':
		return `\v`
	}
	o := strconv.FormatUint(uint64(c), 8)
	return `\` + strings.Repeat("0", 3-len(o)) + o
}

// Quote returns the value s in the quotes of the locale, as the GNU
// programs quote a value in a message: 'x' in the C locale and ‘x’ in a
// locale of UTF-8. Inside, GNU escapes a backslash, the closing quote and
// each byte that does not print, as C escapes them: 'it\'s' and 'a\nb'.
func Quote(s string, utf8 bool) string {
	open, end := "'", "'"
	if utf8 {
		open, end = "‘", "’"
	}
	var b strings.Builder
	b.WriteString(open)
	for i := 0; i < len(s); {
		n, ok := printable(s[i:], utf8)
		switch {
		case !ok:
			b.WriteString(escape(s[i]))
			i++
			continue
		case s[i] == '\\':
			b.WriteString(`\\`)
		case strings.HasPrefix(s[i:], end):
			b.WriteString(`\` + end)
			i += len(end)
			continue
		default:
			b.WriteString(s[i : i+n])
		}
		i += n
	}
	b.WriteString(end)
	return b.String()
}

// QuoteEscape returns the name s in the style escape of GNU: with no
// quotes, and with an escape of C for a backslash and for each byte that
// does not print, as in a\nb. GNU tar writes every name in this style.
func QuoteEscape(s string, utf8 bool) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		n, ok := printable(s[i:], utf8)
		switch {
		case !ok:
			b.WriteString(escape(s[i]))
		case s[i] == '\\':
			b.WriteString(`\\`)
		default:
			b.WriteString(s[i : i+n])
		}
		i += n
	}
	return b.String()
}

// UTF8 reports whether the locale of the environment of inv is a locale of
// UTF-8, from LC_ALL, then LC_CTYPE, then LANG, as setlocale reads them.
func (inv *Invocation) UTF8() bool {
	return inv.LocaleUTF8(LCCtype)
}

// QuoteFile returns the file name s quoted for a message, in the locale of
// inv. See [QuoteFile].
func (inv *Invocation) QuoteFile(s string) string {
	return QuoteFile(s, inv.UTF8())
}

// Quote returns the value s quoted for a message, in the locale of inv. See
// [Quote].
func (inv *Invocation) Quote(s string) string {
	return Quote(s, inv.UTF8())
}

// QuoteEscape returns the name s in the style escape, in the locale of inv.
// See [QuoteEscape].
func (inv *Invocation) QuoteEscape(s string) string {
	return QuoteEscape(s, inv.UTF8())
}
