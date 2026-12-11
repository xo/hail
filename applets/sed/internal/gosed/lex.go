package gosed

// The lexer reads the program as GNU sed 4.10 reads it, as the answers of
// GNU sed show: byte by byte, with each piece of the program, an -e or an
// -f of sed, on its own. The end of a piece is the end of the script for
// the piece, as in GNU sed, but a block, and the text of a, i and c, can go
// on in the next piece. The lexer gives the errors of the syntax, with the
// texts and the places of GNU sed. It turns the program into tokens for the
// parser, which compiles the expressions and gives the other errors.

import (
	"bytes"
	"fmt"
	"strings"
	"unicode/utf8"
)

const (
	tok_NUM = iota
	tok_RX
	tok_COMMA
	tok_BANG
	tok_DOLLAR
	tok_LBRACE
	tok_RBRACE
	tok_CMD
	tok_CHANGE
	tok_LABEL
	// tok_ALWAYS is an address that every line matches: a first address
	// +0 or ~0, or no address before a !, as in GNU sed.
	tok_ALWAYS
)

// The modes of GNU sed.
const (
	// modeExtended takes the extensions of GNU, as GNU sed does by
	// default.
	modeExtended = iota
	// modeCorrect is the mode under POSIXLY_CORRECT in the environment.
	modeCorrect
	// modeBasic is the mode of sed --posix, which refuses the extensions.
	modeBasic
)

type token struct {
	// off is the number of bytes of the program that the lexer read up to
	// the letter of the token, with the letter.
	off    int
	typ    int
	letter rune
	args   []string
	// at is the number of bytes read when GNU sed names an error of the
	// expression or of the version of the token: after the flags of s or
	// of an address, or after the version of v. box is the number of
	// bytes read when GNU sed refuses the flag e or w of s under
	// --sandbox: after the w, or else as at.
	at, box int
	// ext is true when the expressions of the token are extended ones,
	// and mode is the mode of GNU sed when the lexer read the token.
	ext  bool
	mode int
	// warns holds the warnings of --posix about the token, which the
	// parser gives when it compiles the token.
	warns []string
}

// eof is what the scanner reads at the end of a piece.
const eof = -1

// span is a piece of the program.
type span struct {
	start, end int
	ext, posix bool
}

// scanner reads the program.
type scanner struct {
	prog   string
	pos    int // the bytes of the program read
	end    int // the end of the piece
	pieces []span
	piece  int
	utf8   bool
	mode   int
	ext    bool
	toks   []*token
	// addrs holds the tokens of the addresses of the command being read,
	// and twoAddrs is true when it has two.
	addrs    []*token
	twoAddrs bool
	// braces holds where each open block starts.
	braces []int
	// warns holds the warnings that no token holds yet.
	warns []string
}

// failure is the panic of an error of the syntax.
type failure struct {
	err error
}

// fail ends the lexer with the error text at the place where the scanner
// is.
func (s *scanner) fail(text string) {
	panic(failure{&ScriptError{Off: s.pos, Text: text}})
}

// get reads a byte, or eof at the end of the piece.
func (s *scanner) get() int {
	if s.pos >= s.end {
		return eof
	}
	c := s.prog[s.pos]
	s.pos++
	return int(c)
}

// unget puts back the byte c that get read.
func (s *scanner) unget(c int) {
	if c != eof {
		s.pos--
	}
}

// nonblank reads the next byte that is not a space or a tab.
func (s *scanner) nonblank() int {
	for {
		c := s.get()
		if c != ' ' && c != '\t' {
			return c
		}
	}
}

// nextPiece moves the scanner to the start of the next piece. It returns
// false when no piece is left.
func (s *scanner) nextPiece() bool {
	if s.piece+1 >= len(s.pieces) {
		return false
	}
	s.piece++
	p := s.pieces[s.piece]
	s.pos, s.end, s.ext = p.start, p.end, p.ext
	if p.posix {
		s.mode = modeBasic
	}
	return true
}

// emit adds the token t, in the mode of the scanner.
func (s *scanner) emit(t *token) *token {
	t.ext, t.mode = s.ext, s.mode
	s.toks = append(s.toks, t)
	return t
}

// isDigit reports whether c is a digit.
func isDigit(c int) bool {
	return c >= '0' && c <= '9'
}

// isSpace reports whether c is white space, as isspace of C.
func isSpace(c int) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\v' || c == '\f' || c == '\r'
}

// lex reads the program, made of the pieces, and returns its tokens. On an
// error it returns the tokens before the error, the error, and the
// warnings before the error that no token holds.
func lex(prog string, pieces []span, utf8, posixlyCorrect bool) (toks []*token, warns []string, err error) {
	s := &scanner{prog: prog, pieces: pieces, utf8: utf8, piece: -1}
	if posixlyCorrect {
		s.mode = modeCorrect
	}
	defer func() {
		if r := recover(); r != nil {
			f, ok := r.(failure)
			if !ok {
				panic(r)
			}
			// the addresses go to the parser, which compiles their
			// expressions before it gives the error, as GNU sed does
			toks, warns, err = append(s.toks, s.addrs...), s.warns, f.err
		}
	}()
	s.nextPiece()
	s.program()
	if len(s.braces) > 0 {
		return s.toks, s.warns, &ScriptError{Off: s.braces[len(s.braces)-1], End: true, Text: "unmatched '{'"}
	}
	return s.toks, s.warns, nil
}

// program reads the commands of every piece.
func (s *scanner) program() {
	for {
		ch := s.get()
		for ch == ';' || isSpace(ch) {
			ch = s.get()
		}
		if ch == eof {
			if !s.nextPiece() {
				return
			}
			continue
		}
		s.command(ch)
	}
}

// command reads a command, with its addresses, that starts with ch.
func (s *scanner) command(ch int) {
	s.addrs, s.twoAddrs = nil, false
	if s.address(ch) {
		first := s.addrs[0]
		if first.typ == tok_NUM && (first.letter == '+' || first.letter == '~') {
			if first.args[0] != "0" {
				s.fail("invalid usage of +N or ~N as first address")
			}
			first.typ, first.args = tok_ALWAYS, []string{"[ADDR-NULL]"}
		}
		ch = s.nonblank()
		if ch == ',' {
			s.addrs = append(s.addrs, &token{off: s.pos, typ: tok_COMMA, letter: ','})
			if !s.address(s.nonblank()) {
				s.fail("unexpected ','")
			}
			s.twoAddrs = true
			ch = s.nonblank()
		}
		if first.typ == tok_NUM && len(first.args) == 1 && strings.TrimLeft(first.args[0], "0") == "" &&
			(!s.twoAddrs || s.addrs[2].typ != tok_RX || s.mode == modeBasic) {
			s.fail("invalid usage of line address 0")
		}
	}
	bang := false
	if ch == '!' {
		bang = true
		if ch = s.nonblank(); ch == '!' {
			s.fail("multiple '!'s")
		}
	}
	if s.mode == modeBasic {
		switch ch {
		case 'e', 'F', 'v', 'z', 'L', 'Q', 'T', 'R', 'W':
			s.unknown(ch)
		case 'a', 'i', 'l', '=', 'r':
			if s.twoAddrs {
				s.fail("command only uses one address")
			}
		}
	}
	addressed := len(s.addrs) > 0
	t := &token{off: s.pos, letter: rune(ch), typ: tok_CMD}
	switch ch {
	case '#':
		if addressed {
			s.fail("comments don't accept any addresses")
		}
		for ch != eof && ch != '\n' {
			ch = s.get()
		}
		return
	case 'v':
		t.args = []string{s.label()}
		t.at = s.pos
	case '{':
		s.braces = append(s.braces, s.pos)
		t.typ = tok_LBRACE
	case '}':
		if len(s.braces) == 0 {
			s.fail("unexpected '}'")
		}
		if addressed {
			s.fail("'}' doesn't want any addresses")
		}
		s.endOfCommand()
		s.braces = s.braces[:len(s.braces)-1]
		bang = false
		t.typ = tok_RBRACE
	case 'e':
		t.args = []string{strings.TrimSuffix(s.text(ch), "\n")}
	case 'a', 'i', 'c':
		t.args = []string{s.text(ch)}
		if ch == 'c' {
			t.typ = tok_CHANGE
		}
	case ':':
		if addressed {
			s.fail(": doesn't want any addresses")
		}
		label := s.label()
		if label == "" {
			s.fail(`":" lacks a label`)
		}
		bang = false
		t.typ, t.args = tok_LABEL, []string{label}
	case 'b', 't', 'T':
		t.args = []string{s.label()}
	case 'q', 'Q', 'l':
		if ch != 'l' && s.twoAddrs {
			s.fail("command only uses one address")
		}
		n := ""
		c := s.nonblank()
		if isDigit(c) && s.mode != modeBasic {
			n = s.integer(c)
			c = s.nonblank()
		}
		s.endWith(c)
		t.args = []string{n}
	case '=', 'd', 'D', 'F', 'g', 'G', 'h', 'H', 'n', 'N', 'p', 'P', 'z', 'x':
		s.endOfCommand()
	case 'r', 'R', 'w', 'W':
		t.args = []string{s.filename()}
	case 's':
		t.args, t.at, t.box = s.substitution()
	case 'y':
		t.args = s.translation()
	case eof:
		s.fail("missing command")
	default:
		s.unknown(ch)
	}
	// a command without an address takes the ! as an address that no
	// line matches
	if bang {
		if !addressed {
			s.addrs = append(s.addrs, &token{off: s.pos, typ: tok_ALWAYS})
		}
		s.addrs = append(s.addrs, &token{off: s.pos, typ: tok_BANG, letter: '!'})
	}
	for _, a := range s.addrs {
		s.toks = append(s.toks, a)
	}
	s.addrs = nil
	s.emit(t).warns, s.warns = s.warns, nil
	if ch == 'v' {
		s.mode = modeExtended
	}
}

// unknown fails for the command ch.
func (s *scanner) unknown(ch int) {
	s.fail("unknown command: '" + string([]byte{byte(ch)}) + "'")
}

// endOfCommand reads the end of a command, as GNU sed does: blanks, and
// then a semicolon, a newline or the end of the piece. A closing brace or
// a comment also ends the command, and stays to be read.
func (s *scanner) endOfCommand() {
	s.endWith(s.nonblank())
}

// endWith checks the byte c that ends a command, as endOfCommand.
func (s *scanner) endWith(c int) {
	switch c {
	case '}', '#':
		s.unget(c)
	case eof, '\n', ';':
	default:
		s.fail("extra characters after command")
	}
}

// integer reads the digits that start with c, and returns them. It
// returns "" when c is not a digit.
func (s *scanner) integer(c int) string {
	if !isDigit(c) {
		s.unget(c)
		return ""
	}
	start := s.pos - 1
	for isDigit(c) {
		c = s.get()
	}
	s.unget(c)
	return s.prog[start:s.pos]
}

// address reads an address that starts with ch, and adds it to the
// addresses of the command. It returns false when ch starts no address.
func (s *scanner) address(ch int) bool {
	t := &token{off: s.pos}
	switch {
	case ch == '/' || ch == '\\':
		delim := ch
		if ch == '\\' {
			delim = s.get()
		}
		rx, ok := s.match(delim, true, false)
		if !ok {
			s.fail("unterminated address regex")
		}
		var flags []byte
		for {
			c := s.nonblank()
			if s.mode == modeBasic || c != 'I' && c != 'M' {
				s.unget(c)
				break
			}
			flags = append(flags, byte(c))
		}
		if rx == "" && len(flags) > 0 {
			s.fail("cannot specify modifiers on empty regexp")
		}
		t.typ, t.letter, t.args, t.at = tok_RX, rune(delim), []string{rx, string(flags)}, s.pos
	case isDigit(ch):
		t.typ, t.letter, t.args = tok_NUM, rune(ch), []string{s.integer(ch)}
		c := s.nonblank()
		if c != '~' || s.mode == modeBasic {
			s.unget(c)
			break
		}
		if step := s.integer(s.nonblank()); strings.TrimLeft(step, "0") != "" {
			t.args = append(t.args, step)
		}
	case (ch == '+' || ch == '~') && s.mode != modeBasic:
		n := s.integer(s.nonblank())
		if strings.TrimLeft(n, "0") == "" {
			n = "0"
		}
		t.typ, t.letter, t.args = tok_NUM, rune(ch), []string{n}
	case ch == '$':
		t.typ, t.letter = tok_DOLLAR, '$'
	default:
		return false
	}
	t.ext, t.mode = s.ext, s.mode
	s.addrs = append(s.addrs, t)
	return true
}

// label reads the label of b, t, T or :, or the version of v, after
// blanks, as GNU sed reads it. The label ends at white space, a
// semicolon, a closing brace or a comment, which stays to be read.
func (s *scanner) label() string {
	c := s.nonblank()
	start := s.pos
	if c != eof {
		start--
	}
	for c != eof && !isSpace(c) && c != ';' && c != '}' && c != '#' {
		c = s.get()
	}
	s.unget(c)
	return s.prog[start:s.pos]
}

// filename reads the name of the file of r, R, w, W or of the flag w of s:
// the rest of the line after blanks.
func (s *scanner) filename() string {
	c := s.nonblank()
	var b []byte
	for c != eof && c != '\n' {
		b = append(b, byte(c))
		c = s.get()
	}
	if len(b) == 0 {
		s.fail("missing filename in r/R/w/W commands")
	}
	return string(b)
}

// match reads up to the delimiter delim, as GNU sed 4.10 does.
// It returns the text without the delimiter, and false when the text has
// no end. For an expression, regex is true: the delimiter does not end it
// inside a bracket, such as [/], and \c keeps the character after it. A
// backslash before a newline gives the newline. Every other backslash
// stays with the character after it, for sedExpr, parseReplacement and
// unescapeSet. A backslash in a bracket stands for itself, except before
// n and the delimiter, where it stays with the character after it. With
// warn, match notes each backslash as GNU sed warns about it in s under
// --posix and POSIXLY_CORRECT.
func (s *scanner) match(delim int, regex, warn bool) (string, bool) {
	if s.utf8 && delim >= 0xc2 && delim <= 0xf4 {
		s.fail("delimiter character is not a single-byte character")
	}
	if delim == eof {
		return "", false
	}
	warn = warn && s.mode != modeExtended
	var b bytes.Buffer
	// bracket is true inside a bracket. start is true before the first
	// character of the set, where ] stands for itself, and caret is true
	// after its ^.
	var bracket, start, caret bool
	for {
		ch := s.get()
		switch {
		case ch == eof:
			return b.String(), false
		case ch == '\n':
			s.unget(ch)
			return b.String(), false
		case !bracket && ch == delim:
			return b.String(), true
		}
		switch {
		case bracket && ch == '^' && start && !caret:
			caret = true
			b.WriteByte(byte(ch))
			continue
		case bracket && ch == ']' && !start:
			bracket = false
			b.WriteByte(byte(ch))
		case bracket && ch == '[':
			b.WriteByte(byte(ch))
			if !s.class(&b) {
				return b.String(), false
			}
		case bracket && ch == '\\':
			b.WriteByte(byte(ch))
			next := s.get()
			if next == 'n' || next == delim {
				b.WriteByte(byte(next))
			} else {
				s.unget(next)
			}
		case bracket:
			b.WriteByte(byte(ch))
		case ch == '[' && regex:
			bracket, start, caret = true, true, false
			b.WriteByte(byte(ch))
			continue
		case ch == '\\':
			next := s.get()
			switch {
			case next == eof:
				return b.String(), false
			case next == '\n':
				if warn {
					s.warn(next)
				}
				b.WriteByte('\n')
				continue
			}
			if warn && next != delim && next != '\\' && next != '&' && !isDigit(next) {
				s.warn(next)
			}
			b.WriteByte('\\')
			b.WriteByte(byte(next))
			if next == 'c' && regex {
				// \c takes the character after it too
				c := s.get()
				switch c {
				case eof:
					return b.String(), false
				case '\n':
					s.unget(c)
					return b.String(), false
				}
				b.WriteByte(byte(c))
			}
		default:
			b.WriteByte(byte(ch))
		}
		start = false
	}
}

// warn notes the warning of GNU sed about a backslash before c in s.
func (s *scanner) warn(c int) {
	s.warns = append(s.warns, fmt.Sprintf(`using "\%c" in the 's' command is not portable`, byte(c)))
}

// class reads the rest of a class, such as [:alpha:], an equivalence
// class or a collating element in a bracket, after its [, into b. It reads
// nothing when the next character is not :, . or =. The delimiter does not
// end a class, as in GNU sed. It returns false when the class has no end.
func (s *scanner) class(b *bytes.Buffer) bool {
	kind := s.get()
	if kind != ':' && kind != '.' && kind != '=' {
		s.unget(kind)
		return true
	}
	b.WriteByte(byte(kind))
	last := eof
	for {
		ch := s.get()
		switch ch {
		case eof:
			return false
		case '\n':
			s.unget(ch)
			return false
		}
		b.WriteByte(byte(ch))
		if last == kind && ch == ']' {
			return true
		}
		last = ch
	}
}

// substitution reads the rest of an s command: the expression, the
// replacement, the flags, the delimiter and the file of the flag w, in
// that order. at is the place that GNU sed names for an error of the
// expression or of the replacement: after the flags and the semicolon or
// newline that ends them. box is the place that it names for --sandbox:
// after the flag w, or else at.
func (s *scanner) substitution() (args []string, at, box int) {
	delim := s.get()
	rx, ok := s.match(delim, true, true)
	if !ok {
		s.fail("unterminated 's' command")
	}
	repl, ok := s.match(delim, false, true)
	if !ok {
		s.fail("unterminated 's' command")
	}
	var flags []byte
	var p, g, n bool
	done := func(name string, box int) ([]string, int, int) {
		if rx == "" && strings.ContainsAny(string(flags), "iImM") {
			s.fail("cannot specify modifiers on empty regexp")
		}
		if box < 0 {
			box = s.pos
		}
		return []string{rx, repl, string(flags), string(rune(delim)), name}, s.pos, box
	}
	for {
		c := s.get()
		switch c {
		case 'i', 'I', 'm', 'M', 'e':
			if s.mode == modeBasic {
				s.fail("unknown option to 's'")
			}
			flags = append(flags, byte(c))
		case 'p':
			if p {
				s.fail("multiple 'p' options to 's' command")
			}
			p = true
			flags = append(flags, byte(c))
		case 'g':
			if g {
				s.fail("multiple 'g' options to 's' command")
			}
			g = true
			flags = append(flags, byte(c))
		case '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
			num := s.integer(c)
			if n {
				s.fail("multiple number options to 's' command")
			}
			if strings.TrimLeft(num, "0") == "" {
				s.fail("number option to 's' command may not be zero")
			}
			n = true
			flags = append(flags, num...)
		case 'w':
			box := s.pos
			return done(s.filename(), box)
		case ' ', '\t':
		case '}', '#':
			s.unget(c)
			return done("", -1)
		case '\n', ';', eof:
			return done("", -1)
		case '\r':
			if s.get() == '\n' {
				return done("", -1)
			}
			s.fail("unknown option to 's'")
		default:
			s.fail("unknown option to 's'")
		}
	}
}

// translation reads the rest of a y command: its two sets of characters,
// with their escapes turned into the characters.
func (s *scanner) translation() []string {
	delim := s.get()
	src, ok := s.match(delim, false, false)
	if !ok {
		s.fail("unterminated 'y' command")
	}
	dst, ok := s.match(delim, false, false)
	if !ok {
		s.fail("unterminated 'y' command")
	}
	// GNU sed refuses \c at the end of a set
	bad := endsWithC(src) || endsWithC(dst)
	src, dst = unescapeSet(src, rune(delim)), unescapeSet(dst, rune(delim))
	n, m := len(src), len(dst)
	if s.utf8 {
		n, m = utf8.RuneCountInString(src), utf8.RuneCountInString(dst)
	}
	if n != m || bad {
		s.fail("'y' command strings have different lengths")
	}
	s.endOfCommand()
	return []string{src, dst}
}

// text reads the text of a, i, c or e, as GNU sed reads it. After blanks,
// a backslash and a newline start the text on the next line, and a
// backslash and another character start it with that character. Without a
// backslash, the text is the rest of the line, a form of GNU that --posix
// refuses. A backslash at the end of a line goes on to the next line, and
// a backslash before another character escapes it, as in \t. At the end
// of a piece, a backslash goes on to the next piece. A text ends with a
// newline. a\ at the end of the program gives an empty text, which writes
// nothing, as in GNU sed, where $a\ only ends a last line that has no
// newline.
func (s *scanner) text(letter int) string {
	c := s.nonblank()
	if letter == 'e' && (c == eof || c == '\n') {
		return ""
	}
	if c == eof {
		s.fail("expected \\ after 'a', 'c' or 'i'")
	}
	var raw []byte
	if c == '\\' {
		c = s.get()
		switch {
		case c == eof && s.mode == modeBasic:
			s.fail("incomplete command")
		case c == eof:
			if !s.nextPiece() {
				// the text waits for a piece that does not come
				return ""
			}
		case c != '\n':
			raw = append(raw, byte(c))
		}
	} else {
		if s.mode == modeBasic {
			s.fail("expected \\ after 'a', 'c' or 'i'")
		}
		s.unget(c)
	}
	for {
		c = s.get()
		if c == eof || c == '\n' {
			break
		}
		if c == '\\' {
			c = s.get()
			if c == eof {
				if s.mode == modeBasic {
					s.fail("incomplete command")
				}
				if !s.nextPiece() {
					// the text waits for a piece that does not come,
					// and GNU sed keeps it as it reads it, with its
					// escapes
					return string(raw) + "\n"
				}
				raw = append(raw, '\\', '\n')
				continue
			}
			raw = append(raw, '\\')
		}
		raw = append(raw, byte(c))
	}
	return textValue(raw)
}

// textValue turns the escapes of the text raw of a, i, c or e into their
// characters, and ends the text with a newline.
func textValue(raw []byte) string {
	var b bytes.Buffer
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c == '\\' && i+1 < len(raw) {
			if v, n := escapeValue(string(raw[i+1 : min(i+5, len(raw))])); n > 0 {
				b.WriteByte(v)
				i += n
				continue
			}
			i++
			c = raw[i]
		}
		b.WriteByte(c)
	}
	b.WriteByte('\n')
	return b.String()
}

// unescape returns the character that a backslash before c stands for in
// a text: a control character for \a, \f, \n, \r, \t and \v, and c itself
// otherwise.
func unescape(c rune) rune {
	switch c {
	case 'a':
		return '\a'
	case 'f':
		return '\f'
	case 'n':
		return '\n'
	case 'r':
		return '\r'
	case 't':
		return '\t'
	case 'v':
		return '\v'
	}
	return c
}

// endsWithC reports whether the set s of y ends with the escape \c, which
// has no character to turn into a control character.
func endsWithC(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			if s[i+1] == 'c' && i+2 == len(s) {
				return true
			}
			i++
		}
	}
	return false
}

// unescapeSet turns the escapes of a set of y into their characters: \\
// into a backslash, a backslash before the delimiter delim into the
// delimiter, and the escapes of characters, such as \n and \x41, into
// those characters. A backslash before another character stands for that
// character, as in GNU sed.
func unescapeSet(s string, delim rune) string {
	var buffer bytes.Buffer
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c != '\\' || i+1 == len(s) {
			buffer.WriteByte(c)
			continue
		}
		next, size := utf8.DecodeRuneInString(s[i+1:])
		if next == '\\' || next == delim {
			buffer.WriteRune(next)
			i += size
			continue
		}
		if v, n := escapeValue(s[i+1:]); n > 0 {
			buffer.WriteByte(v)
			i += n
			continue
		}
		buffer.WriteString(s[i+1 : i+1+size])
		i += size
	}
	return buffer.String()
}
