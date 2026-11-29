package interp

// This file follows test.rs of brush-builtins: test and [. The file is
// not named builtin_test.go, because Go reads such a name as a file of
// tests.
//
// brush parses the arguments with syntax.ParseTestCommand, a grammar
// whose errors are not those of bash. hail reads the arguments as bash
// does instead: the rules of POSIX for one to four arguments, and a
// grammar of -o, -a, ! and parentheses for more. So each error has the
// text of bash, such as "a: binary operator expected". The tests
// themselves are those of [[ ]], in extendedtest.go.

import (
	"strconv"
	"strings"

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

// testParser reads the arguments of test.
type testParser struct {
	s    *Shell
	args []string
	pos  int
}

// builtinTest is test and [.
func builtinTest(s *Shell, args []string) (int, error) {
	name := args[0]
	args = args[1:]
	if name == "[" {
		if len(args) == 0 || args[len(args)-1] != "]" {
			s.errorf("[: missing `]'")
			return 2, nil
		}
		args = args[:len(args)-1]
	}
	if len(args) == 0 {
		return 1, nil
	}
	p := &testParser{s: s, args: args}
	ok, err := p.posix()
	if err == nil && p.pos < len(p.args) {
		err = &testError{msg: "too many arguments"}
	}
	if err != nil {
		s.errorf("%s: %s", name, err.Error())
		return 2, nil
	}
	return boolStatus(ok), nil
}

// posix applies the rules of POSIX for one to four arguments, and reads
// any other number as an expression.
func (p *testParser) posix() (bool, error) {
	switch len(p.args) {
	case 1:
		p.pos = 1
		return p.args[0] != "", nil
	case 2:
		ok, err := p.two()
		p.pos = len(p.args)
		return ok, err
	case 3:
		return p.three()
	case 4:
		return p.four()
	}
	return p.expr()
}

// arg returns the argument at the offset i from pos, or "" past the end.
func (p *testParser) arg(i int) string {
	if p.pos+i < len(p.args) {
		return p.args[p.pos+i]
	}
	return ""
}

// two reads two arguments from pos: ! and a string, or a unary operator
// and its operand.
func (p *testParser) two() (bool, error) {
	a := p.arg(0)
	switch {
	case a == "!":
		return p.arg(1) == "", nil
	case len(a) == 2 && a[0] == '-':
		if _, ok := unaryOp(a); ok {
			return p.unary()
		}
	}
	return false, &testError{msg: a + ": unary operator expected"}
}

// three reads three arguments from pos.
func (p *testParser) three() (bool, error) {
	op := p.arg(1)
	switch {
	case isTestBinary(op):
		return p.binary()
	case op == "-a" || op == "-o":
		l, r := p.arg(0) != "", p.arg(2) != ""
		p.pos = len(p.args)
		if op == "-a" {
			return l && r, nil
		}
		return l || r, nil
	case p.arg(0) == "!":
		p.pos++
		ok, err := p.two()
		p.pos = len(p.args)
		return !ok, err
	case p.arg(0) == "(" && p.arg(2) == ")":
		ok := p.arg(1) != ""
		p.pos = len(p.args)
		return ok, nil
	}
	return false, &testError{msg: op + ": binary operator expected"}
}

// four reads four arguments from pos.
func (p *testParser) four() (bool, error) {
	switch {
	case p.arg(0) == "!":
		p.pos++
		ok, err := p.three()
		p.pos = len(p.args)
		return !ok, err
	case p.arg(0) == "(" && p.arg(3) == ")":
		p.pos++
		ok, err := p.two()
		p.pos = len(p.args)
		return ok, err
	}
	return p.expr()
}

// errArgument is the error of an expression that ends too early.
func errArgument() error {
	return &testError{msg: "argument expected"}
}

// expr reads an expression: terms joined by -o and -a.
func (p *testParser) expr() (bool, error) {
	if p.pos >= len(p.args) {
		return false, errArgument()
	}
	return p.or()
}

// or reads terms joined by -o.
func (p *testParser) or() (bool, error) {
	l, err := p.and()
	if err != nil {
		return false, err
	}
	if p.pos < len(p.args) && p.args[p.pos] == "-o" {
		p.pos++
		r, err := p.or()
		return l || r, err
	}
	return l, nil
}

// and reads terms joined by -a.
func (p *testParser) and() (bool, error) {
	l, err := p.term()
	if err != nil {
		return false, err
	}
	if p.pos < len(p.args) && p.args[p.pos] == "-a" {
		p.pos++
		r, err := p.and()
		return l && r, err
	}
	return l, nil
}

// term reads a term: a negation, an expression in parentheses, a binary
// test, a unary test, or a string.
func (p *testParser) term() (bool, error) {
	if p.pos >= len(p.args) {
		return false, errArgument()
	}
	a := p.args[p.pos]
	switch {
	case a == "!":
		invert := false
		for p.pos < len(p.args) && p.args[p.pos] == "!" {
			p.pos++
			invert = !invert
			if p.pos >= len(p.args) {
				return false, errArgument()
			}
		}
		ok, err := p.term()
		return ok != invert, err
	case a == "(":
		p.pos++
		if p.pos >= len(p.args) {
			return false, errArgument()
		}
		ok, err := p.expr()
		if err != nil {
			return false, err
		}
		switch {
		case p.pos >= len(p.args):
			return false, &testError{msg: "`)' expected"}
		case p.args[p.pos] != ")":
			return false, &testError{msg: "`)' expected, found " + p.args[p.pos]}
		}
		p.pos++
		return ok, nil
	case p.pos+3 <= len(p.args) && isTestBinary(p.arg(1)):
		return p.binary()
	case len(a) == 2 && a[0] == '-':
		if _, ok := unaryOp(a); ok {
			return p.unary()
		}
		return false, &testError{msg: a + ": unary operator expected"}
	}
	p.pos++
	return a != "", nil
}

// unary reads a unary operator and its operand. -t takes no operand when
// it is the last argument, and then tests descriptor 1.
func (p *testParser) unary() (bool, error) {
	op, _ := unaryOp(p.args[p.pos])
	p.pos++
	if op == syntax.UnaryPredicateFdIsOpenTerminal {
		if p.pos >= len(p.args) {
			return p.s.unaryTest(op, "1"), nil
		}
		if _, ok := parseNumber(p.args[p.pos]); !ok {
			return false, nil
		}
	}
	if p.pos >= len(p.args) {
		return false, errArgument()
	}
	operand := p.args[p.pos]
	p.pos++
	return p.s.unaryTest(op, operand), nil
}

// binary reads a binary test at pos: a string, an operator and a string.
func (p *testParser) binary() (bool, error) {
	left, op, right := p.arg(0), p.arg(1), p.arg(2)
	p.pos += 3
	switch op {
	case "=", "==":
		return left == right, nil
	case "!=":
		return left != right, nil
	case "<":
		return left < right, nil
	case ">":
		return left > right, nil
	}
	for _, b := range binaryOps {
		if b.word != op {
			continue
		}
		if isArithPredicate(b.pred) {
			l, ok := testInt(left)
			if !ok {
				return false, &testError{msg: left + ": integer expected"}
			}
			r, ok := testInt(right)
			if !ok {
				return false, &testError{msg: right + ": integer expected"}
			}
			return compareInts(b.pred, l, r), nil
		}
		return p.s.binaryTest(b.pred, left, right), nil
	}
	return false, &testError{msg: op + ": binary operator expected"}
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

// isTestBinary reports whether word is a binary operator of test.
func isTestBinary(word string) bool {
	switch word {
	case "=", "==", "!=", "<", ">":
		return true
	}
	for _, b := range binaryOps {
		if b.word == word {
			return true
		}
	}
	return false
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
