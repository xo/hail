package sed

import (
	"fmt"
	"strings"

	"github.com/xo/hail/applets/sed/internal/gosed"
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
	// start is the offset of the piece in the whole script, in bytes.
	start int
	// extended and posix are true when -E and --posix came before the
	// piece.
	extended, posix bool
}

// script is the whole script, made of its pieces. The applet puts a
// newline between two pieces, and the engine compiles each piece on its
// own, as GNU sed does.
type script struct {
	pieces []piece
	// exprs counts the expressions.
	exprs int
	// n is the length of the whole script, in bytes.
	n int
}

// addExpr adds the text of an -e, or of the operand that is the script.
// extended and posix are true when -E and --posix came before it.
func (s *script) addExpr(text string, extended, posix bool) {
	s.exprs++
	s.add(piece{text: text, expr: s.exprs, extended: extended, posix: posix})
}

// addFile adds the text of the file name of -f. extended and posix are
// true when -E and --posix came before it.
func (s *script) addFile(name, text string, extended, posix bool) {
	s.add(piece{text: text, file: name, extended: extended, posix: posix})
}

// add adds the piece p.
func (s *script) add(p piece) {
	if len(s.pieces) != 0 {
		s.n++
	}
	p.start = s.n
	s.n += len(p.text)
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

// enginePieces returns the pieces as the engine takes them.
func (s *script) enginePieces() []gosed.Piece {
	pieces := make([]gosed.Piece, len(s.pieces))
	for i, p := range s.pieces {
		pieces[i] = gosed.Piece{Len: len(p.text), Extended: p.extended, Posix: p.posix}
	}
	return pieces
}

// where returns the place in the script that GNU sed names in a message,
// after it read off bytes of the whole script: "-e expression #2, char 5"
// or "file x.sed line 3". With end, GNU sed names only the piece: char 0
// of an expression, or the line of a file.
func (s *script) where(off int, end bool) string {
	p := s.pieces[0]
	for _, q := range s.pieces[1:] {
		if q.start > off {
			break
		}
		p = q
	}
	at := min(max(off-p.start, 0), len(p.text))
	if p.file != "" {
		return fmt.Sprintf("file %s line %d", p.file, strings.Count(p.text[:at], "\n")+1)
	}
	if end {
		at = 0
	}
	return fmt.Sprintf("-e expression #%d, char %d", p.expr, at)
}
