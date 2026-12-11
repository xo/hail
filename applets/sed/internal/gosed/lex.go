package gosed

// the lexer for SED.  The point of the lexer is to
// reliably transform the input into a series of token structs.
// These structs know the source location, and the token type, and
// any arguments to the token (e.g., a regexp's '/' argument is the
// regular expression itself).
//
// The lexer also simplifies and regularises the input, for instance
// by eliminating comments.

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"unicode"
	"unicode/utf8"
)

type location struct {
	line int
	pos  int
}

func (l *location) String() string {
	return fmt.Sprintf("at line %d, pos %d", l.line, l.pos)
}

const (
	tok_NUM = iota
	tok_RX
	tok_COMMA
	tok_BANG
	tok_DOLLAR
	tok_LBRACE
	tok_RBRACE
	tok_EOL
	tok_CMD
	tok_CHANGE
	tok_LABEL
)

type token struct {
	location
	typ    int
	letter rune
	args   []string
	// at is the place in the program that an error of the command names
	// when it is not the command, as the flag w of s.
	at location
}

// ----------------------------------------------------------
//
//	Location-tracking reader
//
// ----------------------------------------------------------
type locReader struct {
	location
	eol bool // state for end of line, true when last rune was '\n'
	r   *bufio.Reader
}

func (lr *locReader) ReadRune() (rune, int, error) {
	r, i, err := lr.r.ReadRune()

	lr.pos++

	if lr.eol {
		lr.pos = 1
		lr.line++
		lr.eol = false
	}
	if r == '\n' {
		lr.eol = true
	}

	return r, i, err
}

func (lr *locReader) UnreadRune() error {
	lr.pos--
	lr.eol = false

	if lr.pos == 0 {
		lr.line--
		lr.eol = true
	}
	return lr.r.UnreadRune()
}

// ----------------------------------------------------------
// lexer functions
// ----------------------------------------------------------
func skipComment(r *locReader) (rune, error) {
	var err error
	var cur rune = ' '
	for (cur != '\n') && (err == nil) {
		cur, _, err = r.ReadRune()
	}
	return ';', err
}

func skipWS(r *locReader) (rune, error) {
	var err error
	var cur rune = ' '
	for {
		switch {
		case cur == '\n':
			return ';', err
		case cur == '#':
			return skipComment(r)
		case !unicode.IsSpace(cur):
			return cur, err
		}
		cur, _, err = r.ReadRune()
	}
}

// skipBlanks skips spaces and tabs, and returns the next rune.
func skipBlanks(r *locReader) (rune, error) {
	for {
		cur, _, err := r.ReadRune()
		if err != nil || (cur != ' ' && cur != '\t') {
			return cur, err
		}
	}
}

func readNumber(r *locReader, character rune) (string, error) {
	var buffer bytes.Buffer

	var err error
	for (err == nil) && unicode.IsDigit(character) {
		buffer.WriteRune(character)
		character, _, err = r.ReadRune()
	}

	if err == nil {
		err = r.UnreadRune()
	}

	return buffer.String(), err
}

// readOptionalNumber reads the number after blanks, as after q and Q, or
// after + in ADDR,+N. It returns "" when no number comes.
func readOptionalNumber(r *locReader) (string, error) {
	c, err := skipBlanks(r)
	switch {
	case err != nil:
		return "", err
	case !unicode.IsDigit(c):
		return "", r.UnreadRune()
	}
	return readNumber(r, c)
}

// readAddress reads the address of a line that starts with the digit
// character: a number, or FIRST~STEP as in GNU sed. It returns the number,
// or the numbers FIRST and STEP. A missing STEP is 0, as in GNU sed.
func readAddress(r *locReader, character rune) ([]string, error) {
	num, err := readNumber(r, character)
	if err != nil {
		return []string{num}, err
	}
	c, _, err := r.ReadRune()
	if err != nil {
		return []string{num}, err
	}
	if c != '~' {
		return []string{num}, r.UnreadRune()
	}
	c, _, err = r.ReadRune()
	switch {
	case err != nil:
		return []string{num, "0"}, err
	case !unicode.IsDigit(c):
		return []string{num, "0"}, r.UnreadRune()
	}
	step, err := readNumber(r, c)
	return []string{num, step}, err
}

// readDelimited reads until it finds the delimter character,
// returning the string (not including the delimiter). It does
// allow the delimiter to be escaped by a backslash ('\'), and it
// keeps each backslash and the character after it.
// It is an error to reach EOL while looking for the delimiter.
func readDelimited(r *locReader, delimiter rune) (string, error) {
	var buffer bytes.Buffer

	var err error
	var character rune

	character, _, err = r.ReadRune()
	for (err == nil) && (character != '\n') && (character != delimiter) {
		buffer.WriteRune(character)
		if character == '\\' {
			character, _, err = r.ReadRune()
			if err != nil || character == '\n' {
				break
			}
			buffer.WriteRune(character)
		}
		character, _, err = r.ReadRune()
	}

	if character == '\n' {
		err = fmt.Errorf("end-of-line while looking for %c", delimiter)
	}

	if err == io.EOF {
		err = fmt.Errorf("end-of-file while looking for %c", delimiter)
	}

	return buffer.String(), err
}

// readRegex reads an expression up to the delimiter, and returns it
// without the delimiter, as GNU sed 4.10 reads it. It keeps each backslash
// and the character after it, for sedExpr. After \c it keeps one more
// character, which can be the delimiter or a backslash. The delimiter does
// not end the expression inside a bracket, such as [/], or inside a class
// such as [:alpha:] in a bracket. A backslash in a bracket stands for
// itself, except before n and the delimiter, where it stays with the
// character after it.
func readRegex(r *locReader, delimiter rune) (string, error) {
	var buffer bytes.Buffer
	// bracket is true inside a bracket. start is true before the first
	// character of the set, where ] stands for itself, and caret is true
	// after its ^.
	var bracket, start, caret bool
	for {
		ch, _, err := r.ReadRune()
		switch {
		case err == io.EOF:
			return buffer.String(), fmt.Errorf("end-of-file while looking for %c", delimiter)
		case err != nil:
			return buffer.String(), err
		case ch == '\n':
			return buffer.String(), fmt.Errorf("end-of-line while looking for %c", delimiter)
		case !bracket && ch == delimiter:
			return buffer.String(), nil
		}
		buffer.WriteRune(ch)
		switch {
		case bracket && ch == '^' && start && !caret:
			caret = true
			continue
		case bracket && ch == ']' && !start:
			bracket = false
		case bracket && ch == '[':
			if err := readClass(r, &buffer, delimiter); err != nil {
				return buffer.String(), err
			}
		case bracket && ch == '\\':
			next, _, err := r.ReadRune()
			switch {
			case err != nil:
				continue
			case next == 'n' || next == delimiter:
				buffer.WriteRune(next)
			default:
				err = r.UnreadRune()
			}
			if err != nil {
				return buffer.String(), err
			}
		case bracket:
		case ch == '[':
			bracket, start, caret = true, true, false
			continue
		case ch == '\\':
			// \c takes the character after it too
			for n := 0; n < 2; n++ {
				next, _, err := r.ReadRune()
				if err == nil && next == '\n' {
					err = fmt.Errorf("end-of-line while looking for %c", delimiter)
				}
				if err == io.EOF {
					err = fmt.Errorf("end-of-file while looking for %c", delimiter)
				}
				if err != nil {
					return buffer.String(), err
				}
				buffer.WriteRune(next)
				if next != 'c' || n > 0 {
					break
				}
			}
		}
		start = false
	}
}

// readClass reads the rest of a class, such as [:alpha:], an equivalence
// class or a collating element in a bracket, after its [. It reads nothing
// when the next character is not :, . or =. The delimiter does not end a
// class, as in GNU sed.
func readClass(r *locReader, buffer *bytes.Buffer, delimiter rune) error {
	kind, _, err := r.ReadRune()
	if err != nil {
		return nil
	}
	if kind != ':' && kind != '.' && kind != '=' {
		return r.UnreadRune()
	}
	buffer.WriteRune(kind)
	var last rune
	for {
		ch, _, err := r.ReadRune()
		switch {
		case err == io.EOF:
			return fmt.Errorf("end-of-file while looking for %c", delimiter)
		case err != nil:
			return err
		case ch == '\n':
			return fmt.Errorf("end-of-line while looking for %c", delimiter)
		}
		buffer.WriteRune(ch)
		if last == kind && ch == ']' {
			return nil
		}
		last = ch
	}
}

// readReplacement reads until it finds the delimter character,
// returning the string (not including the delimiter). It keeps each
// backslash and the character after it, which can be the delimiter or a
// newline, for expandReplacement. It drops a carriage return.
// It is an error to reach an unescaped EOL while looking for the delimiter.
func readReplacement(r *locReader, delimiter rune) (string, error) {
	var buffer bytes.Buffer

	var err error
	var character rune

	character, _, err = r.ReadRune()
	for err == nil && character != delimiter && character != '\n' {
		switch character {
		case '\r':
		case '\\':
			buffer.WriteRune(character)
			character, _, err = r.ReadRune()
			if err != nil {
				break
			}
			buffer.WriteRune(character)
		default:
			buffer.WriteRune(character)
		}
		if err == nil {
			character, _, err = r.ReadRune()
		}
	}

	if character == '\n' {
		err = fmt.Errorf("end-of-line while looking for %c", delimiter)
	}

	if err == io.EOF {
		err = fmt.Errorf("end-of-file while looking for %c", delimiter)
	}

	return buffer.String(), err
}

// readText reads the text of a, i or c, as GNU sed reads it. After
// blanks, a backslash and a newline start the text on the next line, and
// a backslash and another character start it with that character. Without
// a backslash, the text is the rest of the line. A backslash at the end of
// a line goes on to the next line, and a backslash before another
// character escapes it, as in \t. A text that is not empty ends with a
// newline. An empty text writes nothing, as in GNU sed, where $a\ only
// ends a last line that has no newline.
func readText(r *locReader) (string, error) {
	var raw []rune
	ch, err := skipBlanks(r)
	switch {
	case err == io.EOF:
		return "", fmt.Errorf("expected \\ after a, c or i")
	case err != nil:
		return "", err
	case ch == '\\':
		ch, _, err = r.ReadRune()
		if err == nil && ch != '\n' {
			raw = append(raw, ch)
		}
	default:
		err = r.UnreadRune()
	}
	if err == io.EOF {
		return "", nil
	}
	for err == nil {
		ch, _, err = r.ReadRune()
		if err != nil || ch == '\n' {
			break
		}
		raw = append(raw, ch)
		if ch == '\\' {
			ch, _, err = r.ReadRune()
			if err == nil {
				raw = append(raw, ch)
			}
		}
	}
	if err != nil && err != io.EOF {
		return "", err
	}
	if len(raw) == 0 {
		return "", nil
	}
	var buffer bytes.Buffer
	s := string(raw)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\\' {
			// GNU sed drops a backslash at the end of the script
			if i+1 == len(s) {
				break
			}
			if v, n := escapeValue(s[i+1:]); n > 0 {
				buffer.WriteByte(v)
				i += n
				continue
			}
			i++
			c = s[i]
		}
		buffer.WriteByte(c)
	}
	buffer.WriteByte('\n')
	return buffer.String(), nil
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

// readFilename reads the name of the file of r or w: the rest of the line,
// after blanks, as GNU sed reads it.
func readFilename(r *locReader) (string, error) {
	name, err := readLine(r)
	if err == nil && name == "" {
		err = fmt.Errorf("missing filename in r/R/w/W commands")
	}
	return name, err
}

// readLine reads the rest of the line after blanks, as for the file name
// of r or the command of e. A backslash does not go on to the next line,
// as in GNU sed.
func readLine(r *locReader) (string, error) {
	var buffer bytes.Buffer
	ch, err := skipBlanks(r)
	for err == nil && ch != '\n' {
		buffer.WriteRune(ch)
		ch, _, err = r.ReadRune()
	}
	if err == io.EOF {
		err = nil
	}
	return buffer.String(), err
}

// readFlags reads the flags I and M after the expression of an address.
func readFlags(r *locReader) (string, error) {
	var buffer bytes.Buffer
	for {
		ch, _, err := r.ReadRune()
		if err != nil {
			return buffer.String(), err
		}
		if ch != 'I' && ch != 'M' {
			return buffer.String(), r.UnreadRune()
		}
		buffer.WriteRune(ch)
	}
}

// readIdentifier skips any whitespace, and then reads until it
// finds either a ';' or a non-alphanumeric character.  It
// returns the string it reads.
func readIdentifier(r *locReader) (string, error) {
	var buffer bytes.Buffer

	var err error
	var character rune

	character, err = skipWS(r)
	for (err == nil) && (character != ';') && !unicode.IsSpace(character) {
		buffer.WriteRune(character)
		character, _, err = r.ReadRune()
	}

	if err == nil {
		err = r.UnreadRune()
	}
	return buffer.String(), err
}

// readLabel reads the label of b, t or T, or the version of v, after
// blanks. As in GNU sed, the label ends at a blank, a semicolon, a closing
// brace or a comment, and the reader stops before that character.
func readLabel(r *locReader) (string, error) {
	var buffer bytes.Buffer
	ch, _, err := r.ReadRune()
	for err == nil && (ch == ' ' || ch == '\t') {
		ch, _, err = r.ReadRune()
	}
	for err == nil && !unicode.IsSpace(ch) && ch != ';' && ch != '}' && ch != '#' {
		buffer.WriteRune(ch)
		ch, _, err = r.ReadRune()
	}
	if err == io.EOF {
		// the read at the end moved the place past the last character
		r.pos--
		return buffer.String(), nil
	}
	if err == nil {
		err = r.UnreadRune()
	}
	return buffer.String(), err
}

// readSubstitution reads the rest of an s command: the expression, the
// replacement, the flags, the delimiter and the file of the flag w, in
// that order. at is the place of the flag w.
func readSubstitution(r *locReader) (ans []string, at location, err error) {
	ans = make([]string, 5)

	// step 1.: get the delimiter character for substitutions
	var delimiter rune
	delimiter, _, err = r.ReadRune()
	if err != nil {
		return ans, at, err
	}
	if delimiter == '\n' || delimiter == '\\' {
		return ans, at, fmt.Errorf("unterminated 's' command")
	}
	ans[3] = string(delimiter)

	// step 2.: read the regexp
	ans[0], err = readRegex(r, delimiter)
	if err != nil {
		return ans, at, err
	}

	// step 3.: read the replacement
	ans[1], err = readReplacement(r, delimiter)
	if err != nil {
		return ans, at, err
	}

	// step 4.: read the modifiers
	ans[2], ans[4], at, err = readSubstFlags(r)
	return ans, at, err
}

// readSubstFlags reads the flags of s. As in GNU sed, blanks can come
// between the flags, and the flags end at a semicolon, a newline, a
// closing brace or a comment. The flag w ends them too: the rest of the
// line is the name of its file, which name returns. at is the place that
// GNU sed names when --sandbox refuses the flag e or w: the w, or else the
// semicolon or newline that ends the flags, or else their last character.
func readSubstFlags(r *locReader) (flags, name string, at location, err error) {
	var buffer bytes.Buffer
	for {
		var ch rune
		ch, _, err = r.ReadRune()
		switch {
		case err == io.EOF:
			// the read at the end moved the place past the last character
			r.pos--
			return buffer.String(), "", r.location, nil
		case err != nil:
			return buffer.String(), "", at, err
		case ch == ' ' || ch == '\t':
		case ch == ';' || ch == '\n':
			at = r.location
			return buffer.String(), "", at, r.UnreadRune()
		case ch == '}' || ch == '#':
			err = r.UnreadRune()
			return buffer.String(), "", r.location, err
		case ch == 'w':
			at = r.location
			name, err = readFilename(r)
			return buffer.String(), name, at, err
		default:
			buffer.WriteRune(ch)
		}
	}
}

func readTranslation(r *locReader) ([]string, error) {
	var ans = make([]string, 2)
	var err error

	// step 1.: get the delimiter character for substitutions
	var delimiter rune
	delimiter, _, err = r.ReadRune()
	if err != nil {
		return ans, err
	}

	// step 2.: read the regexp
	ans[0], err = readDelimited(r, delimiter)
	if err != nil {
		return ans, err
	}

	// step 3.: read the replacement
	ans[1], err = readDelimited(r, delimiter)
	if err != nil {
		return ans, err
	}

	ans[0], ans[1] = unescapeSet(ans[0], delimiter), unescapeSet(ans[1], delimiter)
	return ans, err
}

// unescapeSet turns the escapes of a set of y into their characters: \\
// into a backslash, a backslash before the delimiter delim into the
// delimiter, and the escapes of characters, such as \n and \x41, into
// those characters.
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
		buffer.WriteByte(c)
	}
	return buffer.String()
}

// lex reads the whole program, and returns its tokens. On an error it
// returns the tokens before the error, and the error.
func lex(r *bufio.Reader) ([]*token, error) {
	var toks []*token

	rdr := locReader{}
	rdr.r = r
	rdr.eol = true

	var err error
	var cur rune

	var topLoc = rdr.location

	for err == nil {
		cur, err = skipWS(&rdr)
		if err != nil {
			break
		}

		topLoc = rdr.location // remember the start of the command

		switch cur {
		case ';':
			toks = append(toks, &token{topLoc, tok_EOL, cur, nil, location{}})
		case ',':
			toks = append(toks, &token{topLoc, tok_COMMA, cur, nil, location{}})
		case '{':
			toks = append(toks, &token{topLoc, tok_LBRACE, cur, nil, location{}})
		case '}':
			toks = append(toks, &token{topLoc, tok_RBRACE, cur, nil, location{}})
		case '!':
			toks = append(toks, &token{topLoc, tok_BANG, cur, nil, location{}})
		case '/', '\\':
			// /RE/, or \cREc with the delimiter c. The letter of the
			// token is the delimiter.
			delim := cur
			if cur == '\\' {
				delim, _, err = rdr.ReadRune()
				if err == nil && (delim == '\n' || delim == '\\') {
					err = fmt.Errorf("unexpected delimiter %q", delim)
				}
				if err != nil {
					break
				}
			}
			var rx, flags string
			rx, err = readRegex(&rdr, delim)
			if err == nil {
				flags, err = readFlags(&rdr)
			}
			toks = append(toks, &token{topLoc, tok_RX, delim, []string{rx, flags}, location{}})
		case '$':
			toks = append(toks, &token{topLoc, tok_DOLLAR, cur, nil, location{}})
		case ':':
			var label string
			label, err = readIdentifier(&rdr)
			toks = append(toks, &token{topLoc, tok_LABEL, cur, []string{label}, location{}})
		case 'b', 't', 'T': // branches...
			var label string
			label, err = readLabel(&rdr)
			toks = append(toks, &token{location: topLoc, typ: tok_CMD, letter: cur, args: []string{label}})
		case 'v':
			// the version of GNU sed that the script needs
			var version string
			version, err = readLabel(&rdr)
			toks = append(toks, &token{topLoc, tok_CMD, cur, []string{version}, rdr.location})
		case 's': // substitution
			var args []string
			var at location
			args, at, err = readSubstitution(&rdr)
			toks = append(toks, &token{topLoc, tok_CMD, cur, args, at})
		case 'y': // translation
			var args []string
			args, err = readTranslation(&rdr)
			toks = append(toks, &token{topLoc, tok_CMD, cur, args, location{}})
		case 'c': // change
			var txt string
			txt, err = readText(&rdr)
			toks = append(toks, &token{topLoc, tok_CHANGE, cur, []string{txt}, location{}})
		case 'i', 'a': // insert or append
			var txt string
			txt, err = readText(&rdr)
			toks = append(toks, &token{topLoc, tok_CMD, cur, []string{txt}, location{}})
		case 'e':
			var command string
			command, err = readLine(&rdr)
			toks = append(toks, &token{topLoc, tok_CMD, cur, []string{command}, location{}})
		case 'q', 'Q', 'l':
			// the exit status of q and Q, or the length of the lines of l
			var status string
			status, err = readOptionalNumber(&rdr)
			toks = append(toks, &token{topLoc, tok_CMD, cur, []string{status}, location{}})
		case '+', '~':
			// the end ADDR,+N or ADDR,~N of a range
			var num string
			num, err = readOptionalNumber(&rdr)
			toks = append(toks, &token{topLoc, tok_NUM, cur, []string{num}, location{}})
		case 'r', 'w', 'R', 'W':
			var fname string
			fname, err = readFilename(&rdr)
			toks = append(toks, &token{topLoc, tok_CMD, cur, []string{fname}, location{}})
		default:
			if unicode.IsDigit(cur) {
				var args []string
				args, err = readAddress(&rdr, cur)
				toks = append(toks, &token{topLoc, tok_NUM, cur, args, location{}})
			} else {
				// it's just a argument-free command
				toks = append(toks, &token{topLoc, tok_CMD, cur, nil, location{}})
			}
		}
	}

	if err != io.EOF {
		return toks, fmt.Errorf("Error reading... <%s> %v", err.Error(), &topLoc)
	}
	return toks, nil
}
