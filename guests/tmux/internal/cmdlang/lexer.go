/*
 * Copyright (c) 2019 Nicholas Marriott <nicholas.marriott@gmail.com>
 *
 * Permission to use, copy, modify, and distribute this software for any
 * purpose with or without fee is hereby granted, provided that the above
 * copyright notice and this permission notice appear in all copies.
 *
 * THE SOFTWARE IS PROVIDED "AS IS" AND THE AUTHOR DISCLAIMS ALL WARRANTIES
 * WITH REGARD TO THIS SOFTWARE INCLUDING ALL IMPLIED WARRANTIES OF
 * MERCHANTABILITY AND FITNESS. IN NO EVENT SHALL THE AUTHOR BE LIABLE FOR
 * ANY SPECIAL, DIRECT, INDIRECT, OR CONSEQUENTIAL DAMAGES OR ANY DAMAGES
 * WHATSOEVER RESULTING FROM LOSS OF MIND, USE, DATA OR PROFITS, WHETHER
 * IN AN ACTION OF CONTRACT, NEGLIGENCE OR OTHER TORTIOUS ACTION, ARISING
 * OUT OF OR IN CONNECTION WITH THE USE OR PERFORMANCE OF THIS SOFTWARE.
 */

// This file has the words of the command language, from the function yylex and
// its helpers in cmd-parse.y of tmux (D107).

package cmdlang

import (
	"bytes"
	"strconv"
	"unicode/utf8"
)

const (
	// maxAssignment is the most bytes that an assignment can have.
	maxAssignment = 16384
	// maxName is one more than the most bytes that the name of a variable or
	// of a user can have.
	maxName = 1023
	// eof is the character that ends the input.
	eof = -1
)

// token is a kind of word.
type token uint8

const (
	tokenNone token = iota
	tokenEOF
	tokenError
	tokenHidden
	tokenIf
	tokenElse
	tokenElif
	tokenEndif
	tokenFormat
	tokenWord
	tokenEquals
	tokenNewline
	tokenSemicolon
	tokenOpen
	tokenClose
)

// lexer splits the input into words. It reads the variables and the home
// directories while it does so, because an assignment changes the words after
// it.
type lexer struct {
	host *Parser
	in   *Input

	// data is the input, and off is the place in it. file selects the rules
	// of a file. back then holds the characters that were put back.
	data []byte
	off  int
	file bool
	back []int

	// escapes counts the backslashes that were read and not yet returned.
	escapes int
	// condition is set after a word such as %if, where #{ opens a format.
	condition bool
	eol       bool
	eof       bool

	// text is the text of the last word.
	text string
	err  error
}

// fail records the first error.
func (l *lexer) fail(message string) {
	if l.err == nil {
		l.err = l.in.error(message)
	}
}

// readRaw returns the next character. In a buffer, the byte 0xff reads as the
// end of the input, because C reads it there as the number -1.
func (l *lexer) readRaw() int {
	if n := len(l.back); n > 0 {
		c := l.back[n-1]
		l.back = l.back[:n-1]
		return c
	}
	if l.off == len(l.data) {
		return eof
	}
	c := int(l.data[l.off])
	l.off++
	if c == 0xff && !l.file {
		return eof
	}
	return c
}

// unread puts c back. In a buffer, it goes back one byte, whatever c is.
func (l *lexer) unread(c int) {
	switch {
	case c == eof:
	case l.file:
		l.back = append(l.back, c)
	case l.off > 0:
		l.off--
	}
}

// read returns the next character. A backslash at the end of a line joins the
// line to the next one.
func (l *lexer) read() int {
	if l.escapes != 0 {
		l.escapes--
		return '\\'
	}
	for {
		c := l.readRaw()
		if c == '\\' {
			l.escapes++
			continue
		}
		if c == '\n' && l.escapes%2 == 1 {
			l.in.Line++
			l.escapes--
			continue
		}
		if l.escapes != 0 {
			l.unread(c)
			l.escapes--
			return '\\'
		}
		return c
	}
}

// next returns the kind of the next word, and leaves its text in l.text.
func (l *lexer) next() token {
	if l.eol {
		l.in.Line++
	}
	l.eol = false
	condition := l.condition
	l.condition = false

	for {
		c := l.read()
		switch c {
		case eof:
			// The input always ends with the end of a line.
			if l.eof {
				return tokenEOF
			}
			l.eof = true
			return tokenNewline
		case ' ', '\t':
			continue
		case '\r':
			c = l.carriageReturn()
		}

		switch c {
		case '\n':
			l.eol = true
			return tokenNewline
		case ';':
			return tokenSemicolon
		case '{':
			return tokenOpen
		case '}':
			return tokenClose
		case '#':
			next := l.read()
			if condition && next == '{' {
				return l.format()
			}
			for next != '\n' && next != eof {
				next = l.read()
			}
			if next == '\n' {
				l.in.Line++
				return tokenNewline
			}
			continue
		case '%':
			return l.directive()
		}

		if !l.word(c) {
			return tokenError
		}
		if isAssignment(l.text) {
			return tokenEquals
		}
		return tokenWord
	}
}

// carriageReturn reads after a carriage return, and returns a line feed when
// one follows.
func (l *lexer) carriageReturn() int {
	c := l.read()
	if c != '\n' {
		l.unread(c)
		return '\r'
	}
	return c
}

// directive reads a word that starts with a percent sign. A word of only
// percent signs and digits is the name of a pane.
func (l *lexer) directive() token {
	word := []byte{'%'}
	var c int
	for {
		if c = l.read(); c == eof || c == 0 || c == ' ' || c == '\t' || c == '\n' {
			break
		}
		word = append(word, byte(c))
	}
	l.unread(c)
	l.text = string(word)

	if len(bytes.TrimLeft(word, "%0123456789")) == 0 {
		return tokenWord
	}
	l.condition = true
	switch l.text {
	case "%hidden":
		return tokenHidden
	case "%if":
		return tokenIf
	case "%else":
		return tokenElse
	case "%elif":
		return tokenElif
	case "%endif":
		return tokenEndif
	}
	return tokenError
}

// format reads a format up to the brace that closes it. The first two
// characters are read already.
func (l *lexer) format() token {
	buf := []byte("#{")
	for brackets := 1; ; {
		c := l.read()
		if c == eof || c == '\n' {
			return tokenError
		}
		switch c {
		case '#':
			if c = l.read(); c == eof || c == '\n' {
				return tokenError
			}
			if c == '{' {
				brackets++
			}
			buf = append(buf, '#')
		case '}':
			if brackets--; brackets == 0 {
				l.text = cString(append(buf, '}'))
				return tokenFormat
			}
		}
		buf = append(buf, byte(c))
	}
}

// quoting says which quotes are open in a word.
type quoting uint8

const (
	quotingStart quoting = iota
	quotingNone
	quotingDouble
	quotingSingle
)

// word reads a word that starts with c, and reports whether it is valid.
func (l *lexer) word(c int) bool {
	var buf []byte
	state, last := quotingNone, quotingStart
loop:
	for c != eof {
		if state == quotingNone {
			if c == '\r' {
				c = l.carriageReturn()
			}
			switch c {
			case '\n', ' ', '\t', ';', '}':
				break loop
			}
		}

		// Spaces and a comment after a line feed in quotes go away.
		if c == '\n' {
			l.in.Line++
			buf = append(buf, '\n')
			c = l.afterNewline()
			continue
		}

		ok, special := true, true
		switch {
		case c == '\\' && state != quotingSingle:
			buf, ok = l.escape(buf)
		case c == '~' && last != state && state != quotingSingle:
			buf, ok = l.tilde(buf)
		case c == '$' && state != quotingSingle:
			buf, ok = l.variable(buf)
		default:
			special = false
		}
		if !ok {
			return false
		}
		if !special {
			if next, quote := state.after(c); quote {
				state = next
				c = l.read()
				continue
			}
			buf = append(buf, byte(c))
		}
		last = state
		c = l.read()
	}
	l.unread(c)
	l.text = cString(buf)
	return true
}

// after returns the quoting after the character c, and whether c is a quote
// that opens or closes it.
func (q quoting) after(c int) (quoting, bool) {
	switch {
	case c == '\'' && q == quotingNone:
		return quotingSingle, true
	case c == '"' && q == quotingNone:
		return quotingDouble, true
	case c == '\'' && q == quotingSingle, c == '"' && q == quotingDouble:
		return quotingNone, true
	}
	return q, false
}

// afterNewline reads the spaces and the comment that follow a line feed in
// quotes, and returns the character after them. A # before one of ,#{}: opens
// no comment, because formats and styles use it.
func (l *lexer) afterNewline() int {
	c := l.read()
	for c == ' ' || c == '\t' {
		c = l.read()
	}
	if c != '#' {
		return c
	}
	switch c = l.read(); c {
	case ',', '#', '{', '}', ':', 0:
		l.unread(c)
		return '#'
	}
	// The character after the # is not looked at, so a line that has only a #
	// hides the line after it too. C does the same.
	for {
		if c = l.read(); c == '\n' || c == eof {
			return c
		}
	}
}

// escape adds the character that a backslash gives.
func (l *lexer) escape(buf []byte) ([]byte, bool) {
	c := l.read()
	switch c {
	case '0', '1', '2', '3':
		if c2 := l.read(); isOctal(c2) {
			if c3 := l.read(); isOctal(c3) {
				return append(buf, byte(64*(c-'0')+8*(c2-'0')+(c3-'0'))), true
			}
		}
		l.fail("invalid octal escape")
		return buf, false
	case '4', '5', '6', '7':
		l.fail("invalid octal escape")
		return buf, false
	case eof:
		return buf, false
	case 'a':
		c = '\a'
	case 'b':
		c = '\b'
	case 'e':
		c = 0o33
	case 'f':
		c = '\f'
	case 's':
		c = ' '
	case 'v':
		c = '\v'
	case 'r':
		c = '\r'
	case 'n':
		c = '\n'
	case 't':
		c = '\t'
	case 'u':
		return l.unicode(buf, 'u', 4)
	case 'U':
		return l.unicode(buf, 'U', 8)
	}
	return append(buf, byte(c)), true
}

// unicode adds the character whose number has the given count of digits.
func (l *lexer) unicode(buf []byte, kind byte, digits int) ([]byte, bool) {
	message := `invalid \` + string(kind) + " argument"
	hex := make([]byte, 0, 8)
	for range digits {
		c := l.read()
		if c == eof || c == '\n' {
			return buf, false
		}
		if !isHex(c) {
			l.fail(message)
			return buf, false
		}
		hex = append(hex, byte(c))
	}
	n, err := strconv.ParseUint(string(hex), 16, 32)
	if err != nil || n == 0 || n > utf8.MaxRune || !utf8.ValidRune(rune(n)) {
		l.fail(message)
		return buf, false
	}
	return utf8.AppendRune(buf, rune(n)), true
}

// variable adds the value of the variable whose name follows. A dollar sign
// that no name follows stands for itself.
func (l *lexer) variable(buf []byte) ([]byte, bool) {
	c := l.read()
	if c == eof {
		return buf, false
	}
	var name []byte
	brackets := c == '{'
	if !brackets {
		if !isNameByte(c, true) {
			l.unread(c)
			return append(buf, '$'), true
		}
		name = append(name, byte(c))
	}
	for {
		c = l.read()
		if brackets && c == '}' {
			break
		}
		if !isNameByte(c, false) {
			if !brackets {
				l.unread(c)
				break
			}
			l.fail("invalid environment variable")
			return buf, false
		}
		if len(name) == maxName-1 {
			l.fail("environment variable is too long")
			return buf, false
		}
		name = append(name, byte(c))
	}
	value, _ := l.host.getenv(string(name))
	return append(buf, value...), true
}

// tilde adds the home directory of the user whose name follows, or of the
// user of the server.
func (l *lexer) tilde(buf []byte) ([]byte, bool) {
	var name []byte
	for {
		c := l.read()
		switch c {
		case eof, 0, '/', ' ', '\t', '\n', '"', '\'':
			l.unread(c)
			home, ok := l.host.home(string(name))
			return append(buf, home...), ok
		}
		if len(name) == maxName-1 {
			l.fail("user name is too long")
			return buf, false
		}
		name = append(name, byte(c))
	}
}

// isAssignment reports whether a word starts with a name and an equals sign.
func isAssignment(s string) bool {
	for i := range len(s) {
		if i > 0 && s[i] == '=' {
			return true
		}
		if !isNameByte(int(s[i]), i == 0) {
			return false
		}
	}
	return false
}

// isNameByte reports whether the name of a variable can have c, or can start
// with it.
func isNameByte(c int, first bool) bool {
	return c == '_' || isAlpha(c) || !first && c >= '0' && c <= '9'
}

func isAlpha(c int) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func isOctal(c int) bool {
	return c >= '0' && c <= '7'
}

func isHex(c int) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

// cString returns b up to its first NUL, where a text of C ends.
func cString(b []byte) string {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		b = b[:i]
	}
	return string(b)
}
