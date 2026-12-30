package infocmp

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// The limits of the strings that show control characters with a "^".
const (
	minCarets = 4
	maxCarets = 10
)

// printable reports whether c is a printable character of ASCII.
func printable(c byte) bool { return c >= ' ' && c < 0x7f }

// expand returns the string s in the source form. info is false for the form
// of the names of the variables of C, which escapes less. numbers is as in
// format.
func expand(s string, info bool, numbers int) string {
	var b []byte
	at := func(i int) byte {
		if i >= 0 && i < len(s) {
			return s[i]
		}
		return 0
	}
	// octals holds the control characters that are written as \ooo.
	type octal struct {
		c  byte
		at int
	}
	var octals []octal
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '%' && printable(at(i+1)):
			b = append(b, c)
			i++
			text, used := constant(s[i:], numbers)
			b = append(b, text...)
			i += used - 1
		case c == 0x80:
			b = append(b, `\0`...)
		case c == 0x1b:
			b = append(b, `\E`...)
		case c == '\\' && info && at(i-1) != '^':
			b = append(b, `\\`...)
		case c == ' ' && info && (i == 0 || strings.Trim(s[i:], " ") == ""):
			b = append(b, `\s`...)
		case (c == ',' || c == '^') && info:
			b = append(b, '\\', c)
		case printable(c) && c != ',' && c != '^' && (info || c != ':' && c != '!'):
			b = append(b, c)
		case c == '\r':
			b = append(b, `\r`...)
		case c == '\n':
			b = append(b, `\n`...)
		case c < ' ' && at(i+1) >= '0' && at(i+1) <= '9':
			b = append(b, '^', c+'@')
		default:
			if len(octals) < maxCarets && (info && c == 0x7f || c < ' ') {
				octals = append(octals, octal{c, len(b)})
			}
			b = fmt.Appendf(b, `\%03o`, c)
		}
	}
	// A short string that is mostly control characters is easier to read
	// with "^".
	if len(octals) > 0 && (!info || len(b)-4*len(octals) < minCarets) {
		for _, o := range slices.Backward(octals) {
			b[o.at], b[o.at+1] = '^', o.c^'@'
			b = slices.Delete(b, o.at+2, o.at+4)
		}
	}
	return string(b)
}

// constant returns the start of the operator s, which follows a "%", in the
// source form, and the number of bytes of s that it stands for.
func constant(s string, numbers int) (string, int) {
	switch {
	case numbers < 0:
		if len(s) > 2 && s[0] == '\'' && s[1] != '\\' && printable(s[1]) && s[2] == '\'' {
			return "{" + strconv.Itoa(int(s[1])) + "}", 3
		}
	case numbers > 0:
		if end := strings.IndexByte(s, '}'); end > 1 && s[0] == '{' && s[1] >= '0' && s[1] <= '9' {
			if n, err := strconv.ParseInt(s[1:end], 0, 32); err == nil && n < 0x7f && printable(byte(n)) {
				if n == '\\' || n == '\'' {
					return `'\` + string(rune(n)) + "'", end + 1
				}
				return "'" + string(rune(n)) + "'", end + 1
			}
		}
	case s[0] == ',':
		return `\,`, 1
	}
	return s[:1], 1
}
