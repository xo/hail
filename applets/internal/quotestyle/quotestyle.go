// Package quotestyle quotes a file name in the quoting styles of GNU
// coreutils, as ls writes a name and stat writes %N: the words of
// --quoting-style and QUOTING_STYLE. The rules come from what GNU
// coreutils 9.12 does. No code of GNU is in it.
package quotestyle

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/width"
)

// Style is a quoting style.
type Style int

// The quoting styles, in the order of the words of --quoting-style.
const (
	Literal Style = iota
	Shell
	ShellAlways
	ShellEscape
	ShellEscapeAlways
	C
	CMaybe
	Escape
	Locale
	CLocale
)

// Words are the words of --quoting-style and QUOTING_STYLE.
var Words = []string{"literal", "shell", "shell-always", "shell-escape",
	"shell-escape-always", "c", "c-maybe", "escape", "locale", "clocale"}

// Quoter quotes a name, as ls writes it and stat writes %N.
type Quoter struct {
	// Style is the quoting style.
	Style Style
	// QMark writes ? for each character that does not print, as -q
	// asks, in the styles that do not escape such characters.
	QMark bool
	// Newline writes ? for a newline alone. ls does it when neither -q
	// nor --show-control-chars is given and the output is not a
	// terminal, so that each name stays on one line.
	Newline bool
	// UTF8 is true in a locale of UTF-8.
	UTF8 bool
	// Space escapes a space in the style escape, as ls does and stat
	// does not.
	Space bool
}

// char is one character of a name: the bytes of a character that prints,
// or one byte that does not.
type char struct {
	s     string
	width int
	print bool
}

// chars splits s into its characters.
func (q *Quoter) chars(s string) []char {
	out := make([]char, 0, len(s))
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c >= 0x20 && c < 0x7f:
			out = append(out, char{s: s[i : i+1], width: 1, print: true})
			i++
			continue
		case c < 0x80 || !q.UTF8:
			out = append(out, char{s: s[i : i+1]})
			i++
			continue
		}
		r, n := utf8.DecodeRuneInString(s[i:])
		w := width.Rune(r)
		if r == utf8.RuneError && n <= 1 || w < 0 {
			// A character that is valid but does not print is
			// replaced or escaped as a whole by -q, and byte by byte
			// by the escapes.
			if r != utf8.RuneError {
				out = append(out, char{s: s[i : i+n]})
				i += n
				continue
			}
			out = append(out, char{s: s[i : i+1]})
			i++
			continue
		}
		out = append(out, char{s: s[i : i+n], width: w, print: true})
		i += n
	}
	return out
}

// Quote returns the name s in the style of q, and the columns that it
// takes on a terminal.
func (q *Quoter) Quote(s string) (string, int) {
	switch q.Style {
	case Shell, ShellAlways:
		return q.shell(s, q.Style == ShellAlways)
	case ShellEscape, ShellEscapeAlways:
		return q.shellEscape(s, q.Style == ShellEscapeAlways)
	case C:
		return q.cStyle(s, `"`)
	case CMaybe:
		for _, c := range q.chars(s) {
			if !c.print || c.s == `"` {
				return q.cStyle(s, `"`)
			}
		}
		return s, q.width(s)
	case Escape:
		return q.cStyle(s, "")
	case Locale:
		return q.locale(s)
	case CLocale:
		if q.UTF8 {
			return q.locale(s)
		}
		return q.cStyle(s, `"`)
	}
	return q.literal(s)
}

// width returns the columns of s as it is.
func (q *Quoter) width(s string) int {
	n := 0
	for _, c := range q.chars(s) {
		n += c.width
	}
	return n
}

// raw returns the character c as the literal and shell styles write it: as
// it is, or ? when -q asks for it.
func (q *Quoter) raw(c char) (string, int) {
	switch {
	case c.print:
		return c.s, c.width
	case q.QMark, q.Newline && c.s == "\n":
		return "?", 1
	}
	return c.s, 0
}

// literal writes s as it is.
func (q *Quoter) literal(s string) (string, int) {
	var b strings.Builder
	n := 0
	for _, c := range q.chars(s) {
		t, w := q.raw(c)
		b.WriteString(t)
		n += w
	}
	return b.String(), n
}

// shellSpecial reports whether the byte c at the index i of a name makes
// the shell styles quote the name.
func shellSpecial(c byte, i int) bool {
	switch c {
	case ' ', '!', '"', '$', '&', '\'', '(', ')', '*', ';', '<', '=', '>', '?', '[', '\\', '^', '`', '|', '\t', '\n', '\v', '\f', '\r':
		return true
	case '#', '~':
		return i == 0
	}
	return false
}

// dqSpecial reports whether the byte c keeps a special meaning inside
// double quotes.
func dqSpecial(c byte) bool {
	return c == '$' || c == '`' || c == '\\' || c == '"' || c == '!'
}

// needsShell reports whether the shell styles quote s, and whether s fits
// in double quotes: it holds a ' and nothing that double quotes change.
// escape is true for the styles that escape the characters that do not
// print, which then need quotes.
func (q *Quoter) needsShell(s string, cs []char, escape bool) (needs, double bool) {
	needs = s == ""
	special, control := false, false
	for i := 0; i < len(s); i++ {
		if shellSpecial(s[i], i) {
			needs = true
		}
		if dqSpecial(s[i]) {
			special = true
		}
	}
	for _, c := range cs {
		if !c.print && escape {
			needs, control = true, true
		}
	}
	return needs, strings.Contains(s, "'") && !special && !control
}

// shell writes s in single quotes when the shell needs them, or always.
// Characters that do not print stay as they are.
func (q *Quoter) shell(s string, always bool) (string, int) {
	cs := q.chars(s)
	needs, double := q.needsShell(s, cs, false)
	if !needs && !always {
		return q.literal(s)
	}
	var b strings.Builder
	n := 2
	if double {
		b.WriteByte('"')
		for _, c := range cs {
			t, w := q.raw(c)
			b.WriteString(t)
			n += w
		}
		b.WriteByte('"')
		return b.String(), n
	}
	b.WriteByte('\'')
	for _, c := range cs {
		if c.s == "'" {
			b.WriteString(`'\''`)
			n += 4
			continue
		}
		t, w := q.raw(c)
		b.WriteString(t)
		n += w
	}
	b.WriteByte('\'')
	return b.String(), n
}

// shellEscape writes s as shell does, with each character that does not
// print in $'...'.
func (q *Quoter) shellEscape(s string, always bool) (string, int) {
	cs := q.chars(s)
	needs, double := q.needsShell(s, cs, true)
	switch {
	case !needs && !always:
		return s, q.width(s)
	case double:
		return `"` + s + `"`, q.width(s) + 2
	}
	var b strings.Builder
	n := 0
	b.WriteByte('\'')
	open := true
	for _, c := range cs {
		if !c.print {
			if open {
				b.WriteString(`'$'`)
				open = false
			}
			for i := 0; i < len(c.s); i++ {
				b.WriteString(escape(c.s[i]))
			}
			continue
		}
		if !open {
			b.WriteString(`''`)
			open = true
		}
		if c.s == "'" {
			b.WriteString(`'\''`)
			continue
		}
		b.WriteString(c.s)
		n += c.width - len(c.s)
	}
	b.WriteByte('\'')
	return b.String(), b.Len() + n
}

// cStyle writes s with the escapes of C, between the quotes quote. The
// style escape has no quotes, and escapes a space.
func (q *Quoter) cStyle(s, quote string) (string, int) {
	var b strings.Builder
	n := 0
	b.WriteString(quote)
	for _, c := range q.chars(s) {
		switch {
		case !c.print:
			for i := 0; i < len(c.s); i++ {
				b.WriteString(escape(c.s[i]))
			}
			continue
		case c.s == `\`:
			b.WriteString(`\\`)
			continue
		case c.s == `"` && quote != "":
			b.WriteString(`\"`)
			continue
		case c.s == " " && quote == "" && q.Space:
			b.WriteString(`\ `)
			continue
		}
		b.WriteString(c.s)
		n += c.width - len(c.s)
	}
	b.WriteString(quote)
	return b.String(), b.Len() + n
}

// locale writes s in the quotes of the locale, as the messages of GNU
// quote a value.
func (q *Quoter) locale(s string) (string, int) {
	t := applet.Quote(s, q.UTF8)
	return t, q.width(t)
}

// escape returns the escape of the byte c that does not print, as C
// writes it.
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

// Quoted reports whether the name t, as a style wrote it, starts with a
// quote that the style added. Then ls moves the names without quotes one
// column right in the formats that align them.
func Quoted(name, t string) bool {
	return t != name && t != "" && (t[0] == '\'' || t[0] == '"')
}
