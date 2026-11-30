package arith

// This file ports src/arithmetic.rs of brush-parser and src/arithmetic.rs
// of brush-core: the reading and the evaluation of an expression, with the
// order of the operators and the messages of bash 5.3.

import "strings"

// MaxDepth is the deepest that the value of a variable is evaluated as an
// expression inside another one, as in bash. Deeper, the evaluation fails,
// as for a=b b=a.
const MaxDepth = 1024

// Env gives an evaluation the variables of the shell.
type Env interface {
	// Var returns the value of the variable name, or of the element 0 of
	// an array. A variable that is not set gives "", unless set -u asks
	// for an error.
	Var(name string) (string, error)
	// IsAssoc reports whether name is an associative array. Its index is
	// a key, and is not evaluated.
	IsAssoc(name string) bool
	// Element returns the element of the array name at key: the decimal
	// index of an indexed array, which can be negative, or the key of an
	// associative array.
	Element(name, key string) (string, error)
	// SetVar sets the variable name to value.
	SetVar(name string, value int64) error
	// SetElement sets the element of the array name at key to value.
	SetElement(name, key string, value int64) error
}

// IndexExpander is an [Env] that expands the index of an element of an
// indexed array before the evaluation reads it, as bash expands a["1"] to
// a[1] when shopt assoc_expand_once is off.
type IndexExpander interface {
	// ExpandIndex returns the index text after its expansion.
	ExpandIndex(index string) (string, error)
}

// KeyExpander is an [Env] that expands the key of an element of an
// associative array before the evaluation reads it, as bash does.
type KeyExpander interface {
	// ExpandKey returns the key text after its expansion.
	ExpandKey(key string) (string, error)
}

// Warner is an [Env] that reports a problem that does not stop the
// evaluation, such as the empty index of a[]. bash prints such a message
// and goes on.
type Warner interface {
	// Warn reports msg. With command, the shell prints the name of the
	// command that evaluates the expression before msg, as in "((: ".
	Warn(msg string, command bool)
}

// Error is an error of an expression, as bash prints it after the name of
// the command, such as "1/0: division by 0 (error token is "0")".
type Error struct {
	// Expr is the text of the expression, without its leading blanks.
	Expr string
	// Msg is the message, such as "division by 0".
	Msg string
	// Token is the text from the token where the evaluation stopped.
	Token string
	// NoToken leaves out the part that names the token.
	NoToken bool
}

// Error returns the message of bash.
func (e *Error) Error() string {
	if e.NoToken {
		return e.Expr + ": " + e.Msg
	}
	return e.Expr + ": " + e.Msg + ` (error token is "` + e.Token + `")`
}

// IndexError is an error in the index of an element of an indexed array,
// as in a[1+]. bash reports it as an error of expansion, without the name
// of the command that evaluates the expression.
type IndexError struct {
	// Err is the error of the index.
	Err error
}

// Error returns the message of the error of the index.
func (e *IndexError) Error() string {
	return e.Err.Error()
}

// Unwrap returns the error of the index.
func (e *IndexError) Unwrap() error {
	return e.Err
}

// Eval evaluates the expression expr. An expression with only blanks is
// 0.
func Eval(env Env, expr string) (int64, error) {
	return eval(env, expr, 0)
}

// eval evaluates expr at the depth of recursion depth.
func eval(env Env, expr string, depth int) (int64, error) {
	e := &evaluator{env: env, expr: expr, depth: depth, lasttp: -1}
	if err := e.next(); err != nil {
		return 0, err
	}
	if e.tok == tokEOF {
		return 0, nil
	}
	v, err := e.comma()
	if err != nil {
		return 0, err
	}
	if e.tok != tokEOF {
		if e.tok == tokOther {
			return 0, e.fail("arithmetic syntax error: invalid arithmetic operator")
		}
		return 0, e.fail("arithmetic syntax error in expression")
	}
	return v, nil
}

// token is a kind of token of an expression.
type token int

// The kinds of token.
const (
	tokEOF token = iota
	tokNum
	tokName
	tokLParen
	tokRParen
	tokComma
	tokQuestion
	tokColon
	tokAssign
	tokOpAssign
	tokPreInc
	tokPreDec
	tokPostInc
	tokPostDec
	tokPlus
	tokMinus
	tokMul
	tokDiv
	tokMod
	tokPow
	tokShl
	tokShr
	tokLt
	tokGt
	tokLe
	tokGe
	tokEq
	tokNe
	tokBitAnd
	tokBitOr
	tokBitXor
	tokAnd
	tokOr
	tokNot
	tokBitNot
	// tokOther is a character that is no token of an expression.
	tokOther
)

// lvalue is a variable, or an element of an array, that an assignment can
// change.
type lvalue struct {
	name string
	// sub is the text of the index, when hasSub is true.
	sub    string
	hasSub bool
	// key is the value of the index of an indexed array, when keyed is
	// true.
	key   string
	keyed bool
}

// evaluator reads and evaluates one expression.
type evaluator struct {
	env   Env
	expr  string
	depth int
	// pos is the offset of the next byte to read.
	pos int
	// tok is the current token. It starts at tp. lasttp is the start of
	// the last token that was not the end of the expression, which bash
	// names in its messages.
	tok        token
	tp, lasttp int
	// num is the value of a tokNum. name is the variable of a tokName.
	// op is the operator of a tokOpAssign.
	num  int64
	name lvalue
	op   token
	// noeval counts the parts that are read and not evaluated, such as
	// the right side of 0 && x.
	noeval int
	// lval is the variable that the last operand named, when no operator
	// has applied to it since. Only it can take an assignment.
	lval *lvalue
}

// fail returns an error at the current token.
func (e *evaluator) fail(msg string) *Error {
	tok := ""
	if e.lasttp >= 0 {
		tok = e.expr[e.lasttp:]
	}
	return &Error{Expr: trimBlanks(e.expr), Msg: msg, Token: tok}
}

// trimBlanks returns s without its leading spaces and tabs.
func trimBlanks(s string) string {
	return strings.TrimLeft(s, " \t")
}

// isSpace reports whether c separates tokens.
func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r'
}

// isNameStart reports whether c can start the name of a variable.
func isNameStart(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// isNameChar reports whether c can be in the name of a variable.
func isNameChar(c byte) bool {
	return isNameStart(c) || c >= '0' && c <= '9'
}

// next reads the next token. The kind of the token before it decides
// between x++ and ++x, as in bash.
func (e *evaluator) next() error {
	s := e.expr
	for e.pos < len(s) && isSpace(s[e.pos]) {
		e.pos++
	}
	e.tp = e.pos
	if e.pos >= len(s) {
		e.tok = tokEOF
		return nil
	}
	e.lasttp = e.pos
	prev := e.tok
	c := s[e.pos]
	switch {
	case isNameStart(c):
		return e.readName()
	case c >= '0' && c <= '9':
		return e.readNumber()
	}
	e.pos++
	var c1 byte
	if e.pos < len(s) {
		c1 = s[e.pos]
	}
	two := func(t token) {
		e.pos++
		e.tok = t
	}
	switch {
	case c == '=' && c1 == '=':
		two(tokEq)
	case c == '!' && c1 == '=':
		two(tokNe)
	case c == '<' && c1 == '<':
		e.pos++
		if e.pos < len(s) && s[e.pos] == '=' {
			e.pos++
			e.tok, e.op = tokOpAssign, tokShl
		} else {
			e.tok = tokShl
		}
	case c == '>' && c1 == '>':
		e.pos++
		if e.pos < len(s) && s[e.pos] == '=' {
			e.pos++
			e.tok, e.op = tokOpAssign, tokShr
		} else {
			e.tok = tokShr
		}
	case c == '<' && c1 == '=':
		two(tokLe)
	case c == '>' && c1 == '=':
		two(tokGe)
	case c == '&' && c1 == '&':
		two(tokAnd)
	case c == '|' && c1 == '|':
		two(tokOr)
	case c == '*' && c1 == '*':
		two(tokPow)
	case c1 == '=' && strings.IndexByte("*/%+-&^|", c) >= 0:
		e.pos++
		e.tok, e.op = tokOpAssign, single(c)
	case (c == '+' || c == '-') && c1 == c && prev == tokName:
		e.pos++
		e.tok = tokPostInc
		if c == '-' {
			e.tok = tokPostDec
		}
	case (c == '+' || c == '-') && c1 == c:
		// ++ or -- before a name increments it. Before anything else, it
		// is two signs.
		j := e.pos + 1
		for j < len(s) && isSpace(s[j]) {
			j++
		}
		if j < len(s) && isNameStart(s[j]) {
			e.pos++
			e.tok = tokPreInc
			if c == '-' {
				e.tok = tokPreDec
			}
		} else {
			e.tok = single(c)
		}
	default:
		e.tok = single(c)
		if e.tok == tokOther {
			// As readtok of bash, fail at once, before the evaluation
			// goes on: in a = 5 $, the assignment does not happen.
			switch prev {
			case tokNum, tokName, tokPostInc, tokPostDec:
				return e.fail("arithmetic syntax error: invalid arithmetic operator")
			}
			return e.fail("arithmetic syntax error: operand expected")
		}
	}
	return nil
}

// single returns the token of the one character c.
func single(c byte) token {
	switch c {
	case '(':
		return tokLParen
	case ')':
		return tokRParen
	case ',':
		return tokComma
	case '?':
		return tokQuestion
	case ':':
		return tokColon
	case '=':
		return tokAssign
	case '+':
		return tokPlus
	case '-':
		return tokMinus
	case '*':
		return tokMul
	case '/':
		return tokDiv
	case '%':
		return tokMod
	case '<':
		return tokLt
	case '>':
		return tokGt
	case '&':
		return tokBitAnd
	case '|':
		return tokBitOr
	case '^':
		return tokBitXor
	case '!':
		return tokNot
	case '~':
		return tokBitNot
	}
	return tokOther
}

// readName reads the name of a variable, with its index in brackets.
func (e *evaluator) readName() error {
	s := e.expr
	start := e.pos
	for e.pos < len(s) && isNameChar(s[e.pos]) {
		e.pos++
	}
	e.name = lvalue{name: s[start:e.pos]}
	if e.pos < len(s) && s[e.pos] == '[' {
		end := closeBracket(s, e.pos)
		if end < 0 {
			return e.fail("bad array subscript")
		}
		e.name.sub, e.name.hasSub = s[e.pos+1:end], true
		e.pos = end + 1
	}
	e.tok = tokName
	return nil
}

// closeBracket returns the offset of the "]" that closes the "[" at open in
// s, or -1.
func closeBracket(s string, open int) int {
	depth := 0
	for i := open; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// readNumber reads a number, in the base that its form gives.
func (e *evaluator) readNumber() error {
	s := e.expr
	start := e.pos
	for e.pos < len(s) && (isNameChar(s[e.pos]) || s[e.pos] == '#' || s[e.pos] == '@') {
		e.pos++
	}
	v, msg := parseNumber(s[start:e.pos])
	if msg != "" {
		return &Error{Expr: trimBlanks(s[:e.pos]), Msg: msg, Token: s[start:e.pos]}
	}
	e.tok, e.num = tokNum, v
	return nil
}

// parseNumber parses the text of a number, as strlong in expr.c of bash
// does. A leading 0 or 0x sets the base, and so does base# with a base from
// 2 to 64, but not both. It returns the message of bash when the text is
// not a valid number.
func parseNumber(text string) (int64, string) {
	s := text
	base := int64(10)
	foundBase := false
	if len(s) > 0 && s[0] == '0' {
		s = s[1:]
		switch {
		case s == "":
			return 0, ""
		case s[0] == 'x' || s[0] == 'X':
			base, s = 16, s[1:]
		default:
			base = 8
		}
		foundBase = true
	}
	var v int64
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '#' {
			switch {
			case foundBase:
				return 0, "invalid number"
			case v < 2 || v > 64:
				return 0, "invalid arithmetic base"
			case i+1 == len(s) || !isNameChar(s[i+1]) && s[i+1] != '@':
				return 0, "invalid integer constant"
			}
			base, v, foundBase = v, 0, true
			continue
		}
		d := digitValue(c, base)
		if d < 0 || d >= base {
			return 0, "value too great for base"
		}
		v = v*base + d
	}
	return v, ""
}

// digitValue returns the value of the digit c in base, or -1. Up to base
// 36, a letter in either case is 10 to 35. Above it, a lowercase letter is
// 10 to 35, an uppercase letter 36 to 61, "@" is 62 and "_" is 63.
func digitValue(c byte, base int64) int64 {
	switch {
	case c >= '0' && c <= '9':
		return int64(c - '0')
	case c >= 'a' && c <= 'z':
		return int64(c-'a') + 10
	case c >= 'A' && c <= 'Z':
		if base <= 36 {
			return int64(c-'A') + 10
		}
		return int64(c-'A') + 36
	case c == '@':
		return 62
	case c == '_':
		return 63
	}
	return -1
}
