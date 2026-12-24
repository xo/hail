package sftp

import (
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/xo/hail/applets/internal/width"
)

// Printer writes text that can hold names from the other side, so that a
// name cannot send a control sequence to the terminal, as mprintf of
// OpenSSH does.
type Printer struct {
	// W gets the text.
	W io.Writer
	// UTF8 is true in a locale of UTF-8. In another locale each byte that
	// is not ASCII becomes a backslash and three octal digits.
	UTF8 bool
}

// Printf writes the text of format and args. A nil Printer writes nothing.
func (p *Printer) Printf(format string, args ...any) {
	if p != nil {
		_, _ = io.WriteString(p.W, p.Safe(fmt.Sprintf(format, args...)))
	}
}

// Safe returns s with each character that does not print as octal digits,
// except for a newline, a carriage return and a tab.
func (p *Printer) Safe(s string) string {
	t, _ := p.fit(s, -1)
	return t
}

// fit returns the text of Safe cut to at most cols columns, and its width.
// A tab and a line end then also become digits. A negative cols cuts
// nothing.
func (p *Printer) fit(s string, cols int) (string, int) {
	var b strings.Builder
	total := 0
	for len(s) > 0 {
		r, n := rune(s[0]), 1
		if p.UTF8 {
			r, n = utf8.DecodeRuneInString(s)
		}
		w := -1
		switch {
		case r == utf8.RuneError && n == 1, !p.UTF8 && r >= utf8.RuneSelf:
		case cols < 0 && (r == '\n' || r == '\r' || r == '\t'):
			w = 0
		default:
			w = width.Rune(r)
		}
		text := s[:n]
		if w < 0 {
			text = ""
			for i := range n {
				text += fmt.Sprintf("\\%03o", s[i])
			}
			w = len(text)
		}
		if cols >= 0 && total+w > cols {
			break
		}
		b.WriteString(text)
		total += w
		s = s[n:]
	}
	return b.String(), total
}
