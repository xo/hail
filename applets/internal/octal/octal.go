// Package octal writes the names of files and other data with octal escapes,
// as the programs of attr and acl do, so that no control character of them
// reaches a terminal (D82).
package octal

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Escape returns s with each byte of set as a backslash and three octal
// digits. For a terminal, which tty says, it writes each other character that
// is not printable, and each byte that is not UTF-8, in this way too.
func Escape(s, set string, tty bool) string {
	if !strings.ContainsAny(s, set) && !tty {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		n := 1
		escape := strings.IndexByte(set, s[i]) >= 0
		if tty && !escape {
			n, escape = Control(s[i:])
		}
		for _, c := range []byte(s[i : i+n]) {
			if escape {
				fmt.Fprintf(&b, "\\%03o", c)
			} else {
				b.WriteByte(c)
			}
		}
		i += n
	}
	return b.String()
}

// Control returns the length of the character at the start of s, and whether
// a terminal could act on it: a control character, or a byte that is not
// UTF-8.
func Control(s string) (int, bool) {
	r, n := utf8.DecodeRuneInString(s)
	return n, r == utf8.RuneError && n == 1 || !unicode.IsPrint(r)
}
