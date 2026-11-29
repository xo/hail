package interp

// This file ports the quoting of the output of set -x of bash 5.3:
// sh_contains_shell_metas of lib/sh/shquote.c, and ansic_shouldquote and
// ansic_quote of lib/sh/strtrans.c.

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/xo/hail/syntax"
)

// traceLoopHead prints the head of a for or select loop for set -x, as
// xtrace_print_for_command_head of bash does: the words as the script wrote
// them, and "$@" for a loop with no in.
func (s *Shell) traceLoopHead(keyword string, c *syntax.ForClauseCommand) {
	if !s.opts.on("xtrace") {
		return
	}
	words := []string{`"$@"`}
	if c.Values != nil {
		words = make([]string, len(c.Values))
		for i, w := range c.Values {
			words[i] = syntax.WordText(w.Value, s.parserOptions())
			if w.Value == "" {
				words[i] = "''"
			}
		}
	}
	s.traceLine(keyword + " " + c.VariableName + " in " + strings.Join(words, " "))
}

// containsShellMetas ports sh_contains_shell_metas of bash.
func containsShellMetas(s string) bool {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case ' ', '\t', '\n', '\'', '"', '\\', '|', '&', ';', '(', ')', '<', '>',
			'!', '{', '}', '*', '[', '?', ']', '^', '$', '`':
			return true
		case '~':
			if i == 0 || s[i-1] == '=' || s[i-1] == ':' {
				return true
			}
		case '#':
			if i == 0 {
				return true
			}
		}
	}
	return false
}

// printable reports whether the character r, which takes size bytes of
// UTF-8, prints. A byte that is not valid UTF-8 does not print.
func printable(r rune, size int) bool {
	if r == utf8.RuneError && size <= 1 {
		return false
	}
	return r == ' ' || unicode.IsPrint(r)
}

// ansicShouldQuote ports ansic_shouldquote of bash: it reports whether s
// holds a character that does not print.
func ansicShouldQuote(s string) bool {
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if !printable(r, size) {
			return true
		}
		i += size
	}
	return false
}

// ansicQuote ports ansic_quote of bash: s in $'...', with the escapes of
// bash for the characters that do not print, and an octal escape for each
// byte of any other such character.
func ansicQuote(s string) string {
	var b strings.Builder
	b.WriteString("$'")
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if size == 1 {
			if esc := strings.IndexByte("\x1b\a\v\b\f\n\r\t", s[i]); esc >= 0 {
				b.WriteByte('\\')
				b.WriteByte("Eavbfnrt"[esc])
				i++
				continue
			}
			if s[i] == '\\' || s[i] == '\'' {
				b.WriteByte('\\')
				b.WriteByte(s[i])
				i++
				continue
			}
		}
		if printable(r, size) {
			b.WriteString(s[i : i+size])
		} else {
			for _, o := range []byte(s[i : i+size]) {
				b.WriteByte('\\')
				b.WriteByte('0' + o>>6&7)
				b.WriteByte('0' + o>>3&7)
				b.WriteByte('0' + o&7)
			}
		}
		i += size
	}
	b.WriteByte('\'')
	return b.String()
}
