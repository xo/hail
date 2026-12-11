package sed

import (
	"fmt"
	"strings"
	"unicode"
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
func (s *script) addExpr(text string) {
	s.exprs++
	s.add(piece{text: text, expr: s.exprs})
}

// addFile adds the text of the file name of -f.
func (s *script) addFile(name, text string) {
	s.add(piece{text: text, file: name})
}

// add adds the piece p.
func (s *script) add(p piece) {
	if len(s.pieces) != 0 {
		s.n++
	}
	p.start = s.n
	s.n += len([]rune(p.text))
	s.pieces = append(s.pieces, p)
}

// String returns the whole script, as Go.Sed reads it.
func (s *script) String() string {
	texts := make([]string, len(s.pieces))
	for i, p := range s.pieces {
		texts[i] = p.text
	}
	return strings.Join(texts, "\n")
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

// tokens is what scan finds in a script.
type tokens struct {
	// ends holds the offset, in runes, of the end of each token that the
	// lexer of Go.Sed sends to its parser.
	ends []int
	// file is the offset of the first command r or w, or -1.
	file int
}

// scan reads the script src as the lexer of Go.Sed reads it, in lex.go of
// that module, and stops where that lexer stops: at the end, at its first
// error, or at the first command r or w.
//
// Go.Sed reads the file of r and writes the file of w with the package os,
// in the working directory of the process. An applet reaches files only
// through its invocation (D49), so the applet refuses both commands before
// it gives the script to Go.Sed. The ends of the tokens let compile give
// Go.Sed the script in parts that cannot block it (see compile).
func scan(src string) tokens {
	l := &lexer{src: []rune(src)}
	t := tokens{file: -1}
	for {
		cur, ok := l.skipSpace()
		if !ok {
			return t
		}
		at := l.pos - 1
		// every other rune, such as ';', '{', '$' or 'p', is a token alone
		switch {
		case cur == '/':
			ok = l.delimited('/')
		case cur == ':' || cur == 'b' || cur == 't':
			ok = l.identifier()
		case cur == 's':
			ok = l.substitution()
		case cur == 'y':
			ok = l.translation()
		case cur == 'a' || cur == 'c' || cur == 'i':
			l.multiLine()
		case cur == 'r' || cur == 'w':
			t.file = at
			return t
		case unicode.IsDigit(cur):
			ok = l.number()
		}
		// the lexer sends a token before it stops at an error
		t.ends = append(t.ends, l.pos)
		if !ok {
			return t
		}
	}
}

// lexer reads a script as the lexer of Go.Sed reads it. Each method
// follows the function of that lexer with the same purpose. A method
// returns false where the function returns an error, and the lexer of
// Go.Sed stops there.
type lexer struct {
	src []rune
	pos int
}

// next returns the next rune, and false at the end.
func (l *lexer) next() (rune, bool) {
	if l.pos >= len(l.src) {
		return 0, false
	}
	l.pos++
	return l.src[l.pos-1], true
}

// back puts back the last rune.
func (l *lexer) back() {
	l.pos--
}

// skipSpace skips white space and comments, as skipWS does. It returns ';'
// for the end of a line, and false at the end of the script.
func (l *lexer) skipSpace() (rune, bool) {
	cur := ' '
	for {
		switch {
		case cur == '\n':
			return ';', true
		case cur == '#':
			for cur != '\n' {
				var ok bool
				if cur, ok = l.next(); !ok {
					// skipComment gives ';' with the error io.EOF, and
					// the lexer stops
					return ';', false
				}
			}
			return ';', true
		case !unicode.IsSpace(cur):
			return cur, true
		}
		var ok bool
		if cur, ok = l.next(); !ok {
			return 0, false
		}
	}
}

// delimited reads up to the delimiter delim, which a backslash escapes, as
// readDelimited does.
func (l *lexer) delimited(delim rune) bool {
	var prev rune
	for {
		c, ok := l.next()
		if !ok || c == '\n' {
			return false
		}
		if c == delim && prev != '\\' {
			return true
		}
		prev = c
	}
}

// replacement reads the replacement of s up to the delimiter delim, as
// readReplacement does. A backslash escapes the delimiter and a newline,
// and a backslash after a backslash escapes nothing.
func (l *lexer) replacement(delim rune) bool {
	var prev rune
	for {
		c, ok := l.next()
		if !ok {
			return false
		}
		if c == '\r' {
			continue
		}
		switch {
		case prev == '\\' && c == '\\':
			c = ' '
		case prev == '\\':
		case c == delim:
			return true
		case c == '\n':
			return false
		}
		prev = c
	}
}

// identifier reads a label, a file name or the flags of s, as
// readIdentifier does: it skips white space, and stops before ';' or white
// space.
func (l *lexer) identifier() bool {
	c, ok := l.skipSpace()
	for ok && c != ';' && !unicode.IsSpace(c) {
		c, ok = l.next()
	}
	if ok {
		l.back()
	}
	return true
}

// number reads the digits after the first digit, as readNumber does.
func (l *lexer) number() bool {
	for {
		c, ok := l.next()
		if !ok {
			return true
		}
		if !unicode.IsDigit(c) {
			l.back()
			return true
		}
	}
}

// substitution reads the arguments of s, as readSubstitution does.
func (l *lexer) substitution() bool {
	delim, ok := l.next()
	return ok && l.delimited(delim) && l.replacement(delim) && l.identifier()
}

// translation reads the arguments of y, as readTranslation does.
func (l *lexer) translation() bool {
	delim, ok := l.next()
	return ok && l.delimited(delim) && l.delimited(delim)
}

// multiLine reads the text of a, c or i, as readMultiLine does: lines up to
// one that does not end in a backslash. It never fails.
func (l *lexer) multiLine() {
	for l.pos < len(l.src) {
		end := l.pos
		for end < len(l.src) && l.src[end] != '\n' {
			end++
		}
		line := l.src[l.pos:end]
		l.pos = min(end+1, len(l.src))
		// ReadLine of bufio drops a carriage return before the newline
		if n := len(line); n > 0 && line[n-1] == '\r' && end < len(l.src) {
			line = line[:n-1]
		}
		if n := len(line); n == 0 || line[n-1] != '\\' {
			return
		}
	}
}
