package interp

// This file follows locale_expand of locale.c of bash 5.3: with -D, or
// --dump-strings, bash prints each string of the form $"..." of the
// program as it reads it, and runs nothing. --dump-po-strings prints them
// in the form of a file of gettext.

import (
	"fmt"
	"strings"

	"github.com/xo/hail/syntax"
)

// DumpStrings makes the shell print each string of the form $"..." of its
// program as it reads it, as bash -D does: in double quotes, or with po in
// the form of a .po file of gettext, whose comments name the input name
// and a line. bash names -c for the program of -c, the name of a script,
// or its own name for standard input. The caller also turns noexec on, as
// bash does, so that the shell runs nothing.
func (s *Shell) DumpStrings(po bool, name string) {
	s.dump = &dumpMode{po: po, name: name}
}

// dumpMode holds how the shell prints the strings of $"...".
type dumpMode struct {
	// po is true for the form of a .po file.
	po bool
	// name is the name of the input.
	name string
}

// dumpUnit prints the strings of $"..." of the text of one command, whose
// first line is line.
func (s *Shell) dumpUnit(text string, line int) {
	tokens, err := syntax.TokenizeStr(text)
	if err != nil {
		return
	}
	// skip counts the words of a here-document still to skip: after "<<",
	// the tokenizer gives the tag, the body and the tag again. bash reads
	// no $"..." in them.
	skip := 0
	for _, t := range tokens {
		switch t := t.(type) {
		case syntax.OperatorToken:
			if t.Text == "<<" || t.Text == "<<-" {
				skip = 3
			}
		case syntax.WordToken:
			if skip > 0 {
				skip--
				continue
			}
			s.dumpWord(t.Text, line+t.Span.Start.Line-1)
		}
	}
}

// dumpWord prints the strings of $"..." in the text of a word, whose first
// line is line. A string in quotes or in `...` is not one, but a string in
// a command substitution $(...) is, as bash reads that as it reads the
// word.
func (s *Shell) dumpWord(text string, line int) {
	for i := 0; i < len(text); i++ {
		switch c := text[i]; {
		case c == '\\':
			i++
		case c == '\'':
			i = skipTo(text, i+1, '\'', false)
		case c == '`':
			i = skipTo(text, i+1, '`', true)
		case c == '"':
			i = s.dumpQuoted(text, i+1, line)
		case c == '$' && i+1 < len(text) && text[i+1] == '\'':
			i = skipTo(text, i+2, '\'', true)
		case c == '$' && i+1 < len(text) && text[i+1] == '"':
			end := skipTo(text, i+2, '"', true)
			s.printDumped(text[i+2:min(end, len(text))], line+strings.Count(text[:i], "\n"))
			i = end
		case c == '$' && i+1 < len(text) && text[i+1] == '(' && !strings.HasPrefix(text[i+1:], "(("):
			end := closeParen(text, i+2)
			s.dumpUnit(text[i+2:end], line+strings.Count(text[:i+2], "\n"))
			i = end
		}
	}
}

// dumpQuoted prints the strings of $"..." in the command substitutions of
// the text in double quotes that starts at the offset i of text, and
// returns the offset of the closing quote, or len(text).
func (s *Shell) dumpQuoted(text string, i, line int) int {
	for ; i < len(text); i++ {
		switch {
		case text[i] == '\\':
			i++
		case text[i] == '`':
			i = skipTo(text, i+1, '`', true)
		case text[i] == '"':
			return i
		case text[i] == '$' && i+1 < len(text) && text[i+1] == '(' && !strings.HasPrefix(text[i+1:], "(("):
			end := closeParen(text, i+2)
			s.dumpUnit(text[i+2:end], line+strings.Count(text[:i+2], "\n"))
			i = end
		}
	}
	return len(text)
}

// printDumped prints the text of one string of $"...", which starts at
// line, as locale_expand of bash does.
func (s *Shell) printDumped(text string, line int) {
	w := s.files.writer(1)
	if !s.dump.po {
		_, _ = fmt.Fprintf(w, "\"%s\"\n", text)
		return
	}
	var b strings.Builder
	nl := false
	b.WriteByte('"')
	for i := 0; i < len(text); i++ {
		switch c := text[i]; c {
		case '\n':
			b.WriteString("\\n\"\n\"")
			nl = true
		case '"', '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
	first := ""
	if nl {
		first = "\"\"\n"
	}
	_, _ = fmt.Fprintf(w, "#: %s:%d\nmsgid %s%s\nmsgstr \"\"\n", s.dump.name, line, first, b.String())
}

// skipTo returns the offset of the byte end in text from the offset i on.
// With escapes, a backslash makes the byte after it text. It returns
// len(text) when no such byte follows.
func skipTo(text string, i int, end byte, escapes bool) int {
	for ; i < len(text); i++ {
		switch {
		case escapes && text[i] == '\\':
			i++
		case text[i] == end:
			return i
		}
	}
	return len(text)
}

// closeParen returns the offset of the ")" that closes the "(" before the
// offset i of text, past nested parentheses and quotes, or len(text).
func closeParen(text string, i int) int {
	depth := 1
	for ; i < len(text); i++ {
		switch text[i] {
		case '\\':
			i++
		case '\'':
			i = skipTo(text, i+1, '\'', false)
		case '"':
			i = skipTo(text, i+1, '"', true)
		case '(':
			depth++
		case ')':
			if depth--; depth == 0 {
				return i
			}
		}
	}
	return len(text)
}
