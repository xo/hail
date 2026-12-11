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
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c == '\\' {
			// GNU sed drops a backslash at the end of the script
			if i+1 == len(raw) {
				break
			}
			i++
			c = unescape(raw[i])
		}
		buffer.WriteRune(c)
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

func readSubstitution(r *locReader) ([]string, error) {
	var ans = make([]string, 4)
	var err error

	// step 1.: get the delimiter character for substitutions
	var delimiter rune
	delimiter, _, err = r.ReadRune()
	if err != nil {
		return ans, err
	}
	if delimiter == '\n' || delimiter == '\\' {
		return ans, fmt.Errorf("unterminated 's' command")
	}
	ans[3] = string(delimiter)

	// step 2.: read the regexp
	ans[0], err = readDelimited(r, delimiter)
	if err != nil {
		return ans, err
	}

	// step 3.: read the replacement
	ans[1], err = readReplacement(r, delimiter)
	if err != nil {
		return ans, err
	}

	// step 4.: read the modifiers
	ans[2], err = readIdentifier(r)

	return ans, err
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
// into a backslash, \n into a newline, and a backslash before the
// delimiter delim into the delimiter.
func unescapeSet(s string, delim rune) string {
	var buffer bytes.Buffer
	rs := []rune(s)
	for i := 0; i < len(rs); i++ {
		c := rs[i]
		if c == '\\' && i+1 < len(rs) {
			switch next := rs[i+1]; {
			case next == '\\' || next == delim:
				c = next
				i++
			case next == 'n':
				c = '\n'
				i++
			}
		}
		buffer.WriteRune(c)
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
			toks = append(toks, &token{topLoc, tok_EOL, cur, nil})
		case ',':
			toks = append(toks, &token{topLoc, tok_COMMA, cur, nil})
		case '{':
			toks = append(toks, &token{topLoc, tok_LBRACE, cur, nil})
		case '}':
			toks = append(toks, &token{topLoc, tok_RBRACE, cur, nil})
		case '!':
			toks = append(toks, &token{topLoc, tok_BANG, cur, nil})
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
			rx, err = readDelimited(&rdr, delim)
			if err == nil {
				flags, err = readFlags(&rdr)
			}
			toks = append(toks, &token{topLoc, tok_RX, delim, []string{rx, flags}})
		case '$':
			toks = append(toks, &token{topLoc, tok_DOLLAR, cur, nil})
		case ':':
			var label string
			label, err = readIdentifier(&rdr)
			toks = append(toks, &token{topLoc, tok_LABEL, cur, []string{label}})
		case 'b', 't', 'T': // branches...
			var label string
			label, err = readIdentifier(&rdr)
			toks = append(toks, &token{topLoc, tok_CMD, cur, []string{label}})
		case 's': // substitution
			var args []string
			args, err = readSubstitution(&rdr)
			toks = append(toks, &token{topLoc, tok_CMD, cur, args})
		case 'y': // translation
			var args []string
			args, err = readTranslation(&rdr)
			toks = append(toks, &token{topLoc, tok_CMD, cur, args})
		case 'c': // change
			var txt string
			txt, err = readText(&rdr)
			toks = append(toks, &token{topLoc, tok_CHANGE, cur, []string{txt}})
		case 'i', 'a': // insert or append
			var txt string
			txt, err = readText(&rdr)
			toks = append(toks, &token{topLoc, tok_CMD, cur, []string{txt}})
		case 'e':
			var command string
			command, err = readLine(&rdr)
			toks = append(toks, &token{topLoc, tok_CMD, cur, []string{command}})
		case 'q', 'Q', 'l':
			// the exit status of q and Q, or the length of the lines of l
			var status string
			status, err = readOptionalNumber(&rdr)
			toks = append(toks, &token{topLoc, tok_CMD, cur, []string{status}})
		case '+', '~':
			// the end ADDR,+N or ADDR,~N of a range
			var num string
			num, err = readOptionalNumber(&rdr)
			toks = append(toks, &token{topLoc, tok_NUM, cur, []string{num}})
		case 'r', 'w', 'R', 'W':
			var fname string
			fname, err = readFilename(&rdr)
			toks = append(toks, &token{topLoc, tok_CMD, cur, []string{fname}})
		default:
			if unicode.IsDigit(cur) {
				var args []string
				args, err = readAddress(&rdr, cur)
				toks = append(toks, &token{topLoc, tok_NUM, cur, args})
			} else {
				// it's just a argument-free command
				toks = append(toks, &token{topLoc, tok_CMD, cur, nil})
			}
		}
	}

	if err != io.EOF {
		return toks, fmt.Errorf("Error reading... <%s> %v", err.Error(), &topLoc)
	}
	return toks, nil
}
