package syntax

import "strings"

// SubscriptEnd returns the offset of the "]" that closes the subscript that
// starts with the "[" at the offset open of s, as skipsubscript of bash
// finds it. A "[" inside opens one more level. A backslash escapes the
// byte after it. Quotes, `...`, $(...) and ${...} hide the brackets inside
// them, with the quotes and the expansions that they hold in turn, as in
// "${w#"["}". SubscriptEnd returns false when no "]" closes the subscript.
func SubscriptEnd(s string, open int) (int, bool) {
	depth := 0
	for i := open; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '\'', '"', '`', '$':
			end, ok := skipQuoted(s, i)
			if !ok {
				return 0, false
			}
			i = end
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

// skipQuoted returns the offset of the last byte of the quoted text or the
// expansion that starts at i of s: '...', "...", `...`, $(...) or ${...}.
// For a $ that starts neither, it returns i. It reports false when the
// text does not end.
func skipQuoted(s string, i int) (int, bool) {
	switch s[i] {
	case '\'':
		end := strings.IndexByte(s[i+1:], '\'')
		if end < 0 {
			return 0, false
		}
		return i + end + 1, true
	case '`':
		for j := i + 1; j < len(s); j++ {
			switch s[j] {
			case '\\':
				j++
			case '`':
				return j, true
			}
		}
		return 0, false
	case '"':
		for j := i + 1; j < len(s); j++ {
			switch s[j] {
			case '\\':
				j++
			case '"':
				return j, true
			case '$', '`':
				end, ok := skipQuoted(s, j)
				if !ok {
					return 0, false
				}
				j = end
			}
		}
		return 0, false
	case '$':
		if i+1 >= len(s) || s[i+1] != '(' && s[i+1] != '{' {
			return i, true
		}
		o, c := s[i+1], byte(')')
		if o == '{' {
			c = '}'
		}
		n := 0
		for j := i + 1; j < len(s); j++ {
			switch s[j] {
			case '\\':
				j++
			case '\'', '"', '`':
				end, ok := skipQuoted(s, j)
				if !ok {
					return 0, false
				}
				j = end
			case '$':
				if j+1 < len(s) && (s[j+1] == '(' || s[j+1] == '{') {
					end, ok := skipQuoted(s, j)
					if !ok {
						return 0, false
					}
					j = end
				}
			case o:
				n++
			case c:
				if n--; n == 0 {
					return j, true
				}
			}
		}
		return 0, false
	}
	return i, true
}
