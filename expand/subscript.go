package expand

// This file follows expand_array_subscript and expand_subscript_string of
// subst.c of bash 5.3: the subscripts of arrays in the text of arithmetic,
// which bash expands once and quotes, so that the evaluation finds the
// text that the expansion gave.

import (
	"strings"

	"github.com/xo/hail/arith"
	"github.com/xo/hail/syntax"
)

// Subscript expands text, the subscript of an element of an array, as
// expand_subscript_string of bash does: as [Literal] does, but a process
// substitution is text.
func Subscript(cfg *Config, text string) (string, error) {
	x, err := expandWord(&expander{cfg: cfg, literal: true, noProcSubst: true}, text, cfg.Options)
	if err != nil {
		return "", err
	}
	return join(x.out), nil
}

// subscriptSpecial holds the bytes that quoteSubscript quotes: the ones
// that start an expansion or a quote, and the brackets.
const subscriptSpecial = "[]$`~\\'\""

// quoteSubscript puts a backslash before each byte of s that is in
// subscriptSpecial, as sh_backslash_quote of bash does with the table of
// expand_array_subscript.
func quoteSubscript(s string) string {
	if !strings.ContainsAny(s, subscriptSpecial) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if strings.IndexByte(subscriptSpecial, s[i]) >= 0 {
			b.WriteByte('\\')
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// IndexText expands text, the index of an element of an indexed array in
// arithmetic, as [ArithText] does. The expression around the index quoted
// the index when it expanded it, and the quotes of the brackets inside it
// go, so that $x + a[b[1]] reads b[1].
func IndexText(cfg *Config, text string) (string, error) {
	s, err := ArithText(cfg, text)
	if err != nil {
		return "", err
	}
	return dequoteIndex(s), nil
}

// Index evaluates text, the index of an element of an indexed array, after
// it expands it as [IndexText] does.
func Index(cfg *Config, text string) (int64, error) {
	s, err := IndexText(cfg, text)
	if err != nil {
		return 0, err
	}
	return arith.Eval(cfg.Env, s)
}

// dequoteIndex removes the backslash that quoteSubscript put before each
// bracket and tilde of s. When s holds a "$" or a backquote, s stays as it
// is. That byte came from the value of a variable, and with the quotes the
// evaluation fails before a nested index expands the value a second time,
// as in bash.
func dequoteIndex(s string) string {
	if strings.IndexByte(s, '\\') < 0 || strings.ContainsAny(s, "$`") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && strings.IndexByte("[]~", s[i+1]) >= 0 {
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// arithSubscripts expands the text of an arithmetic expression, as
// [ArithText] does. Each subscript in brackets, as in a[$k], expands on
// its own, as [Subscript] does, and its value gets a backslash before
// each special byte, so that the evaluation reads the value as it is, as
// bash 5.3 does. The text outside the subscripts expands as in double
// quotes, and its double quotes are removed.
func arithSubscripts(cfg *Config, expr string) (string, error) {
	var out, seg strings.Builder
	flush := func() error {
		if seg.Len() == 0 {
			return nil
		}
		t, err := arithPlain(cfg, seg.String())
		if err != nil {
			return err
		}
		out.WriteString(t)
		seg.Reset()
		return nil
	}
	for i := 0; i < len(expr); i++ {
		c := expr[i]
		switch c {
		case '\\':
			seg.WriteByte(c)
			if i+1 < len(expr) {
				i++
				seg.WriteByte(expr[i])
			}
		case '"':
			// The double quotes go, and what they hold expands in place.
		case '`', '$':
			end := expansionEnd(expr, i)
			seg.WriteString(expr[i:end])
			i = end - 1
		case '[':
			end, ok := syntax.SubscriptEnd(expr, i)
			if !ok || end == i+1 {
				seg.WriteByte(c)
				continue
			}
			if err := flush(); err != nil {
				return "", err
			}
			key, err := Subscript(cfg, expr[i+1:end])
			if err != nil {
				return "", err
			}
			out.WriteString("[" + quoteSubscript(key) + "]")
			i = end
		default:
			seg.WriteByte(c)
		}
	}
	if err := flush(); err != nil {
		return "", err
	}
	return out.String(), nil
}

// expansionEnd returns the offset after the expansion that starts at the
// offset i of s: `...`, $(...), ${...} or $[...]. A "$" that starts no
// such expansion ends after the "$". An expansion that does not end goes
// to the end of s.
func expansionEnd(s string, i int) int {
	if s[i] == '`' {
		for j := i + 1; j < len(s); j++ {
			switch s[j] {
			case '\\':
				j++
			case '`':
				return j + 1
			}
		}
		return len(s)
	}
	if i+1 >= len(s) {
		return i + 1
	}
	var open, close byte
	switch s[i+1] {
	case '(':
		open, close = '(', ')'
	case '{':
		open, close = '{', '}'
	case '[':
		open, close = '[', ']'
	default:
		return i + 1
	}
	depth := 0
	for j := i + 1; j < len(s); j++ {
		switch s[j] {
		case '\\':
			j++
		case '\'':
			if open != '{' {
				if k := strings.IndexByte(s[j+1:], '\''); k >= 0 {
					j += k + 1
				}
			}
		case open:
			depth++
		case close:
			if depth--; depth == 0 {
				return j + 1
			}
		}
	}
	return len(s)
}

// ArithWord expands word, an operand of an arithmetic test of [[ ]] or of
// its -v, as cond_expand_word of bash does for them: as [Literal] does, but
// each subscript in brackets expands on its own and is quoted, as in
// [ArithText], so that the test reads the value of the first expansion.
func ArithWord(cfg *Config, word string) (string, error) {
	if strings.IndexByte(word, '[') < 0 {
		return Literal(cfg, word)
	}
	var b strings.Builder
	inDQ := false
	for i := 0; i < len(word); i++ {
		c := word[i]
		switch {
		case c == '\\':
			b.WriteByte(c)
			if i+1 < len(word) {
				i++
				b.WriteByte(word[i])
			}
		case c == '\'' && !inDQ:
			end := strings.IndexByte(word[i+1:], '\'')
			if end < 0 {
				b.WriteString(word[i:])
				i = len(word)
				continue
			}
			b.WriteString(word[i : i+end+2])
			i += end + 1
		case c == '"':
			inDQ = !inDQ
			b.WriteByte(c)
		case c == '`' || c == '$':
			end := expansionEnd(word, i)
			b.WriteString(word[i:end])
			i = end - 1
		case c == '[':
			end, ok := syntax.SubscriptEnd(word, i)
			if !ok || end == i+1 {
				b.WriteByte(c)
				continue
			}
			key, err := Subscript(cfg, word[i+1:end])
			if err != nil {
				return "", err
			}
			q := "'" + strings.ReplaceAll(quoteSubscript(key), "'", `'\''`) + "'"
			if inDQ {
				q = `"` + q + `"`
			}
			b.WriteString("[" + q + "]")
			i = end
		default:
			b.WriteByte(c)
		}
	}
	return Literal(cfg, b.String())
}
