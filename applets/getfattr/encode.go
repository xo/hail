package getfattr

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// errEncoding is the error of a value that does not decode.
var errEncoding = errors.New("bad input encoding")

// printable returns s with each byte of set written as a backslash and
// three octal digits, which [unescapeName] and
// [unescape] read back. For a terminal, it writes
// each other control character so, too.
func printable(s, set string, tty bool) string {
	if !strings.ContainsAny(s, set) && !tty {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		n := 1
		escape := strings.IndexByte(set, s[i]) >= 0
		if tty && !escape {
			n, escape = control(s[i:])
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

// control returns the length of the character at the start of s, and
// whether a terminal could act on it: a control character, or a byte that is
// not UTF-8.
func control(s string) (int, bool) {
	r, n := utf8.DecodeRuneInString(s)
	return n, r == utf8.RuneError && n == 1 || !unicode.IsPrint(r)
}

// safeText returns s for a terminal, with each character that is not
// printable written as octal escapes, except those of keep.
func safeText(s, keep string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		n, escape := control(s[i:])
		if n == 1 && strings.IndexByte(keep, s[i]) >= 0 {
			escape = false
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

// isText reports whether getfattr shows the value v as text without -e. At
// most one byte in eight is then not a printable character of ASCII. A NUL
// at the end does not count.
func isText(v []byte) bool {
	v = bytes.TrimSuffix(v, []byte{0})
	bad := 0
	for _, c := range v {
		if c < ' ' || c > '~' {
			bad++
		}
	}
	return bad*8 <= len(v)
}

// encode returns the value v in the encoding enc of -e, or in the one that
// fits it when enc is empty.
func encode(v []byte, enc string, tty bool) string {
	switch {
	case enc == "hex":
		return "0x" + hex.EncodeToString(v)
	case enc == "base64", enc == "" && !isText(v):
		return "0s" + base64.StdEncoding.EncodeToString(v)
	}
	v = bytes.TrimSuffix(v, []byte{0})
	var b strings.Builder
	b.WriteByte('"')
	for len(v) > 0 {
		i := bytes.IndexAny(v, "\"\\")
		if i < 0 {
			i = len(v)
		}
		b.WriteString(printable(string(v[:i]), "\x00\n\r", tty))
		if i == len(v) {
			break
		}
		b.WriteByte('\\')
		b.WriteByte(v[i])
		v = v[i+1:]
	}
	b.WriteByte('"')
	return b.String()
}

// decode returns the value that the text s of -v or of a dump holds: in hex
// after 0x, in base64 after 0s, and as text otherwise.
func decode(s string) ([]byte, error) {
	if len(s) >= 2 && s[0] == '0' {
		switch s[1] {
		case 'x', 'X':
			v, err := hex.DecodeString(strings.NewReplacer(" ", "", "\t", "", "\n", "").Replace(s[2:]))
			if err != nil {
				return nil, errEncoding
			}
			return v, nil
		case 's', 'S':
			return decodeBase64(s[2:])
		}
	}
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		s = s[1 : len(s)-1]
	}
	return []byte(unescape(s)), nil
}

// decodeBase64 returns the bytes that s holds in base64. White space can
// stand between two groups of four characters, and not in one. After a group
// with padding comes no other group.
func decodeBase64(s string) ([]byte, error) {
	const space = " \t\n\v\f\r"
	var out []byte
	for s = strings.TrimLeft(s, space); s != ""; s = strings.TrimLeft(s, space) {
		if len(s) < 4 {
			return nil, errEncoding
		}
		group := s[:4]
		s = s[4:]
		if group != "====" {
			if strings.ContainsAny(group, "\r\n") {
				// The package base64 skips these.
				return nil, errEncoding
			}
			v, err := base64.StdEncoding.Strict().DecodeString(group)
			if err != nil {
				return nil, errEncoding
			}
			out = append(out, v...)
		}
		if strings.HasSuffix(group, "=") && strings.Trim(s, space) != "" {
			return nil, errEncoding
		}
	}
	return out, nil
}

// octal returns the byte that the octal digits at the start of s name, and
// the number of the digits, of which it reads at most three.
func octal(s string) (c byte, n int) {
	for n < 3 && n < len(s) && s[n] >= '0' && s[n] <= '7' {
		c = c<<3 | (s[n] - '0')
		n++
	}
	return c, n
}

// unescapeName returns the name s of a file or an attribute, with each
// backslash and three octal digits as the byte that they name. Another
// backslash stays.
func unescapeName(s string) string {
	if strings.IndexByte(s, '\\') < 0 {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' {
			if c, n := octal(s[i+1:]); n == 3 {
				b.WriteByte(c)
				i += n
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// unescape returns the text s of a value, with each backslash and one to
// three octal digits as the byte that they name. A backslash before a
// backslash or a quote goes away. Another backslash stays.
func unescape(s string) string {
	if strings.IndexByte(s, '\\') < 0 {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			if c, n := octal(s[i+1:]); n > 0 {
				b.WriteByte(c)
				i += n
				continue
			}
			if s[i+1] == '\\' || s[i+1] == '"' {
				i++
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
