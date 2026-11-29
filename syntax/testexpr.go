package syntax

// This file ports src/test_command.rs of brush-parser.
//
// The grammar test_command of brush is a PEG grammar over the arguments of
// test, on the crate peg. Here it is a recursive descent parser written by
// hand, as the grammar of tokens in parser_peg.go is. Its error holds what
// the grammar expected at the farthest argument where a rule failed, so the
// parser parses a second time after a failure to collect it, as the crate
// peg does.

import "slices"

// ParseTestCommand parses the arguments of the command test, or of [ with
// no closing ], into an expression. The error is a TestCommandParseError.
func ParseTestCommand(args []string) (TestExpr, error) {
	p := &testCommandParser{args: args}
	e, end, ok := p.fullExpression(0)
	if ok && end >= len(args) {
		return e, nil
	}
	if ok {
		p.fail(end, "EOF")
	}
	p.suppressFail = 0
	p.reparsing = true
	p.expected = make(map[string]bool)
	if _, end, ok := p.fullExpression(0); ok {
		// The first parse ended before the last argument, and so does this
		// one. Otherwise the crate peg panics, but the parse does not depend
		// on reparsing.
		p.fail(end, "EOF")
	}
	expected := make([]string, 0, len(p.expected))
	for e := range p.expected {
		expected = append(expected, e)
	}
	slices.Sort(expected)
	return nil, TestCommandParseError{Index: p.maxErrPos, Expected: expected}
}

// testCommandParser parses the arguments of test with the grammar
// test_command of brush. Each rule is a method with the name of the rule in
// Go style. It takes the index of the argument where it starts, and returns
// the value of the rule, the index after the arguments that it matched, and
// false when it does not match.
type testCommandParser struct {
	args []string

	// maxErrPos is the farthest index of an argument where a rule failed
	// and recorded the failure.
	maxErrPos int
	// suppressFail counts the lookaheads that the parser is in. A failure
	// records nothing while it is not 0.
	suppressFail int
	// reparsing is true in the second parse, which collects what the
	// grammar expected at maxErrPos.
	reparsing bool
	// expected holds what the grammar expected at maxErrPos, in the second
	// parse.
	expected map[string]bool
}

// fail records a failure at the index pos, where the grammar expected the
// thing that expected names. It ports mark_failure of the crate peg.
func (p *testCommandParser) fail(pos int, expected string) {
	if p.suppressFail != 0 {
		return
	}
	if p.reparsing {
		if pos == p.maxErrPos {
			p.expected[expected] = true
		}
		return
	}
	p.maxErrPos = max(p.maxErrPos, pos)
}

// arg parses any argument. name is the name that the rule binds it to, such
// as s in [s].
func (p *testCommandParser) arg(pos int, name string) (string, int, bool) {
	if pos < len(p.args) {
		return p.args[pos], pos + 1, true
	}
	p.fail(pos, "["+name+"]")
	return "", pos, false
}

// literal parses the argument s, as the pattern ["s"] does.
func (p *testCommandParser) literal(pos int, s string) (int, bool) {
	if pos < len(p.args) && p.args[pos] == s {
		return pos + 1, true
	}
	p.fail(pos, "[\""+s+"\"]")
	return pos, false
}

// fullExpression parses all the arguments. The forms with one to four
// arguments come first, as the rules of POSIX for test ask.
//
//	pub(crate) rule full_expression() -> ast::TestExpr =
//	    end() { ast::TestExpr::False } /
//	    e:one_arg_expr() end() { e } /
//	    e:two_arg_expr() end()  { e } /
//	    e:three_arg_expr() end()  { e } /
//	    e:four_arg_expr() end()  { e } /
//	    expression()
func (p *testCommandParser) fullExpression(pos int) (TestExpr, int, bool) {
	if p.end(pos) {
		return &TestExprFalse{}, pos, true
	}
	forms := []func(int) (TestExpr, int, bool){
		p.oneArgExpr, p.twoArgExpr, p.threeArgExpr, p.fourArgExpr,
	}
	for _, form := range forms {
		if e, next, ok := form(pos); ok && p.end(next) {
			return e, next, true
		}
	}
	return p.expression(pos)
}

// oneArgExpr parses one argument as a string.
//
//	rule one_arg_expr() -> ast::TestExpr =
//	    [s] { ast::TestExpr::Literal(s.to_owned()) }
func (p *testCommandParser) oneArgExpr(pos int) (TestExpr, int, bool) {
	s, next, ok := p.arg(pos, "s")
	if !ok {
		return nil, pos, false
	}
	return &TestExprLiteral{Value: s}, next, true
}

// twoArgExpr parses two arguments.
//
//	rule two_arg_expr() -> ast::TestExpr =
//	    ["!"] e:one_arg_expr() { ast::TestExpr::Not(Box::from(e)) } /
//	    op:unary_op() [s] { ast::TestExpr::UnaryTest(op, s.to_owned()) }
func (p *testCommandParser) twoArgExpr(pos int) (TestExpr, int, bool) {
	if next, ok := p.literal(pos, "!"); ok {
		if e, end, ok := p.oneArgExpr(next); ok {
			return &TestExprNot{Expr: e}, end, true
		}
	}
	if op, next, ok := p.unaryOp(pos); ok {
		if s, end, ok := p.arg(next, "s"); ok {
			return &TestExprUnaryTest{Predicate: op, Operand: s}, end, true
		}
	}
	return nil, pos, false
}

// threeArgExpr parses three arguments.
//
//	rule three_arg_expr() -> ast::TestExpr =
//	    [left] ["-a"] [right] { ast::TestExpr::And(Box::from(ast::TestExpr::Literal(left.to_owned())), Box::from(ast::TestExpr::Literal(right.to_owned()))) } /
//	    [left] ["-o"] [right] { ast::TestExpr::Or(Box::from(ast::TestExpr::Literal(left.to_owned())), Box::from(ast::TestExpr::Literal(right.to_owned()))) } /
//	    [left] op:binary_op() [right] { ast::TestExpr::BinaryTest(op, left.to_owned(), right.to_owned()) } /
//	    ["!"] e:two_arg_expr() { ast::TestExpr::Not(Box::from(e)) } /
//	    ["("] e:one_arg_expr() [")"] { e }
func (p *testCommandParser) threeArgExpr(pos int) (TestExpr, int, bool) {
	for _, op := range []string{"-a", "-o"} {
		left, next, ok := p.arg(pos, "left")
		if !ok {
			continue
		}
		if next, ok = p.literal(next, op); !ok {
			continue
		}
		right, next, ok := p.arg(next, "right")
		if !ok {
			continue
		}
		l, r := &TestExprLiteral{Value: left}, &TestExprLiteral{Value: right}
		if op == "-a" {
			return &TestExprAnd{Left: l, Right: r}, next, true
		}
		return &TestExprOr{Left: l, Right: r}, next, true
	}
	if e, next, ok := p.binaryTest(pos); ok {
		return e, next, true
	}
	if next, ok := p.literal(pos, "!"); ok {
		if e, end, ok := p.twoArgExpr(next); ok {
			return &TestExprNot{Expr: e}, end, true
		}
	}
	if next, ok := p.literal(pos, "("); ok {
		if e, next, ok := p.oneArgExpr(next); ok {
			if end, ok := p.literal(next, ")"); ok {
				return e, end, true
			}
		}
	}
	return nil, pos, false
}

// binaryTest parses a binary test. Both three_arg_expr and expression have
// this sequence.
//
//	[left] op:binary_op() [right] { ast::TestExpr::BinaryTest(op, left.to_owned(), right.to_owned()) }
func (p *testCommandParser) binaryTest(pos int) (TestExpr, int, bool) {
	left, next, ok := p.arg(pos, "left")
	if !ok {
		return nil, pos, false
	}
	op, next, ok := p.binaryOp(next)
	if !ok {
		return nil, pos, false
	}
	right, next, ok := p.arg(next, "right")
	if !ok {
		return nil, pos, false
	}
	return &TestExprBinaryTest{Predicate: op, Left: left, Right: right}, next, true
}

// fourArgExpr parses four arguments.
//
//	rule four_arg_expr() -> ast::TestExpr =
//	    ["!"] e:three_arg_expr() { ast::TestExpr::Not(Box::from(e)) }
func (p *testCommandParser) fourArgExpr(pos int) (TestExpr, int, bool) {
	next, ok := p.literal(pos, "!")
	if !ok {
		return nil, pos, false
	}
	e, next, ok := p.threeArgExpr(next)
	if !ok {
		return nil, pos, false
	}
	return &TestExprNot{Expr: e}, next, true
}

// expression parses an expression of any length. The rule uses the operator
// precedence! of the crate peg. -a and -o have the same level, the lowest,
// and group from the left. ! applies to an expression of a level higher
// than the levels of -a, -o and the parentheses.
//
//	rule expression() -> ast::TestExpr = precedence! {
//	    left:(@) ["-a"] right:@ { ast::TestExpr::And(Box::from(left), Box::from(right)) }
//	    left:(@) ["-o"] right:@ { ast::TestExpr::Or(Box::from(left), Box::from(right)) }
//	    --
//	    ["("] e:expression() [")"] { ast::TestExpr::Parenthesized(Box::from(e)) }
//	    --
//	    ["!"] e:@ { ast::TestExpr::Not(Box::from(e)) }
//	    --
//	    [left] op:binary_op() [right] { ast::TestExpr::BinaryTest(op, left.to_owned(), right.to_owned()) }
//	    --
//	    op:unary_op() [operand] { ast::TestExpr::UnaryTest(op, operand.to_owned()) }
//	    --
//	    [s] { ast::TestExpr::Literal(s.to_owned()) }
//	}
func (p *testCommandParser) expression(pos int) (TestExpr, int, bool) {
	return p.expressionInfix(pos, 0)
}

// The levels of precedence of expression that are used in the parse.
const (
	testLevelAndOr = 0
	testLevelNot   = 2
)

// expressionInfix parses an expression of the rule expression whose infix
// operators have a level of precedence of minPrec or more. It ports
// __infix_parse, which the crate peg makes for precedence!.
func (p *testCommandParser) expressionInfix(pos, minPrec int) (TestExpr, int, bool) {
	left, pos, ok := p.expressionPrefixAtom(pos)
	if !ok {
		return nil, pos, false
	}
	for testLevelAndOr >= minPrec {
		if next, ok := p.literal(pos, "-a"); ok {
			if right, end, ok := p.expressionInfix(next, testLevelAndOr+1); ok {
				left, pos = &TestExprAnd{Left: left, Right: right}, end
				continue
			}
		}
		if next, ok := p.literal(pos, "-o"); ok {
			if right, end, ok := p.expressionInfix(next, testLevelAndOr+1); ok {
				left, pos = &TestExprOr{Left: left, Right: right}, end
				continue
			}
		}
		break
	}
	return left, pos, true
}

// expressionPrefixAtom parses the prefix operator ! or an atom of the rule
// expression. The crate peg tries them in their order in the rule, whatever
// the level of precedence.
func (p *testCommandParser) expressionPrefixAtom(pos int) (TestExpr, int, bool) {
	// ["("] e:expression() [")"]
	if next, ok := p.literal(pos, "("); ok {
		if e, next, ok := p.expression(next); ok {
			if end, ok := p.literal(next, ")"); ok {
				return &TestExprParenthesized{Expr: e}, end, true
			}
		}
	}
	// ["!"] e:@
	if next, ok := p.literal(pos, "!"); ok {
		if e, end, ok := p.expressionInfix(next, testLevelNot+1); ok {
			return &TestExprNot{Expr: e}, end, true
		}
	}
	// [left] op:binary_op() [right]
	if e, next, ok := p.binaryTest(pos); ok {
		return e, next, true
	}
	// op:unary_op() [operand]
	if op, next, ok := p.unaryOp(pos); ok {
		if operand, end, ok := p.arg(next, "operand"); ok {
			return &TestExprUnaryTest{Predicate: op, Operand: operand}, end, true
		}
	}
	// [s]
	return p.oneArgExpr(pos)
}

// unaryOp parses a unary operator of test. They are the operators of
// extended_unary_predicate in parser_extended.go, in the same order.
//
//	rule unary_op() -> ast::UnaryPredicate =
//	    ["-a"] { ast::UnaryPredicate::FileExists } /
//	    ["-b"] { ast::UnaryPredicate::FileExistsAndIsBlockSpecialFile } /
//	    ...
//	    ["-S"] { ast::UnaryPredicate::FileExistsAndIsSocket }
func (p *testCommandParser) unaryOp(pos int) (UnaryPredicate, int, bool) {
	for _, u := range extendedUnaryPredicates {
		if next, ok := p.literal(pos, u.word); ok {
			return u.predicate, next, true
		}
	}
	return 0, pos, false
}

// testBinaryOperators holds the binary operators of test, in the order of
// the alternatives of binary_op.
var testBinaryOperators = []struct {
	word      string
	predicate BinaryPredicate
}{
	{"==", BinaryPredicateStringExactlyMatchesString},
	{"-ef", BinaryPredicateFilesReferToSameDeviceAndInodeNumbers},
	{"-eq", BinaryPredicateArithmeticEqualTo},
	{"-ge", BinaryPredicateArithmeticGreaterThanOrEqualTo},
	{"-gt", BinaryPredicateArithmeticGreaterThan},
	{"-le", BinaryPredicateArithmeticLessThanOrEqualTo},
	{"-lt", BinaryPredicateArithmeticLessThan},
	{"-ne", BinaryPredicateArithmeticNotEqualTo},
	{"-nt", BinaryPredicateLeftFileIsNewerOrExistsWhenRightDoesNot},
	{"-ot", BinaryPredicateLeftFileIsOlderOrDoesNotExistWhenRightDoes},
	{"=", BinaryPredicateStringExactlyMatchesString},
	{"!=", BinaryPredicateStringDoesNotExactlyMatchString},
	{"<", BinaryPredicateLeftSortsBeforeRight},
	{">", BinaryPredicateLeftSortsAfterRight},
}

// binaryOp parses a binary operator of test.
//
//	rule binary_op() -> ast::BinaryPredicate =
//	    ["=="]  { ast::BinaryPredicate::StringExactlyMatchesString } /
//	    ["-ef"] { ast::BinaryPredicate::FilesReferToSameDeviceAndInodeNumbers } /
//	    ...
//	    [">"]   { ast::BinaryPredicate::LeftSortsAfterRight }
func (p *testCommandParser) binaryOp(pos int) (BinaryPredicate, int, bool) {
	for _, b := range testBinaryOperators {
		if next, ok := p.literal(pos, b.word); ok {
			return b.predicate, next, true
		}
	}
	return 0, pos, false
}

// end matches after the last argument. It consumes nothing.
//
//	rule end() = ![_]
func (p *testCommandParser) end(pos int) bool {
	p.suppressFail++
	_, _, ok := p.arg(pos, "_")
	p.suppressFail--
	return !ok
}
