package gpgv

import (
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/xo/hail/applets/internal/date"
)

// text returns s for a message, with each character that is no text as an
// escape, so that no name in a file and no argument can change a terminal
// (D82).
func (g *gpgv) text(s string) string {
	return g.escape(s, false)
}

// userText returns the text s of a user ID for a message, as gpgv writes it:
// with two backslashes for each one, also for that of an escape. In the
// locale C, a character of Latin-1 is one byte, and any other one is the
// escapes of its bytes.
func (g *gpgv) userText(s []byte) string {
	return g.escape(string(s), true)
}

// escape is text, and with user it is userText.
func (g *gpgv) escape(s string, user bool) string {
	var b strings.Builder
	slash := `\`
	if user {
		slash = `\\`
	}
	utf := g.inv.UTF8()
	for len(s) > 0 {
		r, n := utf8.DecodeRuneInString(s)
		c := s[:n]
		s = s[n:]
		switch {
		case r == '\\' && user:
			b.WriteString(slash)
		case r >= ' ' && r < 0x7f:
			b.WriteString(c)
		case r < ' ' && strings.IndexByte("\b\n\v\f\r", c[0]) >= 0:
			b.WriteString(slash + string("bnvfr"[strings.IndexByte("\b\n\v\f\r", c[0])]))
		case r == 0:
			b.WriteString(slash + "0")
		case r > 0x9f && utf && safe(r, n):
			b.WriteString(c)
		case r > 0x9f && r <= 0xff && user && safe(r, n):
			b.WriteByte(byte(r))
		default:
			for _, d := range []byte(c) {
				fmt.Fprintf(&b, "%sx%02x", slash, d)
			}
		}
	}
	return b.String()
}

// safe reports whether the character r of n bytes is text: valid, and no
// control character and no character that changes the order of the text, such
// as U+202E.
func safe(r rune, n int) bool {
	return !(r == utf8.RuneError && n == 1) && !unicode.In(r, unicode.Cc, unicode.Cf, unicode.Co, unicode.Zl, unicode.Zp)
}

// field returns s for a status line, with %XX for each control character and
// for the percent sign. With space it also escapes the space.
func field(s []byte, space bool) string {
	var b strings.Builder
	for len(s) > 0 {
		r, n := utf8.DecodeRune(s)
		c := s[:n]
		s = s[n:]
		switch {
		case r == ' ' && !space, r > ' ' && r < 0x7f && r != '%', r > 0x9f && safe(r, n):
			b.Write(c)
		default:
			for _, d := range c {
				fmt.Fprintf(&b, "%%%02X", d)
			}
		}
	}
	return b.String()
}

// moment returns the time t, in seconds since 1970, as gpgv writes it in a
// message.
func (g *gpgv) moment(t int64) string {
	s, err := date.String(time.Unix(t, 0).In(g.inv.Zone()), "%a %b %e %H:%M:%S %Y %Z")
	if err != nil {
		return "?"
	}
	return s
}

// day returns the day of t in UTC, as a status line has it.
func day(t int64) string {
	return time.Unix(t, 0).UTC().Format("2006-01-02")
}

// stamp returns the time t in UTC, as gpgv writes the end of a key.
func stamp(t int64) string {
	return time.Unix(t, 0).UTC().Format("2006-01-02 15:04:05")
}
