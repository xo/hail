package rsync

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// glob is a pattern of a filter rule that compiled. It follows the section on
// patterns in the manual: "*" and "?" stop at a slash, and "**" does not.
type glob []globPart

// globPart matches one byte, or a run of bytes when star is not zero.
type globPart struct {
	star byte
	// set holds the bytes that match.
	set *[4]uint64
	c   byte
}

// hasWild reports whether s has a character that makes it a pattern.
func hasWild(s string) bool { return strings.ContainsAny(s, "*?[") }

// compile reads the pattern s. A "[" without an end and a "\" at the end match
// nothing, as in the reference.
func compile(s string) glob {
	var g glob
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '*':
			n := 1
			for i+1 < len(s) && s[i+1] == '*' {
				i++
				n++
			}
			g = append(g, globPart{star: byte(min(n, 2))})
		case '?':
			var set [4]uint64
			for k := range set {
				set[k] = ^uint64(0)
			}
			drop(&set, '/')
			g = append(g, globPart{set: &set})
		case '[':
			set, end := class(s, i)
			if end < 0 {
				return append(g, globPart{set: new([4]uint64)})
			}
			g = append(g, globPart{set: set})
			i = end
		case '\\':
			if i++; i == len(s) {
				return append(g, globPart{set: new([4]uint64)})
			}
			g = append(g, globPart{c: s[i]})
		default:
			g = append(g, globPart{c: c})
		}
	}
	return g
}

func add(set *[4]uint64, c byte)      { set[c>>6] |= 1 << (c & 63) }
func drop(set *[4]uint64, c byte)     { set[c>>6] &^= 1 << (c & 63) }
func has(set *[4]uint64, c byte) bool { return set[c>>6]>>(c&63)&1 != 0 }

// classes holds the names of the classes such as [:alpha:].
var classes = map[string]func(c byte) bool{
	"alnum":  func(c byte) bool { return alpha(c) || digit(c) },
	"alpha":  alpha,
	"blank":  func(c byte) bool { return c == ' ' || c == '\t' },
	"cntrl":  func(c byte) bool { return c < ' ' || c == 0x7f },
	"digit":  digit,
	"graph":  func(c byte) bool { return c > ' ' && c < 0x7f },
	"lower":  func(c byte) bool { return c >= 'a' && c <= 'z' },
	"print":  func(c byte) bool { return c >= ' ' && c < 0x7f },
	"punct":  func(c byte) bool { return c > ' ' && c < 0x7f && !alpha(c) && !digit(c) },
	"space":  func(c byte) bool { return c == ' ' || c >= '\t' && c <= '\r' },
	"upper":  func(c byte) bool { return c >= 'A' && c <= 'Z' },
	"xdigit": func(c byte) bool { return digit(c) || c|0x20 >= 'a' && c|0x20 <= 'f' },
}

func alpha(c byte) bool { return c|0x20 >= 'a' && c|0x20 <= 'z' }
func digit(c byte) bool { return c >= '0' && c <= '9' }

// class reads the class that starts at the index i of s. It returns the index
// of its end, or -1.
func class(s string, i int) (*[4]uint64, int) {
	var set [4]uint64
	i++
	not := i < len(s) && (s[i] == '!' || s[i] == '^')
	if not {
		i++
	}
	for first := true; i < len(s); first = false {
		c := s[i]
		if c == ']' && !first {
			if not {
				for k := range set {
					set[k] = ^set[k]
				}
			}
			drop(&set, '/')
			return &set, i
		}
		if c == '[' && i+1 < len(s) && s[i+1] == ':' {
			if end := strings.Index(s[i:], ":]"); end > 0 {
				f := classes[s[i+2:i+end]]
				if f == nil {
					return nil, -1
				}
				for k := range 256 {
					if f(byte(k)) {
						add(&set, byte(k))
					}
				}
				i += end + 2
				continue
			}
		}
		if c == '\\' && i+1 < len(s) {
			i++
			c = s[i]
		}
		last := c
		if i+2 < len(s) && s[i+1] == '-' && s[i+2] != ']' {
			i += 2
			if last = s[i]; last == '\\' && i+1 < len(s) {
				i++
				last = s[i]
			}
		}
		for k := int(c); k <= int(last); k++ {
			add(&set, byte(k))
		}
		i++
	}
	return nil, -1
}

// match reports whether the whole of s matches. The time is at most the
// product of the two lengths, whatever the pattern is.
func (g glob) match(s string) bool {
	now, next := make([]bool, len(g)+1), make([]bool, len(g)+1)
	// rest marks the parts after a star that can match nothing.
	rest := func(on []bool, k int) {
		for on[k] = true; k < len(g) && g[k].star != 0; {
			k++
			on[k] = true
		}
	}
	rest(now, 0)
	for i := range len(s) {
		c, live := s[i], false
		clear(next)
		for k, p := range g {
			if !now[k] {
				continue
			}
			switch {
			case p.star == 2 || p.star == 1 && c != '/':
				rest(next, k)
				live = true
			case p.star == 0 && (p.set != nil && has(p.set, c) || p.set == nil && p.c == c):
				rest(next, k+1)
				live = true
			}
		}
		if !live {
			return false
		}
		now, next = next, now
	}
	return now[len(g)]
}

// noControls returns the message s without control characters other than the
// line feed. It leaves a name alone that printable made.
func noControls(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		if r != '\n' && unicode.IsControl(r) || r == utf8.RuneError && n == 1 && s[i] < 0xa0 {
			for _, c := range []byte(s[i : i+n]) {
				fmt.Fprintf(&b, `\#%03o`, c)
			}
		} else {
			b.WriteString(s[i : i+n])
		}
		i += n
	}
	return b.String()
}

// printable returns the name s for a terminal: a control character becomes
// \#ooo. When utf is true, UTF-8 text stays as it is. When raw is true, all
// high bytes stay but the controls among them.
func printable(s string, utf, raw bool) string {
	clean := true
	for i := range len(s) {
		if c := s[i]; c < ' ' || c >= 0x7f || c == '\\' {
			clean = false
			break
		}
	}
	if clean {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		c := s[i]
		if c == '\\' && i+4 < len(s) && s[i+1] == '#' && digit(s[i+2]) && digit(s[i+3]) && digit(s[i+4]) {
			b.WriteString(`\#134`)
			i++
			continue
		}
		if c >= ' ' && c < 0x7f {
			b.WriteByte(c)
			i++
			continue
		}
		r, n := utf8.DecodeRuneInString(s[i:])
		good := r != utf8.RuneError && n > 1 && !unicode.Is(unicode.C, r)
		if good && utf {
			b.WriteString(s[i : i+n])
			i += n
			continue
		}
		if raw && c >= 0xa0 {
			b.WriteByte(c)
			i++
			continue
		}
		b.WriteString(`\#`)
		b.WriteByte('0' + c>>6)
		b.WriteByte('0' + c>>3&7)
		b.WriteByte('0' + c&7)
		i++
	}
	return b.String()
}
