package tr

import (
	"fmt"
	"strconv"
	"strings"
)

// The kinds of the parts of a set.
const (
	partChar = iota
	partRange
	partClass
	partEquiv
	partRepeat
)

// part is one part of a set: a byte, a range, a class, an equivalence
// class or a repeat.
type part struct {
	kind int
	// lo and hi are the byte or the ends of the range, or the byte of an
	// equivalence class or of a repeat.
	lo, hi byte
	// class names the class.
	class string
	// count is the count of a repeat, 0 for [c*] that fills.
	count uint64
}

// setError is an error in a set, with the text of GNU.
type setError struct {
	msg string
}

func (e *setError) Error() string {
	return e.msg
}

// classes holds the names of the classes, as tr takes them.
var classes = []string{"alnum", "alpha", "blank", "cntrl", "digit", "graph", "lower",
	"print", "punct", "space", "upper", "xdigit"}

// inClass reports whether the byte c is in the class name, in the C
// locale.
func inClass(name string, c byte) bool {
	switch name {
	case "alnum":
		return inClass("alpha", c) || inClass("digit", c)
	case "alpha":
		return inClass("lower", c) || inClass("upper", c)
	case "blank":
		return c == ' ' || c == '\t'
	case "cntrl":
		return c < 0x20 || c == 0x7f
	case "digit":
		return '0' <= c && c <= '9'
	case "graph":
		return c > 0x20 && c < 0x7f
	case "lower":
		return 'a' <= c && c <= 'z'
	case "print":
		return c >= 0x20 && c < 0x7f
	case "punct":
		return inClass("graph", c) && !inClass("alnum", c)
	case "space":
		return c == ' ' || '\t' <= c && c <= '\r'
	case "upper":
		return 'A' <= c && c <= 'Z'
	case "xdigit":
		return inClass("digit", c) || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F'
	}
	return false
}

// unescaped is one byte of a set after the escapes, and whether it came
// from an escape, which keeps it from starting a construct.
type unescaped struct {
	c       byte
	escaped bool
}

// unescape reads the escapes of the set s. warn takes each warning.
func unescape(s string, warn func(string)) []unescaped {
	var out []unescaped
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c != '\\' {
			out = append(out, unescaped{c: c})
			continue
		}
		if i+1 >= len(s) {
			warn("warning: an unescaped backslash at end of string is not portable")
			out = append(out, unescaped{c: '\\', escaped: true})
			continue
		}
		i++
		e := s[i]
		switch e {
		case 'a':
			c = '\a'
		case 'b':
			c = '\b'
		case 'f':
			c = '\f'
		case 'n':
			c = '\n'
		case 'r':
			c = '\r'
		case 't':
			c = '\t'
		case 'v':
			c = '\v'
		case '0', '1', '2', '3', '4', '5', '6', '7':
			j := i
			for j < len(s) && j < i+3 && '0' <= s[j] && s[j] <= '7' {
				j++
			}
			v, _ := strconv.ParseUint(s[i:j], 8, 16)
			if v > 255 {
				warn(fmt.Sprintf("warning: the ambiguous octal escape \\%s is being\n\tinterpreted as the 2-byte sequence \\0%s, %c",
					s[i:j], s[i:i+2], s[i+2]))
				j--
				v, _ = strconv.ParseUint(s[i:j], 8, 16)
			}
			c = byte(v)
			i = j - 1
		default:
			c = e
		}
		out = append(out, unescaped{c: c, escaped: true})
	}
	return out
}

// show returns the byte c as GNU shows it in a message: as it is when it
// prints, and as an octal escape otherwise.
func show(c byte) string {
	if c >= 0x20 && c < 0x7f {
		return string(c)
	}
	return fmt.Sprintf("\\%03o", c)
}

// parseSet reads the set s into its parts. quote quotes a value in a
// message.
func parseSet(s string, warn func(string), quote func(string) string) ([]part, error) {
	u := unescape(s, warn)
	var parts []part
	for i := 0; i < len(u); {
		if p, n, ok, err := construct(u[i:], quote); err != nil {
			return nil, err
		} else if ok {
			parts = append(parts, p)
			i += n
			continue
		}
		c := u[i].c
		if i+2 < len(u) && u[i+1].c == '-' && !u[i+1].escaped {
			hi := u[i+2].c
			if hi < c {
				return nil, &setError{fmt.Sprintf("range-endpoints of '%s-%s' are in reverse collating sequence order",
					show(c), show(hi))}
			}
			parts = append(parts, part{kind: partRange, lo: c, hi: hi})
			i += 3
			continue
		}
		parts = append(parts, part{kind: partChar, lo: c})
		i++
	}
	return parts, nil
}

// construct reads a construct in brackets at the start of u: [:class:],
// [=c=], [c*n] or [c*]. ok is false when u does not start with one.
func construct(u []unescaped, quote func(string) string) (p part, n int, ok bool, err error) {
	if len(u) < 3 || u[0].c != '[' || u[0].escaped {
		return part{}, 0, false, nil
	}
	if (u[1].c == ':' || u[1].c == '=') && !u[1].escaped {
		delim := u[1].c
		for j := 2; j+1 < len(u); j++ {
			if u[j].c == delim && u[j+1].c == ']' && !u[j].escaped && !u[j+1].escaped {
				var b strings.Builder
				for _, x := range u[2:j] {
					b.WriteByte(x.c)
				}
				name := b.String()
				if j == 2 && delim == ':' {
					return part{}, 0, false, &setError{"missing character class name '[::]'"}
				}
				if j == 2 {
					return part{}, 0, false, &setError{"missing equivalence class character '[==]'"}
				}
				if delim == ':' {
					for _, c := range classes {
						if c == name {
							return part{kind: partClass, class: name}, j + 2, true, nil
						}
					}
					return part{}, 0, false, &setError{"invalid character class " + quote(name)}
				}
				if len(name) != 1 {
					return part{}, 0, false, &setError{name + ": equivalence class operand must be a single character"}
				}
				return part{kind: partEquiv, lo: name[0]}, j + 2, true, nil
			}
		}
		return part{}, 0, false, nil
	}
	if u[2].c != '*' || u[2].escaped {
		return part{}, 0, false, nil
	}
	for j := 3; j < len(u); j++ {
		if u[j].c != ']' || u[j].escaped {
			continue
		}
		var b strings.Builder
		for _, x := range u[3:j] {
			b.WriteByte(x.c)
		}
		digits := b.String()
		var count uint64
		if digits != "" {
			base := 10
			if digits[0] == '0' {
				base = 8
			}
			v, perr := strconv.ParseUint(digits, base, 64)
			if perr != nil || strings.Trim(digits, "0123456789") != "" {
				return part{}, 0, false, &setError{"invalid repeat count " + quote(digits) + " in [c*n] construct"}
			}
			count = v
		}
		return part{kind: partRepeat, lo: u[1].c, count: count}, j + 1, true, nil
	}
	return part{}, 0, false, nil
}

// expand returns the first max bytes of the parts, in order. A repeat that
// fills gives fill bytes.
func expand(parts []part, fill, max uint64) []byte {
	var out []byte
	for _, p := range parts {
		if uint64(len(out)) >= max {
			break
		}
		switch p.kind {
		case partChar, partEquiv:
			out = append(out, p.lo)
		case partRange:
			for c := int(p.lo); c <= int(p.hi); c++ {
				out = append(out, byte(c))
			}
		case partClass:
			for c := 0; c < 256; c++ {
				if inClass(p.class, byte(c)) {
					out = append(out, byte(c))
				}
			}
		case partRepeat:
			n := p.count
			if n == 0 {
				n = fill
			}
			for ; n > 0 && uint64(len(out)) < max; n-- {
				out = append(out, p.lo)
			}
		}
	}
	if uint64(len(out)) > max {
		out = out[:max]
	}
	return out
}

// members returns the bytes that are in the parts.
func members(parts []part) *[256]bool {
	var in [256]bool
	for _, c := range expand(parts, 1, 1<<20) {
		in[c] = true
	}
	for _, p := range parts {
		if p.kind == partRepeat {
			in[p.lo] = true
		}
	}
	return &in
}

// size returns the number of bytes of the parts, without a repeat that
// fills.
func size(parts []part) uint64 {
	var n uint64
	for _, p := range parts {
		switch p.kind {
		case partRange:
			n += uint64(p.hi) - uint64(p.lo) + 1
		case partClass:
			for c := 0; c < 256; c++ {
				if inClass(p.class, byte(c)) {
					n++
				}
			}
		case partRepeat:
			if n += p.count; n < p.count {
				return ^uint64(0)
			}
		default:
			n++
		}
	}
	return n
}
