package interp

// This file follows test.rs of brush-builtins: test and [. The file is
// not named builtin_test.go, because Go reads such a name as a file of
// tests.
//
// brush parses the arguments with syntax.ParseTestCommand, a grammar
// whose errors are not those of bash. hail reads the arguments as test.c
// of bash does instead: the rules of POSIX for one to four arguments, and
// a grammar of -o, -a, ! and parentheses for more, where parentheses that
// hold one to four arguments follow the rules of POSIX again. So each
// error has the text of bash, such as "a: binary operator expected". The
// tests themselves are those of [[ ]], in extendedtest.go.

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/xo/hail/pattern"
	"github.com/xo/hail/syntax"
)

// testError is a syntax error of the arguments of test. It ends test with
// status 2.
type testError struct {
	msg string
}

// Error returns the message.
func (e *testError) Error() string {
	return e.msg
}

// testParser reads the arguments of test, as the parser of test.c does.
// argv[0] is the name of the command, and argc counts the arguments with
// it. For [, argv still holds the "]" at argc, which some errors name.
type testParser struct {
	s    *Shell
	argv []string
	argc int
	pos  int
}

// builtinTest is test and [.
func builtinTest(s *Shell, args []string) (status int, err error) {
	name := args[0]
	argc := len(args)
	if name == "[" {
		argc--
		if args[argc] != "]" {
			s.errorf("[: missing `]'")
			return 2, nil
		}
	}
	if argc < 2 {
		return 1, nil
	}
	p := &testParser{s: s, argv: args, argc: argc, pos: 1}
	defer func() {
		if r := recover(); r != nil {
			te, ok := r.(*testError)
			if !ok {
				panic(r)
			}
			s.errorf("%s: %s", name, te.msg)
			status, err = 2, nil
		}
	}()
	ok := p.posixtest(argc - 1)
	if p.pos != argc {
		if p.pos < argc && strings.HasPrefix(p.argv[p.pos], "-") {
			p.fail("syntax error: `%s' unexpected", p.argv[p.pos])
		}
		p.fail("too many arguments")
	}
	return boolStatus(ok), nil
}

// fail ends test with the error of the format.
func (p *testParser) fail(format string, args ...any) {
	panic(&testError{msg: fmt.Sprintf(format, args...)})
}

// at returns argv[i], and false past the words of the command.
func (p *testParser) at(i int) (string, bool) {
	if i < len(p.argv) {
		return p.argv[i], true
	}
	return "", false
}

// word returns argv[i] within the arguments, or "" past them, as the C
// string that test.c reads there.
func (p *testParser) word(i int) string {
	if i < p.argc {
		return p.argv[i]
	}
	return ""
}

// advance moves to the next argument. With check, the end of the
// arguments is an error.
func (p *testParser) advance(check bool) {
	p.pos++
	if check && p.pos >= p.argc {
		p.fail("argument expected")
	}
}

// isToken reports whether w is the one character c.
func isToken(w string, c byte) bool {
	return len(w) == 1 && w[0] == c
}

// isAndOr reports whether w is -a or -o.
func isAndOr(w string) bool {
	return w == "-a" || w == "-o"
}

// expr reads an expression: terms joined by -o and -a.
func (p *testParser) expr() bool {
	if p.pos >= p.argc {
		p.fail("argument expected")
	}
	return p.or()
}

// or reads terms joined by -o.
func (p *testParser) or() bool {
	value := p.and()
	if p.pos < p.argc && p.argv[p.pos] == "-o" {
		p.advance(false)
		v2 := p.or()
		return value || v2
	}
	return value
}

// and reads terms joined by -a.
func (p *testParser) and() bool {
	value := p.term()
	if p.pos < p.argc && p.argv[p.pos] == "-a" {
		p.advance(false)
		v2 := p.and()
		return value && v2
	}
	return value
}

// term reads a term: negations, an expression in parentheses, a binary
// test, a unary test, or a string.
func (p *testParser) term() bool {
	if p.pos >= p.argc {
		p.fail("argument expected")
	}
	if p.argv[p.pos] == "!" {
		value := false
		for p.pos < p.argc && p.argv[p.pos] == "!" {
			p.advance(true)
			value = !value
		}
		if value {
			return !p.term()
		}
		return p.term()
	}
	if p.argv[p.pos] == "(" {
		p.advance(true)
		// As bash does, look for the ) that closes the (, and read what
		// is between by the rules of POSIX when it is one to four
		// arguments.
		nargs, count := 1, 1
		for ; p.pos+nargs < p.argc; nargs++ {
			switch {
			case isToken(p.argv[p.pos+nargs], ')'):
				count--
			case isToken(p.argv[p.pos+nargs], '('):
				count++
			}
			if count == 0 {
				break
			}
		}
		var value bool
		if p.pos+nargs < p.argc && nargs <= 4 {
			value = p.posixtest(nargs)
		} else {
			value = p.expr()
		}
		w, ok := p.at(p.pos)
		switch {
		case !ok:
			p.fail("`)' expected")
		case w != ")":
			p.fail("`)' expected, found %s", w)
		}
		p.advance(false)
		return value
	}
	switch {
	case p.pos+3 <= p.argc && testBinop(p.argv[p.pos+1]):
		return p.binaryOperator()
	case p.pos+2 <= p.argc && testUnop(p.argv[p.pos]):
		return p.unaryOperator()
	}
	value := p.argv[p.pos] != ""
	p.advance(false)
	return value
}

// binaryOperator reads a binary test at pos.
func (p *testParser) binaryOperator() bool {
	left, w, right := p.argv[p.pos], p.argv[p.pos+1], p.argv[p.pos+2]
	p.pos += 3
	switch w {
	case "=", "==":
		return left == right
	case "!=":
		return left != right
	case "<":
		return left < right
	case ">":
		return left > right
	case "=~", "!~":
		// test matches a pattern of the shell here, with the forms of
		// extglob, as patcomp of bash does.
		mode := p.s.expandConfig().MatchMode() | pattern.ExtGlob
		return pattern.Match(right, left, mode) == (w == "=~")
	}
	for _, b := range binaryOps {
		if b.word != w {
			continue
		}
		if isArithPredicate(b.pred) {
			l, ok := testInt(left)
			if !ok {
				p.fail("%s: integer expected", left)
			}
			r, ok := testInt(right)
			if !ok {
				p.fail("%s: integer expected", right)
			}
			return compareInts(b.pred, l, r)
		}
		return p.s.binaryTest(b.pred, left, right)
	}
	p.fail("%s: binary operator expected", w)
	return false
}

// unaryOperator reads a unary operator and its operand at pos. Outside
// POSIX mode, -t takes no operand before -a or -o, or at the end, and
// then tests descriptor 1.
func (p *testParser) unaryOperator() bool {
	w := p.argv[p.pos]
	op, ok := unaryOp(w)
	if !ok {
		return false
	}
	if op == syntax.UnaryPredicateFdIsOpenTerminal && !p.s.opts.on("posix") {
		p.advance(false)
		if p.pos >= p.argc {
			return p.unaryTest(op, "1")
		}
		if _, ok := parseNumber(p.argv[p.pos]); ok {
			p.advance(false)
			return p.unaryTest(op, p.argv[p.pos-1])
		}
		if p.argc >= 5 && isAndOr(p.argv[p.pos]) {
			return p.unaryTest(op, "1")
		}
		p.fail("%s: integer expected", p.argv[p.pos])
	}
	p.advance(true)
	p.pos++
	return p.unaryTest(op, p.argv[p.pos-1])
}

// unaryTest runs the unary test op on operand. -t takes only a number.
func (p *testParser) unaryTest(op syntax.UnaryPredicate, operand string) bool {
	if op == syntax.UnaryPredicateFdIsOpenTerminal {
		if _, ok := parseNumber(operand); !ok {
			p.fail("%s: integer expected", operand)
		}
	}
	return p.s.unaryTest(op, operand)
}

// twoArguments reads two arguments from pos: ! and a string, or a unary
// operator and its operand.
func (p *testParser) twoArguments() bool {
	w := p.argv[p.pos]
	switch {
	case w == "!":
		p.advance(false)
		v := p.word(p.pos) == ""
		p.pos++
		return v
	case len(w) == 2 && w[0] == '-' && testUnop(w):
		return p.unaryOperator()
	}
	p.fail("%s: unary operator expected", w)
	return false
}

// threeArguments reads three arguments from pos.
func (p *testParser) threeArguments() bool {
	w1 := p.word(p.pos + 1)
	switch {
	case testBinop(w1):
		return p.binaryOperator()
	case isAndOr(w1):
		l, r := p.word(p.pos) != "", p.word(p.pos+2) != ""
		p.pos += 3
		if w1 == "-a" {
			return l && r
		}
		return l || r
	case p.argv[p.pos] == "!":
		p.advance(true)
		return !p.twoArguments()
	case isToken(p.argv[p.pos], '(') && isToken(p.word(p.pos+2), ')'):
		p.advance(false)
		v := p.word(p.pos) != ""
		p.pos += 2
		return v
	}
	p.fail("%s: binary operator expected", w1)
	return false
}

// posixtest reads nargs arguments from pos by the rules of POSIX, and
// more as an expression. As in bash, one argument tests argv[1], which is
// the first argument of the command.
func (p *testParser) posixtest(nargs int) bool {
	switch nargs {
	case 0:
		return false
	case 1:
		v := p.word(1) != ""
		p.advance(false)
		return v
	case 2:
		return p.twoArguments()
	case 3:
		return p.threeArguments()
	case 4:
		switch {
		case p.argv[p.pos] == "!":
			p.advance(true)
			return !p.threeArguments()
		case isToken(p.argv[p.pos], '(') && isToken(p.word(p.pos+3), ')'):
			p.advance(true)
			v := p.twoArguments()
			p.advance(false)
			return v
		}
	}
	return p.expr()
}

// testBinop reports whether w is a binary operator of test, as test_binop
// of bash.
func testBinop(w string) bool {
	switch w {
	case "=", "<", ">", "==", "!=", "=~", "!~":
		return true
	}
	for _, b := range binaryOps {
		if b.word == w {
			return true
		}
	}
	return false
}

// testUnop reports whether w is a unary operator of test, as test_unop of
// bash.
func testUnop(w string) bool {
	_, ok := unaryOp(w)
	return ok
}

// unaryOp returns the predicate of the unary operator word.
func unaryOp(word string) (syntax.UnaryPredicate, bool) {
	for _, u := range unaryOps {
		if u.word == word {
			return u.pred, true
		}
	}
	return 0, false
}

// testInt reads an operand of an arithmetic test, as bash reads it: a
// decimal integer, with an optional sign and blanks around it.
func testInt(s string) (int64, bool) {
	t := strings.TrimLeft(s, " \t\n")
	t = strings.TrimRight(t, " \t\n")
	if t == "" {
		return 0, false
	}
	n, err := strconv.ParseInt(t, 10, 64)
	return n, err == nil
}
