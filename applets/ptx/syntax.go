package ptx

import (
	"strings"

	"github.com/xo/hail/regex"
)

// errBadPattern is the error of glibc for a bracket that the pattern ends
// in at once, such as "[" or "[^".
var errBadPattern = &regex.Error{Msg: "Invalid regular expression"}

// compile compiles the expression expr, which GNU ptx reads in the syntax
// of GNU Emacs, with the package regex, which reads a BRE of GNU. fold
// matches a letter in either case, as -f asks. anchored matches only at
// the start of the text, as re_match does. ^ and $ also match at a
// newline, as in GNU ptx.
func compile(expr string, fold, anchored bool) (*regex.Regexp, error) {
	bre, err := translate(expr)
	if err != nil {
		return nil, err
	}
	flags := regex.ExprSyntax | regex.NewlineAnchor
	if fold {
		flags |= regex.ICase
	}
	if anchored {
		flags |= regex.Anchored
	}
	return regex.Compile(bre, flags)
}

// translate turns an expression in the syntax of GNU Emacs into a BRE of
// GNU. The two differ in these ways:
//
//   - In Emacs, + and ? repeat, and \+ and \? are literals. A BRE has the
//     reverse.
//   - Emacs has no intervals: { and \{ are both a literal {.
//   - Emacs has no classes such as [:alpha:] in a bracket: [[:alpha:]]
//     holds the characters "[:alph" and a "]" follows it.
//   - In Emacs, . matches any character but a newline.
//   - A backslash at the end of the expression adds nothing.
func translate(expr string) (string, error) {
	var b strings.Builder
	for i := 0; i < len(expr); i++ {
		c := expr[i]
		switch c {
		case '\\':
			if i+1 >= len(expr) {
				return b.String(), nil
			}
			i++
			c = expr[i]
			switch {
			case strings.IndexByte("()|123456789wWsS<>bB`'", c) >= 0:
				b.WriteByte('\\')
				b.WriteByte(c)
			case strings.IndexByte(".[]\\*^$", c) >= 0:
				b.WriteByte('\\')
				b.WriteByte(c)
			default:
				b.WriteByte(c)
			}
		case '+', '?':
			b.WriteByte('\\')
			b.WriteByte(c)
		case '.':
			b.WriteString("[^\n]")
		case '[':
			n, err := bracket(&b, expr[i:])
			if err != nil {
				return "", err
			}
			i += n - 1
		default:
			b.WriteByte(c)
		}
	}
	return b.String(), nil
}

// bracket writes the bracket expression at the start of s, in the syntax of
// Emacs, as a BRE, and returns its length in s. A bracket without its end
// goes out as it is, and the package regex then gives the error of glibc.
func bracket(b *strings.Builder, s string) (int, error) {
	i := 1
	neg := i < len(s) && s[i] == '^'
	if neg {
		i++
	}
	if i >= len(s) {
		return 0, errBadPattern
	}
	var items []string
	for first := true; ; first = false {
		if i >= len(s) {
			b.WriteString(s)
			return len(s), nil
		}
		if s[i] == ']' && !first {
			i++
			break
		}
		n := element(s[i:])
		if n == 0 {
			b.WriteString(s)
			return len(s), nil
		}
		item := s[i : i+n]
		i += n
		if i+1 < len(s) && s[i] == '-' && s[i+1] != ']' {
			m := element(s[i+1:])
			if m == 0 {
				b.WriteString(s)
				return len(s), nil
			}
			item += s[i : i+1+m]
			i += 1 + m
		}
		items = append(items, item)
	}
	// A literal [ before a : would start a class in a BRE. It goes last,
	// before a final -, where nothing can follow it.
	var rest []string
	brackets := 0
	for _, item := range items {
		if item == "[" {
			brackets++
			continue
		}
		rest = append(rest, item)
	}
	b.WriteByte('[')
	if neg {
		b.WriteByte('^')
	}
	switch {
	case brackets == 0:
		b.WriteString(strings.Join(rest, ""))
	case len(rest) == 0 || !neg && strings.HasPrefix(rest[0], "^"):
		b.WriteByte('[')
		b.WriteString(strings.Join(rest, ""))
	case rest[len(rest)-1] == "-":
		b.WriteString(strings.Join(rest[:len(rest)-1], ""))
		b.WriteString("[-")
	default:
		b.WriteString(strings.Join(rest, ""))
		b.WriteByte('[')
	}
	b.WriteByte(']')
	return i, nil
}

// element returns the length of the element at the start of s in a
// bracket: a collating element such as [.a.], an equivalence class such as
// [=a=], or one byte. It returns 0 for an element without its end.
func element(s string) int {
	if len(s) >= 2 && s[0] == '[' && (s[1] == '.' || s[1] == '=') {
		end := strings.Index(s[2:], s[1:2]+"]")
		if end < 0 {
			return 0
		}
		return end + 4
	}
	return 1
}

// unescape reads the escapes that GNU ptx reads in the values of -F, -S and
// -W: \a, \b, \f, \n, \r, \t and \v, \x and up to three hex digits, \0
// and up to three octal digits, and \c, which ends the value. Any other
// backslash stays with the byte after it, and a backslash at the end goes
// away. The value ends at a NUL byte, as a string of C does.
func unescape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c != '\\' {
			if c == 0 {
				break
			}
			b.WriteByte(c)
			continue
		}
		if i+1 >= len(s) {
			break
		}
		i++
		c = s[i]
		switch c {
		case 'a', 'b', 'f', 'n', 'r', 't', 'v':
			b.WriteByte("\a\b\f\n\r\t\v"[strings.IndexByte("abfnrtv", c)])
			continue
		case 'c':
			return b.String()
		case 'x', '0':
			base := 16
			if c == '0' {
				base = 8
			}
			v, n := 0, 0
			for n < 3 && i+1 < len(s) && digit(s[i+1], base) >= 0 {
				v = v*base + digit(s[i+1], base)
				i++
				n++
			}
			if c == 'x' && n == 0 {
				b.WriteString("\\x")
				continue
			}
			if byte(v) == 0 {
				return b.String()
			}
			b.WriteByte(byte(v))
			continue
		}
		b.WriteByte('\\')
		b.WriteByte(c)
	}
	return b.String()
}
