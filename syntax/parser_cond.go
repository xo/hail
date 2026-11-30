package syntax

// This file ports the errors of cond_term and cond_error of parse.y of bash
// 5.3. When the rule of [[ ]] fails, condChecker reads the tokens of the
// command again as the small parser of bash reads them, and finds the
// message that bash gives. brush-parser reports such an error as an
// ErrParsingNear, and the port departs from it here.

import (
	"slices"
	"strings"
)

// ErrCondSyntax is a syntax error in an extended test command, [[ ]].
type ErrCondSyntax struct {
	// Message is the message of the parser of [[ ]], such as "unexpected
	// token `&' in conditional command". It is "" when bash prints none,
	// as in [[ ]].
	Message string
	// MessageLine is the line that the message names.
	MessageLine int
	// Near is the token that bash names after "syntax error near", and
	// NearPosition is where it starts.
	Near         string
	NearPosition Position
	// AtEnd is true when the input ends inside the command. The message
	// then comes before the error of the end of the file.
	AtEnd bool
	// Brush is the error that brush-parser gives for the same input.
	Brush ParseError
}

// Error returns the text of the error that brush-parser gives, so that the
// errors of the two parsers read the same. The fields hold the message of
// bash.
func (e ErrCondSyntax) Error() string {
	if e.Brush != nil {
		return e.Brush.Error()
	}
	if e.Message != "" {
		return e.Message
	}
	return "syntax error near `" + e.Near + "'"
}

func (ErrCondSyntax) parseError() {}

// CondErrorAtEnd returns the error of the extended test command that the
// end of text cuts short, as bash reports it before the error of the end of
// the file. ok is false when text holds no such command.
func CondErrorAtEnd(text string, options ParserOptions) (ErrCondSyntax, bool) {
	options.Aliases = nil
	p := NewParser(strings.NewReader(text), options)
	tokens, err := p.tokenize()
	if err != nil {
		return ErrCondSyntax{}, false
	}
	tp := newTokenParser(tokens, options)
	tp.text = p.text
	tp.program(0)
	if tp.condErr == nil || !tp.condErr.AtEnd {
		return ErrCondSyntax{}, false
	}
	return *tp.condErr, true
}

// condChecker reads the tokens of an extended test command as cond_term of
// bash does.
type condChecker struct {
	tokens []Token
	// open is the token "[[".
	open Token
	// pos is the index of the next token, and cur the index of the token
	// that bash calls cond_token, or len(tokens) at the end of the input.
	pos, cur int
	err      *ErrCondSyntax
}

// checkCond keeps the error of the extended test command whose "[[" is
// the token open, with the tokens after it from the index first.
func (p *tokenParser) checkCond(open Token, first int) {
	if p.condErr != nil {
		return
	}
	c := &condChecker{tokens: p.tokens, open: open, pos: first}
	c.expr()
	if c.err == nil && !c.isEnd(c.cur) {
		// cond_error.
		if c.cur >= len(c.tokens) {
			c.fail("unexpected EOF while looking for `]]'", c.open.Location().Start.Line)
		} else {
			c.fail("syntax error in conditional expression: unexpected token `"+c.text(c.cur)+"'", c.open.Location().Start.Line)
		}
	}
	p.condErr = c.err
}

// read reads the next token, and returns its index.
func (c *condChecker) read() int {
	c.cur = c.pos
	if c.pos < len(c.tokens) {
		c.pos++
	}
	return c.cur
}

// skipNewlines reads tokens until one is not a new line, as
// cond_skip_newlines does.
func (c *condChecker) skipNewlines() int {
	for c.op(c.read()) == "\n" {
	}
	return c.cur
}

// op returns the text of the operator at index i, or "".
func (c *condChecker) op(i int) string {
	if i < len(c.tokens) {
		if o, ok := c.tokens[i].(OperatorToken); ok {
			return o.Text
		}
	}
	return ""
}

// word returns the text of the word at index i. ok is false for an
// operator, for "]]" and at the end.
func (c *condChecker) word(i int) (string, bool) {
	if i < len(c.tokens) {
		if w, ok := c.tokens[i].(WordToken); ok && w.Text != "]]" {
			return w.Text, true
		}
	}
	return "", false
}

// isEnd reports whether the token at index i is "]]".
func (c *condChecker) isEnd(i int) bool {
	if i < len(c.tokens) {
		w, ok := c.tokens[i].(WordToken)
		return ok && w.Text == "]]"
	}
	return false
}

// text returns the text that bash gives for the token at index i.
func (c *condChecker) text(i int) string {
	switch {
	case i >= len(c.tokens):
		return "EOF"
	case c.op(i) == "\n":
		return "newline"
	}
	return c.tokens[i].Str()
}

// line returns the line of the token at index i, or of the last token at
// the end.
func (c *condChecker) line(i int) int {
	if i >= len(c.tokens) {
		i = len(c.tokens) - 1
	}
	return c.tokens[i].Location().Start.Line
}

// fail keeps the error msg of the line line, at the current token. bash
// then names the token where its parser stopped, or the word before a new
// line.
func (c *condChecker) fail(msg string, line int) {
	if c.err != nil {
		return
	}
	e := &ErrCondSyntax{Message: msg, MessageLine: line}
	switch i := c.cur; {
	case i >= len(c.tokens):
		e.AtEnd = true
	case c.op(i) == "\n" && i > 0:
		e.Near, e.NearPosition = c.tokens[i-1].Str(), c.tokens[i-1].Location().Start
	default:
		e.Near, e.NearPosition = c.tokens[i].Str(), c.tokens[i].Location().Start
	}
	c.err = e
}

// expr ports cond_expr and cond_or.
func (c *condChecker) expr() {
	c.and()
	if c.err == nil && c.op(c.cur) == "||" {
		c.expr()
	}
}

// and ports cond_and.
func (c *condChecker) and() {
	c.term()
	if c.err == nil && c.op(c.cur) == "&&" {
		c.and()
	}
}

// condUnaryOps holds the unary operators of [[ ]], as test_unop does.
const condUnaryOps = "abcdefghknoprstuvwxzGLNORS"

// condBinaryOps holds the binary operators of [[ ]], as test_binop does,
// and =~.
var condBinaryOps = []string{"=", "==", "!=", "=~", "-nt", "-ot", "-ef", "-eq", "-ne", "-lt", "-le", "-gt", "-ge"}

// term ports cond_term.
func (c *condChecker) term() {
	tok := c.skipNewlines()
	w, isWord := c.word(tok)
	switch {
	case c.isEnd(tok):
		c.fail("", 0)
	case c.op(tok) == "(":
		line := c.line(tok)
		c.expr()
		if c.err != nil {
			return
		}
		if c.op(c.cur) != ")" {
			c.fail("unexpected token `"+c.text(c.cur)+"', expected `)'", line)
			return
		}
		c.skipNewlines()
	case isWord && w == "!":
		c.term()
	case isWord && len(w) == 2 && w[0] == '-' && strings.IndexByte(condUnaryOps, w[1]) >= 0:
		tok = c.read()
		if _, ok := c.word(tok); !ok {
			c.fail("unexpected argument `"+c.text(tok)+"' to conditional unary operator", c.line(tok))
			return
		}
		c.skipNewlines()
	case isWord:
		tok = c.read()
		op, opWord := c.word(tok)
		switch {
		case opWord && slices.Contains(condBinaryOps, op), c.op(tok) == "<", c.op(tok) == ">":
		case c.isEnd(tok), c.op(tok) == "&&", c.op(tok) == "||", c.op(tok) == ")":
			return
		default:
			c.fail("unexpected token `"+c.text(tok)+"', conditional binary operator expected", c.line(tok))
			return
		}
		tok = c.read()
		if _, ok := c.word(tok); !ok {
			switch o := c.op(tok); {
			case op == "=~" && strings.HasPrefix(o, "|"):
				// A "|" is a character of the word of a regular
				// expression, as in [[ a =~ || b ]].
				c.skipNewlines()
				return
			case op == "=~" && o != "" && o != "\n":
				// bash reads the regular expression as an empty word,
				// and stops at the operator after it, as in
				// [[ a =~ ; ]].
				return
			}
			c.fail("unexpected argument `"+c.text(tok)+"' to conditional binary operator", c.line(tok))
			return
		}
		c.skipNewlines()
	default:
		c.fail("unexpected token `"+c.text(tok)+"' in conditional command", c.line(tok))
	}
}
