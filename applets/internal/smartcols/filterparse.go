package smartcols

import (
	"errors"
	"fmt"
	"math/big"
	"strings"

	"github.com/xo/hail/internal/ldouble"
	"github.com/xo/hail/regex"
)

// token is the kind of a token of a filter. The operators from tokAnd on take
// two operands.
type token int

const (
	tokEnd token = iota
	tokInvalid
	tokName
	tokNumber
	tokBadNumber
	tokFloat
	tokString
	tokTrue
	tokFalse
	tokOpen
	tokClose
	tokNot
	tokAnd
	tokOr
	tokEQ
	tokNE
	tokLT
	tokLE
	tokGT
	tokGE
	tokMatch
	tokNoMatch
)

// tokenNames holds the names of the tokens in the messages of the reference.
var tokenNames = [...]string{
	tokEnd: "end of file", tokInvalid: "invalid token", tokName: "HOLDER", tokNumber: "NUMBER", tokBadNumber: "INVALID_NUMBER",
	tokFloat: "FLOAT", tokString: "STRING", tokTrue: "TRUE", tokFalse: "FALSE", tokOpen: "'('", tokClose: "')'", tokNot: "NEG",
	tokAnd: "AND", tokOr: "OR", tokEQ: "EQ", tokNE: "NE", tokLT: "LT", tokLE: "LE", tokGT: "GT", tokGE: "GE", tokMatch: "REG", tokNoMatch: "NREG",
}

// words holds the words that are not the name of a column. Each is in lower
// case or in upper case, and "And" is a name.
var words = map[string]token{
	"true": tokTrue, "false": tokFalse, "not": tokNot, "and": tokAnd, "or": tokOr,
	"eq": tokEQ, "ne": tokNE, "lt": tokLT, "le": tokLE, "gt": tokGT, "ge": tokGE,
}

// signs holds the operators of characters, each before one that starts it.
var signs = [...]struct {
	text string
	tok  token
}{
	{"&&", tokAnd},
	{"||", tokOr},
	{"==", tokEQ},
	{"!=", tokNE},
	{"<=", tokLE},
	{">=", tokGE},
	{"=~", tokMatch},
	{"!~", tokNoMatch},
	{"<", tokLT},
	{">", tokGT},
	{"!", tokNot},
	{"(", tokOpen},
	{")", tokClose},
}

// blanks holds the blanks between two tokens, and at the ends of a value.
const blanks = " \t\n\v\f\r"

// digits holds the digits of a number.
const digits = "0123456789"

// lexer reads the tokens of a filter.
type lexer struct {
	rest string
}

// next returns the next token and its text. The text of a string has no
// quotes.
func (l *lexer) next() (token, string) {
	l.rest = strings.TrimLeft(l.rest, blanks)
	if l.rest == "" {
		return tokEnd, ""
	}
	switch c := l.rest[0]; {
	case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z':
		name := l.take(len(l.rest) - len(strings.TrimLeftFunc(l.rest, isNameRune)))
		if tok, ok := words[strings.ToLower(name)]; ok && (name == strings.ToLower(name) || name == strings.ToUpper(name)) {
			return tok, name
		}
		return tokName, name
	case c >= '0' && c <= '9':
		return l.number()
	case c == '"' || c == '\'':
		if i := strings.IndexAny(l.rest[1:], string(c)+"\n"); i >= 0 && l.rest[1+i] == c {
			s := l.take(i + 2)
			return tokString, s[1 : i+1]
		}
	}
	for _, s := range &signs {
		if strings.HasPrefix(l.rest, s.text) {
			return s.tok, l.take(len(s.text))
		}
	}
	return tokInvalid, l.take(1)
}

// take returns the next n bytes and steps over them.
func (l *lexer) take(n int) string {
	s := l.rest[:n]
	l.rest = l.rest[n:]
	return s
}

// number reads a number that starts at the next byte.
func (l *lexer) number() (token, string) {
	n := len(l.rest) - len(strings.TrimLeft(l.rest, digits))
	after := l.rest[n:]
	if frac := strings.TrimPrefix(after, "."); frac != after {
		if k := len(frac) - len(strings.TrimLeft(frac, digits)); k > 0 {
			return tokFloat, l.take(n + 1 + k)
		}
	}
	if after == "" || strings.IndexByte(units, after[0]) < 0 {
		return tokNumber, l.take(n)
	}
	n++
	if strings.HasPrefix(after[1:], "iB") {
		n += 2
	}
	s := l.take(n)
	if _, ok := size(s); !ok {
		return tokBadNumber, s
	}
	return tokNumber, s
}

// isNameRune reports whether r can be in the name of a column.
func isNameRune(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("_.%:/-", r)
}

// units holds the units of a size, from 1024 bytes on.
const units = "KMGTPEZY"

// size returns the value of the number s, which can have a unit. It returns
// false for a size past 64 bits. A number without a unit stops at the largest
// one, as in the reference.
func size(s string) (uint64, bool) {
	number := s[:len(s)-len(strings.TrimLeft(s, digits))]
	v, _ := new(big.Int).SetString(number, 10)
	if len(number) == len(s) {
		if !v.IsUint64() {
			return 1<<64 - 1, true
		}
		return v.Uint64(), true
	}
	v.Lsh(v, uint(10*(1+strings.IndexByte(units, s[len(number)]))))
	return v.Uint64(), v.IsUint64()
}

// maxStack is the size of the stack of the parser of the reference. Each open
// parenthesis, each operator and each operand on it counts, and one more for
// its start.
const maxStack = 10000

// open is an operator that waits for its right operand, or an open
// parenthesis.
type open struct {
	tok  token
	left *node
}

// size returns the places of o on the stack.
func (o *open) size() int {
	if o.left != nil {
		return 2
	}
	return 1
}

// parser reads a filter. The operators && and || have one rank, and so have
// the comparisons, which bind tighter. Operators of one rank bind from the
// left.
type parser struct {
	lexer
	f     *Filter
	stack []open
	// used counts the places on the stack, and parens the open parentheses.
	used, parens int
	utf8         bool
}

// ParseFilter reads the filter text, which follows scols-filter(5). An empty
// text is a filter that takes every row. isUTF8 says that the locale is of
// UTF-8.
func ParseFilter(text string, isUTF8 bool) (*Filter, error) {
	f := &Filter{}
	if text == "" {
		return f, nil
	}
	p := &parser{lexer: lexer{rest: text}, f: f, used: 1, utf8: isUTF8}
	var err error
	if f.root, err = p.parse(); err != nil {
		return nil, fmt.Errorf(`failed to parse "%s": %w`, text, err)
	}
	return f, nil
}

// parse reads the whole expression.
func (p *parser) parse() (*node, error) {
	for {
		n, err := p.operand()
		if err != nil {
			return nil, err
		}
		for closed := true; closed; {
			if n, err = p.reduce(n, tokEQ); err != nil {
				return nil, err
			}
			tok, _ := p.next()
			switch {
			case tok == tokEnd && p.parens == 0:
				return p.reduce(n, tokAnd)
			case tok == tokClose && p.parens > 0:
				if n, err = p.reduce(n, tokAnd); err != nil {
					return nil, err
				}
				p.pop()
				p.parens--
				continue
			case tok < tokAnd:
				return nil, p.unexpected(tok, p.parens == 0)
			case tok < tokEQ:
				if n, err = p.reduce(n, tokAnd); err != nil {
					return nil, err
				}
			}
			if err := p.push(open{tok: tok, left: n}); err != nil {
				return nil, err
			}
			closed = false
		}
	}
}

// unexpected returns the error for the token tok. whole says that the
// expression before it can end there.
func (p *parser) unexpected(tok token, whole bool) error {
	msg := "syntax error, unexpected " + tokenNames[tok]
	if whole {
		msg += ", expecting end of file"
	}
	return errors.New(msg)
}

// push puts o on the stack.
func (p *parser) push(o open) error {
	p.stack = append(p.stack, o)
	p.used += o.size()
	return p.room(0)
}

// room returns an error when the stack has no place for n more parts.
func (p *parser) room(n int) error {
	if p.used+n >= maxStack {
		return errors.New("memory exhausted")
	}
	return nil
}

// pop takes the last part off the stack.
func (p *parser) pop() open {
	o := p.stack[len(p.stack)-1]
	p.stack = p.stack[:len(p.stack)-1]
	p.used -= o.size()
	return o
}

// operand reads the parentheses and the operators before a value, and the
// value.
func (p *parser) operand() (*node, error) {
	for {
		tok, text := p.next()
		n := &node{tok: tok}
		switch tok {
		case tokOpen, tokNot:
			if tok == tokOpen {
				p.parens++
			}
			if err := p.push(open{tok: tok}); err != nil {
				return nil, err
			}
			continue
		case tokName:
			n.column = len(p.f.names)
			p.f.names = append(p.f.names, text)
		case tokNumber:
			n.value.kind = Number
			n.value.n, _ = size(text)
		case tokBadNumber:
			return nil, fmt.Errorf(`"%s" token error: %s`, text, errRangeText)
		case tokFloat:
			v, err := ldouble.Parse(text)
			if err != nil {
				v = ldouble.New().SetInf(false)
			}
			n.value.kind, n.value.f = Float, v
		case tokString:
			n.value.s = strings.Trim(text, blanks)
		case tokTrue, tokFalse:
			n.value.kind, n.value.b = Bool, tok == tokTrue
		default:
			return nil, p.unexpected(tok, false)
		}
		return n, p.room(1)
	}
}

// errRangeText is the text of the error of a size that is too large, on
// every system.
const errRangeText = "Numerical result out of range"

// reduce gives n as the right operand to the operators at the end of the
// stack, as long as they are of the rank of the operator rank or bind
// tighter. For !, which has one operand, n is the left one.
func (p *parser) reduce(n *node, rank token) (*node, error) {
	for len(p.stack) > 0 {
		o := p.stack[len(p.stack)-1]
		if o.tok == tokOpen || o.tok != tokNot && o.tok < rank {
			break
		}
		p.pop()
		if o.tok == tokNot {
			n = &node{tok: tokNot, left: n}
			continue
		}
		up := &node{tok: o.tok, left: o.left, right: n}
		if o.tok == tokMatch || o.tok == tokNoMatch {
			if n.tok != tokString {
				return nil, fmt.Errorf("the right side of %s must be a string", map[token]string{tokMatch: "=~", tokNoMatch: "!~"}[o.tok])
			}
			flags := regex.Extended
			if p.utf8 {
				flags |= regex.UTF8
			}
			var err error
			if up.re, err = regex.Compile(n.value.s, flags); err != nil {
				return nil, err
			}
		}
		n = up
	}
	return n, nil
}
