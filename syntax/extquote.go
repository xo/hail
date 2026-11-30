package syntax

// This file follows parse_matched_pair of parse.y and
// extract_dollar_brace_string of subst.c of bash, which expand each $'...'
// in the text of a ${...} as they read it, with shopt extquote, the
// default. brush-parser does not, and the port departs from it here.

import "strings"

// The states of the text of a ${...}, as bash names them: the parameter,
// the operator, the word of an operator that takes no pattern, and the
// pattern of #, %, ^ and , (dolbraceQuote) or of / (dolbraceQuote2).
const (
	dolbraceParam = iota
	dolbraceOp
	dolbraceWord
	dolbraceQuote
	dolbraceQuote2
)

// dolbraceOps are the characters that start an operator of ${...}.
const dolbraceOps = "#%^,~:-=?+/"

// extquote returns the text of a ${...}, which starts with "${" and ends
// with "}", with each $'...' in it replaced by its text, as bash reads it.
// The text is single-quoted outside double quotes and in the pattern of
// an operator, and is bare elsewhere in double quotes. So bash expands
// "${$'x1'%$'t'}" as "${x1%'t'}", and reports ${$'x'} outside double
// quotes as the bad substitution ${'x'}. A nested ${...} has a state of
// its own. The text of $(...), of backquotes and of quotes stays as it
// is.
func extquote(t string, dquote bool) string {
	if !strings.Contains(t, "$'") || !strings.HasPrefix(t, "${") || !strings.HasSuffix(t, "}") {
		return t
	}
	return "${" + extquoteBody(t[2:len(t)-1], dolbraceParam, dquote) + "}"
}

// extquoteHereDoc is extquote for a ${...} in the body of a
// here-document, as extract_heredoc_dolbrace_string of bash reads it:
// only the word after "%", "#", "/", "^" or "," changes, from the state
// of a pattern. So "${x#$'a'}" gives "${x#'a'}", and "${x:-$'a'}",
// "${x-${y#$'a'}}" and "${$'x'}" stay as they are.
func extquoteHereDoc(t string) string {
	if !strings.Contains(t, "$'") || !strings.HasPrefix(t, "${") || !strings.HasSuffix(t, "}") {
		return t
	}
	i := paramEnd(t, 2)
	if i >= len(t)-1 || strings.IndexByte("%#/^,", t[i]) < 0 {
		return t
	}
	return t[:i+1] + extquoteBody(t[i+1:len(t)-1], dolbraceQuote, true) + "}"
}

// paramEnd returns the offset after the parameter of a ${...} whose text
// after "${" starts at the offset i of t: a name, a number or a special
// parameter, after a "!" or a "#", with a subscript.
func paramEnd(t string, i int) int {
	if i+1 < len(t) && (t[i] == '!' || t[i] == '#') && t[i+1] != '}' {
		i++
	}
	switch {
	case i >= len(t):
		return i
	case t[i] == '_' || isASCIIAlpha(rune(t[i])):
		for i < len(t) && isNameChar(rune(t[i])) {
			i++
		}
	case isDigit(rune(t[i])):
		for i < len(t) && isDigit(rune(t[i])) {
			i++
		}
	default:
		i++
	}
	if i < len(t) && t[i] == '[' {
		i = closeOf(t, i, len(t), '[', ']') + 1
	}
	return i
}

// extquoteBody rewrites the text t between "${" and "}" from the state
// given, as extquote does.
func extquoteBody(t string, state int, dquote bool) string {
	var b strings.Builder
	n := 0
	update := func(c byte) {
		switch {
		case state == dolbraceParam && n > 1 && (c == '%' || c == '#' || c == '^' || c == ','):
			state = dolbraceQuote
		case state == dolbraceParam && n > 1 && c == '/':
			state = dolbraceQuote2
		case state == dolbraceParam && strings.IndexByte(dolbraceOps, c) >= 0:
			state = dolbraceOp
		case state == dolbraceOp && strings.IndexByte(dolbraceOps, c) < 0:
			state = dolbraceWord
		}
	}
	end := len(t)
	for i := 0; i < end; {
		c := t[i]
		switch {
		case c == '\\' && i+1 < end:
			b.WriteString(t[i : i+2])
			n += 2
			update(c)
			i += 2
			continue
		case c == '$' && i+1 < end && t[i+1] == '\'':
			update(c)
			j := ansiCEnd(t, i+2, end)
			text := ANSIC(t[i+2 : j])
			if !dquote || state == dolbraceQuote || state == dolbraceQuote2 {
				text = singleQuote(text)
			}
			b.WriteString(text)
			n += len(text)
			i = j + 1
			continue
		case c == '$' && i+1 < end && t[i+1] == '{':
			j := closeOf(t, i+1, end, '{', '}')
			b.WriteString(extquote(t[i:j+1], dquote))
			n += 2
			update('$')
			update('{')
			i = j + 1
			continue
		case c == '$' && i+1 < end && t[i+1] == '(':
			j := closeOf(t, i+1, end, '(', ')')
			b.WriteString(t[i : j+1])
			n += j + 1 - i
			update(c)
			i = j + 1
			continue
		case c == '\'' || c == '"' || c == '`':
			j := i + 1
			for j < end && t[j] != c {
				if t[j] == '\\' && c != '\'' {
					j++
				}
				j++
			}
			j = min(j, end-1)
			b.WriteString(t[i : j+1])
			n += j + 1 - i
			update(c)
			i = j + 1
			continue
		}
		b.WriteByte(c)
		n++
		update(c)
		i++
	}
	return b.String()
}

// ansiCEnd returns the offset of the "'" that ends the ANSI-C quote whose
// text starts at the offset i of t, before end. A backslash makes the
// next character text. Without a closing quote, it returns end.
func ansiCEnd(t string, i, end int) int {
	for ; i < end; i++ {
		switch t[i] {
		case '\\':
			i++
		case '\'':
			return i
		}
	}
	return end
}

// closeOf returns the offset of the close that matches the open at the
// offset i of t, before end, skipping quotes and backslashes. Without one,
// it returns end-1.
func closeOf(t string, i, end int, open, close byte) int {
	depth := 0
	for ; i < end; i++ {
		switch c := t[i]; c {
		case '\\':
			i++
		case '\'', '"', '`':
			for i++; i < end && t[i] != c; i++ {
				if t[i] == '\\' && c != '\'' {
					i++
				}
			}
		case open:
			depth++
		case close:
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return end - 1
}

// ArithQuotes returns the text t of an arithmetic expression that the
// parser read, as in ((...)), $((...)) and for ((...)), with each $'...'
// outside double quotes replaced by its value in single quotes, as
// parse_matched_pair of bash replaces it when it reads the text. The
// expression then holds the single quotes, and is wrong, as in bash, where
// (( i = $'3' )) is an error. brush has no such step.
func ArithQuotes(t string) string {
	if !strings.Contains(t, "$'") {
		return t
	}
	var b strings.Builder
	inDouble := false
	for i := 0; i < len(t); {
		c := t[i]
		switch {
		case c == '\\':
			end := min(i+2, len(t))
			b.WriteString(t[i:end])
			i = end
			continue
		case c == '\'' && !inDouble, c == '`':
			j := i + 1
			for j < len(t) && t[j] != c {
				if t[j] == '\\' && c == '`' {
					j++
				}
				j++
			}
			j = min(j+1, len(t))
			b.WriteString(t[i:j])
			i = j
			continue
		case c == '$' && i+1 < len(t) && t[i+1] == '\'' && !inDouble:
			j := ansiCEnd(t, i+2, len(t))
			if j == len(t) {
				b.WriteString(t[i:])
				return b.String()
			}
			b.WriteString(singleQuote(ANSIC(t[i+2 : j])))
			i = j + 1
			continue
		case c == '"':
			inDouble = !inDouble
		}
		b.WriteByte(c)
		i++
	}
	return b.String()
}

// singleQuote returns s in single quotes, as sh_single_quote of bash does.
// Each "'" in s ends the quotes, comes after a backslash, and starts them
// again.
func singleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
