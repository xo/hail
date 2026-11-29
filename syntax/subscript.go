package syntax

import "strings"

// SubscriptEnd returns the offset of the "]" that closes the subscript that
// starts with the "[" at the offset open of s, as skipsubscript of bash
// finds it. A "[" inside opens one more level. A backslash escapes the
// byte after it. Quotes, `...`, $(...) and ${...} hide the brackets inside
// them. SubscriptEnd returns false when no "]" closes the subscript.
func SubscriptEnd(s string, open int) (int, bool) {
	depth := 0
	for i := open; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '\'':
			end := strings.IndexByte(s[i+1:], '\'')
			if end < 0 {
				return 0, false
			}
			i += end + 1
		case '`':
			end := strings.IndexByte(s[i+1:], '`')
			if end < 0 {
				return 0, false
			}
			i += end + 1
		case '"':
			j := i + 1
			for j < len(s) && s[j] != '"' {
				if s[j] == '\\' {
					j++
				}
				j++
			}
			if j >= len(s) {
				return 0, false
			}
			i = j
		case '$':
			if i+1 >= len(s) || s[i+1] != '(' && s[i+1] != '{' {
				continue
			}
			o, c := s[i+1], byte(')')
			if o == '{' {
				c = '}'
			}
			n := 0
			j := i + 1
			for ; j < len(s); j++ {
				if s[j] == o {
					n++
				} else if s[j] == c {
					if n--; n == 0 {
						break
					}
				}
			}
			if j >= len(s) {
				return 0, false
			}
			i = j
		case '[':
			depth++
		case ']':
			if depth--; depth == 0 {
				return i, true
			}
		}
	}
	return 0, false
}
