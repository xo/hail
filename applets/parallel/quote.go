package parallel

import (
	"runtime"
	"strings"
)

// quoteStyle is the way in which a shell reads a quoted text.
type quoteStyle byte

// The styles of quotes.
const (
	// quotePOSIX is the style of sh, bash, zsh, ksh and hail.
	quotePOSIX quoteStyle = iota
	// quoteCsh is the style of csh and tcsh.
	quoteCsh
	// quoteRc is the style of rc.
	quoteRc
	// quoteFish is the style of fish.
	quoteFish
)

// quoter quotes a text for a shell.
type quoter struct {
	style quoteStyle
}

// quote returns s in the form that the shell reads as one word with the
// bytes of s. The word is s itself when no byte of s means something to a
// shell.
func (q *quoter) quote(s string) string {
	if s == "" {
		return "''"
	}
	safe := true
	for i := 0; i < len(s) && safe; i++ {
		safe = plainByte(s[i])
	}
	if safe {
		return s
	}
	switch q.style {
	case quoteCsh:
		return quoteForCsh(s)
	case quoteRc:
		return "'" + strings.ReplaceAll(s, "'", "''") + "'"
	case quoteFish:
		return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(s) + "'"
	}
	var b strings.Builder
	b.Grow(len(s) + 2)
	for s != "" {
		n := strings.IndexByte(s, '\'')
		if n < 0 {
			n = len(s)
		}
		if n > 0 {
			b.WriteByte('\'')
			b.WriteString(splitCRLF(s[:n], runtime.GOOS))
			b.WriteByte('\'')
			s = s[n:]
		}
		n = len(s) - len(strings.TrimLeft(s, "'"))
		if n > 0 {
			b.WriteByte('"')
			b.WriteString(s[:n])
			b.WriteByte('"')
			s = s[n:]
		}
	}
	return b.String()
}

// splitCRLF ends the quotes between a carriage return and a newline of s, and
// starts them again, when goos is Windows. A shell there reads the two bytes in a
// script as one newline.
func splitCRLF(s, goos string) string {
	if goos != "windows" {
		return s
	}
	return strings.ReplaceAll(s, "\r\n", "\r''\n")
}

// plainByte reports whether no shell gives c a meaning.
func plainByte(c byte) bool {
	return digit(c) || letter(c) || strings.IndexByte("-+./", c) >= 0
}

// quoteForCsh quotes s for csh. A backslash quotes one byte, also "!", which
// csh reads inside quotes too. A newline needs quotes and a backslash.
func quoteForCsh(s string) string {
	var b strings.Builder
	for i := range len(s) {
		switch c := s[i]; {
		case c == '\n':
			b.WriteString("\"\\\n\"")
		case plainByte(c) || c >= 0x80:
			b.WriteByte(c)
		default:
			b.WriteByte('\\')
			b.WriteByte(c)
		}
	}
	return b.String()
}
