package sed

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// piece is one part of the script: the text of an -e, of the operand that
// is the script, or of a file of -f.
type piece struct {
	// text is the text of the piece.
	text string
	// file is the name of the file of -f, or "" for an expression.
	file string
	// expr is the number of the expression, from 1, for an expression.
	expr int
	// start is the offset of the piece in the whole script, in runes.
	start int
	// extended is true when -E came before the piece.
	extended bool
}

// script is the whole script, made of its pieces. GNU sed puts a newline
// between two pieces, and so does the applet.
type script struct {
	pieces []piece
	// exprs counts the expressions.
	exprs int
	// n is the length of the whole script, in runes.
	n int
}

// addExpr adds the text of an -e, or of the operand that is the script.
// extended is true when -E came before it.
func (s *script) addExpr(text string, extended bool) {
	s.exprs++
	s.add(piece{text: text, expr: s.exprs, extended: extended})
}

// addFile adds the text of the file name of -f. extended is true when -E
// came before it.
func (s *script) addFile(name, text string, extended bool) {
	s.add(piece{text: text, file: name, extended: extended})
}

// basicLines returns the number of lines of the whole script before the
// first piece that -E came before. GNU sed compiles each -e and -f when it
// reads it, so their expressions are basic ones.
func (s *script) basicLines() int {
	n := 0
	for _, p := range s.pieces {
		if p.extended {
			break
		}
		n += strings.Count(p.text, "\n") + 1
	}
	return n
}

// add adds the piece p.
func (s *script) add(p piece) {
	if len(s.pieces) != 0 {
		s.n++
	}
	p.start = s.n
	s.n += utf8.RuneCountInString(p.text)
	s.pieces = append(s.pieces, p)
}

// String returns the whole script.
func (s *script) String() string {
	texts := make([]string, len(s.pieces))
	for i, p := range s.pieces {
		texts[i] = p.text
	}
	return strings.Join(texts, "\n")
}

// offset returns the offset, in runes, of the character at the line line
// and the column pos of the whole script, both from 1, as the engine
// gives them.
func (s *script) offset(line, pos int) int {
	off := 0
	for i, l := range strings.Split(s.String(), "\n") {
		if i == line-1 {
			return off + pos - 1
		}
		off += utf8.RuneCountInString(l) + 1
	}
	return off
}

// where returns the place of the rune at the offset off of the whole
// script, as GNU sed names it in a message: "-e expression #2, char 5" or
// "file x.sed line 3".
func (s *script) where(off int) string {
	p := s.pieces[0]
	for _, q := range s.pieces[1:] {
		if q.start > off {
			break
		}
		p = q
	}
	rel := []rune(p.text)
	at := min(max(off-p.start, 0), len(rel))
	if p.file != "" {
		return fmt.Sprintf("file %s line %d", p.file, strings.Count(string(rel[:at]), "\n")+1)
	}
	return fmt.Sprintf("-e expression #%d, char %d", p.expr, at+1)
}
