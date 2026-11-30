package pattern

// MatchHistIgnore reports whether line matches a pattern of list, the
// value of HISTIGNORE, as bash decides whether to keep a line out of the
// history. The colons of list separate the patterns, except a colon that
// a backslash escapes, and one inside quotes or a bracket expression, or
// inside a form of extglob when mode has ExtGlob (splitColons). The backslash stays, so that "\:" matches
// a colon. An empty pattern matches nothing. The pattern "&" matches when line is
// previous, the line before it in the history. Any other pattern must
// match the whole line, in the mode mode.
func MatchHistIgnore(list, line, previous string, mode Mode) bool {
	for _, p := range splitColons(list, mode&ExtGlob != 0) {
		switch p {
		case "":
		case "&":
			if line == previous {
				return true
			}
		default:
			if Match(p, line, mode) {
				return true
			}
		}
	}
	return false
}

// splitColons splits list at the colons that separate its patterns, as
// split_ignorespec of bash does with skip_to_delim. A colon that a
// backslash escapes, or that is inside quotes, a bracket expression such
// as [[:space:]], separates nothing. With extglob, neither does a colon in
// a form of extglob such as @(a|b:c), as skip_to_delim of bash skips such a
// form only when extglob is on. Each pattern keeps its text as it is
// written.
func splitColons(list string, extglob bool) []string {
	var out []string
	start := 0
	for i := 0; i < len(list); {
		c := list[i]
		switch {
		case c == '\\':
			i += 2
		case c == '\'' || c == '"':
			i = skipQuote(list, i)
		case c == '[':
			if end, ok := bracketEnd(list, i); ok {
				i = end
			} else {
				i++
			}
		case extglob && isExtOp(c) && i+1 < len(list) && list[i+1] == '(':
			i = skipParens(list, i+1)
		case c == ':':
			out = append(out, list[start:i])
			i++
			start = i
		default:
			i++
		}
	}
	return append(out, list[min(start, len(list)):])
}

// skipQuote returns the offset after the quote that closes the quote at
// the offset i of s, or the end of s. A backslash escapes a character in
// double quotes.
func skipQuote(s string, i int) int {
	q := s[i]
	for i++; i < len(s); i++ {
		switch {
		case q == '"' && s[i] == '\\':
			i++
		case s[i] == q:
			return i + 1
		}
	}
	return len(s)
}

// skipParens returns the offset after the ")" that closes the "(" at the
// offset i of s, or the end of s. It counts nested parentheses and skips
// escapes, quotes and bracket expressions.
func skipParens(s string, i int) int {
	depth := 0
	for i < len(s) {
		switch c := s[i]; {
		case c == '\\':
			i += 2
			continue
		case c == '\'' || c == '"':
			i = skipQuote(s, i)
			continue
		case c == '[':
			if end, ok := bracketEnd(s, i); ok {
				i = end
				continue
			}
		case c == '(':
			depth++
		case c == ')':
			depth--
			if depth == 0 {
				return i + 1
			}
		}
		i++
	}
	return len(s)
}
