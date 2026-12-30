package parallel

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// This file and expr.go read the expressions of {= =}, --rpl and --filter,
// and the numbers of options such as -j and --block. The expressions are Perl.
// hail reads the part of Perl that these expressions use most, and gives the
// rest to its guest perl (perl.go).

// errNotSimple is the error of an expression that needs perl.
var errNotSimple = errors.New("the expression needs perl")

// tokenKind is the kind of a token.
type tokenKind byte

// The kinds of tokens.
const (
	tokEnd tokenKind = iota
	tokNumber
	tokString
	tokVar
	tokWord
	tokOp
	tokMatch
	tokSubst
	tokTrans
)

// token is a token of an expression.
type token struct {
	kind tokenKind
	// text is the operator, the word, the name of the variable, or the text
	// of the string. For a match, it is the regular expression.
	text string
	num  float64
	// with is the second part of s/// and tr///, and flags holds their
	// letters.
	with, flags string
	// raw is true for a string that takes no variables.
	raw bool
}

// lexer splits an expression into tokens.
type lexer struct {
	s string
	// units says that a number can end with a unit such as K, and percent
	// that % after a number is a percentage.
	units bool
	// value is true after a token that ends a value, so that "/" divides
	// and does not start a match.
	value bool
	toks  []token
}

// operators holds the operators, with the longer ones first.
const operators = "<=> **= ||= //= &&= ** ++ -- += -= *= /= .= %= == != <= >= =~ !~ && || // -> + - * / % . < > = ? : , ; ( ) [ ] !"

// lex returns the tokens of s.
func lex(s string, units bool) ([]token, error) {
	l := &lexer{s: s, units: units}
	for {
		l.s = strings.TrimLeft(l.s, " \t\r\n")
		if l.s == "" {
			return append(l.toks, token{}), nil
		}
		if err := l.next(); err != nil {
			return nil, err
		}
		if len(l.toks) > maxTokens {
			return nil, errNotSimple
		}
	}
}

// maxTokens is the most tokens of an expression.
const maxTokens = 10000

// add adds the token t. value says whether t ends a value.
func (l *lexer) add(t token, value bool) {
	l.toks, l.value = append(l.toks, t), value
}

// next reads one token.
func (l *lexer) next() error {
	c := l.s[0]
	switch {
	case digit(c), c == '.' && len(l.s) > 1 && digit(l.s[1]) && !l.value:
		return l.number()
	case letter(c):
		return l.word()
	case c == '$':
		return l.variable()
	case c == '"' || c == '\'':
		text, rest, err := delimited(l.s[1:], c)
		if err != nil {
			return err
		}
		l.s = rest
		if c == '\'' {
			text = strings.NewReplacer(`\\`, `\`, `\'`, `'`).Replace(text)
		}
		l.add(token{kind: tokString, text: text, raw: c == '\''}, true)
		return nil
	case c == '/' && !l.value && !l.units:
		l.s = l.s[1:]
		return l.match('/')
	}
	for op := range strings.FieldsSeq(operators) {
		if strings.HasPrefix(l.s, op) {
			l.s = l.s[len(op):]
			l.add(token{kind: tokOp, text: op}, op == ")" || op == "]" || (op == "++" || op == "--") && l.value)
			return nil
		}
	}
	return fmt.Errorf("the character %q: %w", c, errNotSimple)
}

// digit reports whether c is a digit.
func digit(c byte) bool {
	return c >= '0' && c <= '9'
}

// letter reports whether c starts a word.
func letter(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_'
}

// number reads a number, with its unit.
func (l *lexer) number() error {
	n := 0
	for n < len(l.s) && (digit(l.s[n]) || l.s[n] == '.' && !strings.HasPrefix(l.s[n:], "..")) {
		n++
	}
	if n < len(l.s) && (l.s[n] == 'e' || l.s[n] == 'E') {
		m := n + 1
		if m < len(l.s) && (l.s[m] == '+' || l.s[m] == '-') {
			m++
		}
		if m < len(l.s) && digit(l.s[m]) {
			for m < len(l.s) && digit(l.s[m]) {
				m++
			}
			n = m
		}
	}
	if n > 1 && l.s[0] == '0' && (digit(l.s[1]) || n < len(l.s) && (l.s[n] == 'x' || l.s[n] == 'b')) && !l.units {
		return errNotSimple // an octal, a hexadecimal or a binary number
	}
	f, err := strconv.ParseFloat(l.s[:n], 64)
	if err != nil {
		return fmt.Errorf("the number %q: %w", l.s[:n], errNotSimple)
	}
	l.s = l.s[n:]
	if l.units && l.s != "" {
		if i := strings.IndexByte("KMGTPkmgtp", l.s[0]); i >= 0 {
			base := 1024.0
			if i >= 5 {
				base = 1000
			}
			for range i%5 + 1 {
				f *= base
			}
			l.s = l.s[1:]
		}
	}
	l.add(token{kind: tokNumber, num: f}, true)
	return nil
}

// word reads a word, or an operator such as s///.
func (l *lexer) word() error {
	n := 1
	for n < len(l.s) && (letter(l.s[n]) || digit(l.s[n])) {
		n++
	}
	w := l.s[:n]
	rest := strings.TrimLeft(l.s[n:], " \t")
	if !l.units && !l.value && rest != "" && !strings.HasPrefix(rest, "=>") && strings.IndexByte(",;)", rest[0]) < 0 {
		direct := len(rest) == len(l.s)-n // no blank before the delimiter
		quotes := direct || strings.IndexByte("/{", rest[0]) >= 0
		switch w {
		case "s", "tr", "y":
			if quotes {
				l.s = rest
				return l.subst(w != "s")
			}
		case "m":
			if quotes {
				l.s = rest[1:]
				return l.match(rest[0])
			}
		case "q", "qq":
			if quotes {
				text, rest, err := delimited(rest[1:], rest[0])
				if err != nil {
					return err
				}
				l.s = rest
				l.add(token{kind: tokString, text: text, raw: w == "q"}, true)
				return nil
			}
		case "qr", "qw", "qx":
			return errNotSimple
		}
	}
	l.s = l.s[n:]
	switch w {
	case "eq", "ne", "lt", "gt", "le", "ge", "cmp", "and", "or", "not", "x":
		if w != "x" || l.value {
			l.add(token{kind: tokOp, text: w}, false)
			return nil
		}
	}
	l.add(token{kind: tokWord, text: w}, true)
	return nil
}

// variable reads the name of a variable.
func (l *lexer) variable() error {
	s := l.s[1:]
	n := 0
	for n < len(s) && (letter(s[n]) || digit(s[n]) && (n > 0 && letter(s[0]) || digit(s[0]))) {
		n++
	}
	if n == 0 && s != "" && s[0] == '&' {
		n = 1
	}
	if n == 0 || strings.HasPrefix(s[n:], "::") || strings.HasPrefix(s[n:], "{") {
		return errNotSimple
	}
	l.s = s[n:]
	l.add(token{kind: tokVar, text: s[:n]}, true)
	return nil
}

// match reads the rest of m// after its first delimiter c.
func (l *lexer) match(c byte) error {
	re, rest, err := delimited(l.s, c)
	if err != nil {
		return err
	}
	l.s = rest
	l.add(token{kind: tokMatch, text: undelimit(re, c), flags: l.letters()}, true)
	return nil
}

// subst reads the rest of s/// or, with trans, of tr///.
func (l *lexer) subst(trans bool) error {
	c := l.s[0]
	from, rest, err := delimited(l.s[1:], c)
	if err != nil {
		return err
	}
	end := c
	if closing(c) != c {
		rest = strings.TrimLeft(rest, " \t\r\n")
		if rest == "" {
			return errNotSimple
		}
		end, rest = rest[0], rest[1:]
	}
	to, rest, err := delimited(rest, end)
	if err != nil {
		return err
	}
	l.s = rest
	t := token{kind: tokSubst, text: undelimit(from, c), with: undelimit(to, end), flags: l.letters(), raw: c == '\''}
	if trans {
		t.kind = tokTrans
	}
	l.add(t, true)
	return nil
}

// letters reads the letters after a match.
func (l *lexer) letters() string {
	n := 0
	for n < len(l.s) && letter(l.s[n]) {
		n++
	}
	f := l.s[:n]
	l.s = l.s[n:]
	return f
}

// closing returns the delimiter that ends a text that starts with c.
func closing(c byte) byte {
	switch c {
	case '(':
		return ')'
	case '[':
		return ']'
	case '{':
		return '}'
	case '<':
		return '>'
	}
	return c
}

// delimited returns the text of s before the delimiter that closes open, and
// what follows it. A backslash takes the next byte with it.
func delimited(s string, open byte) (text, rest string, err error) {
	end := closing(open)
	depth := 0
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == '\\':
			i++
		case s[i] == end && depth == 0:
			return s[:i], s[i+1:], nil
		case s[i] == end:
			depth--
		case s[i] == open:
			depth++
		}
	}
	return "", "", fmt.Errorf("a text without its end %q: %w", end, errNotSimple)
}

// undelimit removes the backslash before each delimiter c in s, unless c
// means something else after a backslash in a regular expression.
func undelimit(s string, c byte) string {
	if strings.IndexByte("|()[]{}.*+?^$<>", c) >= 0 {
		return s
	}
	return strings.ReplaceAll(s, `\`+string(c), string(c))
}
