package syntax

// This file ports src/parser/peg.rs of brush-parser.
//
// It holds the rules of the extended test command, [[ ]], a bash extension.
// parser_peg.go says how the rules are ported.

import "strings"

// extendedTestCommand parses an extended test command.
//
//	rule extended_test_command() -> ast::ExtendedTestExprCommand =
//	    s:specific_word("[[") linebreak() expr:extended_test_expression() e:specific_word("]]") {
//	        ...
//	    }
func (p *tokenParser) extendedTestCommand(pos int) (ExtendedTestExprCommand, int, bool) {
	s, next, ok := p.specificWord(pos, "[[")
	if !ok {
		return ExtendedTestExprCommand{}, pos, false
	}
	first := next
	expr, next, ok := p.extendedTestExpression(p.linebreak(next))
	if !ok {
		p.checkCond(s, first)
		return ExtendedTestExprCommand{}, pos, false
	}
	e, next, ok := p.specificWord(next, "]]")
	if !ok {
		p.checkCond(s, first)
		return ExtendedTestExprCommand{}, pos, false
	}
	return ExtendedTestExprCommand{Expr: expr, Loc: spanWithin(s.Location(), e.Location())}, next, true
}

// extendedTestExpression parses the expression of an extended test. The
// rule uses the operator precedence! of the crate peg. The levels go from
// the lowest precedence to the highest. || and && join two expressions, and
// group from the left. ! applies to an expression of a higher level than
// &&. The other levels are atoms.
//
// The new lines follow bash. The parser skips new lines at the start of
// each term, after "[[", "(", "&&", "||" and "!". It also skips them after
// a whole binary test, a whole unary test, or an expression in parentheses.
// It does not skip them after a word alone: bash rejects "[[ x \n ]]".
//
//	rule extended_test_expression() -> ast::ExtendedTestExpr = precedence! {
//	    left:(@) specific_operator("||") linebreak() right:@ { ast::ExtendedTestExpr::Or(Box::from(left), Box::from(right)) }
//	    --
//	    left:(@) specific_operator("&&") linebreak() right:@ { ast::ExtendedTestExpr::And(Box::from(left), Box::from(right)) }
//	    --
//	    specific_word("!") linebreak() e:@ { ast::ExtendedTestExpr::Not(Box::from(e)) }
//	    --
//	    specific_operator("(") linebreak() e:extended_test_expression() specific_operator(")") linebreak() { ast::ExtendedTestExpr::Parenthesized(Box::from(e)) }
//	    --
//	    !extended_unary_predicate() e:extended_test_binary_predicate() linebreak() { e }
//	    --
//	    p:extended_unary_predicate() f:extended_unary_operand() linebreak() { ast::ExtendedTestExpr::UnaryTest(p, ast::Word::from(f)) }
//	    --
//	    !extended_unary_predicate() w:word() { ast::ExtendedTestExpr::UnaryTest(ast::UnaryPredicate::StringHasNonZeroLength, ast::Word::from(w)) }
//	}
func (p *tokenParser) extendedTestExpression(pos int) (ExtendedTestExpr, int, bool) {
	return p.extendedTestInfix(pos, 0)
}

// The levels of precedence of extended_test_expression that hold an infix
// operator, and the level of !.
const (
	extendedTestLevelOr  = 0
	extendedTestLevelAnd = 1
	extendedTestLevelNot = 2
)

// extendedTestInfix parses an expression of extended_test_expression whose
// infix operators have a level of precedence of minPrec or more. It ports
// __infix_parse, which the crate peg makes for precedence!.
//
// It parses a prefix operator or an atom first. Then it tries the infix
// operators, the lowest level first, and parses the right side with a
// higher level, so that the operators group from the left.
func (p *tokenParser) extendedTestInfix(pos, minPrec int) (ExtendedTestExpr, int, bool) {
	left, pos, ok := p.extendedTestPrefixAtom(pos)
	if !ok {
		return nil, pos, false
	}
	for {
		if extendedTestLevelOr >= minPrec {
			if _, next, ok := p.specificOperator(pos, "||"); ok {
				if right, end, ok := p.extendedTestInfix(p.linebreak(next), extendedTestLevelOr+1); ok {
					left, pos = &ExtendedTestExprOr{Left: left, Right: right}, end
					continue
				}
			}
		}
		if extendedTestLevelAnd >= minPrec {
			if _, next, ok := p.specificOperator(pos, "&&"); ok {
				if right, end, ok := p.extendedTestInfix(p.linebreak(next), extendedTestLevelAnd+1); ok {
					left, pos = &ExtendedTestExprAnd{Left: left, Right: right}, end
					continue
				}
			}
		}
		return left, pos, true
	}
}

// extendedTestPrefixAtom parses the prefix operator ! or an atom of
// extended_test_expression. The crate peg tries them in their order in the
// rule, whatever the level of precedence.
func (p *tokenParser) extendedTestPrefixAtom(pos int) (ExtendedTestExpr, int, bool) {
	// specific_word("!") linebreak() e:@
	if _, next, ok := p.specificWord(pos, "!"); ok {
		if e, end, ok := p.extendedTestInfix(p.linebreak(next), extendedTestLevelNot+1); ok {
			return &ExtendedTestExprNot{Expr: e}, end, true
		}
	}

	// specific_operator("(") linebreak() e:extended_test_expression() specific_operator(")") linebreak()
	if _, next, ok := p.specificOperator(pos, "("); ok {
		if e, next, ok := p.extendedTestExpression(p.linebreak(next)); ok {
			if _, end, ok := p.specificOperator(next, ")"); ok {
				return &ExtendedTestExprParenthesized{Expr: e}, p.linebreak(end), true
			}
		}
	}

	isUnaryPredicate := func() bool {
		return p.lookahead(func() bool { _, _, ok := p.extendedUnaryPredicate(pos); return ok })
	}

	// !extended_unary_predicate() e:extended_test_binary_predicate() linebreak()
	if !isUnaryPredicate() {
		if e, next, ok := p.extendedTestBinaryPredicate(pos); ok {
			return e, p.linebreak(next), true
		}
	}

	// p:extended_unary_predicate() f:extended_unary_operand() linebreak()
	if pred, next, ok := p.extendedUnaryPredicate(pos); ok {
		if f, end, ok := p.extendedUnaryOperand(next); ok {
			return &ExtendedTestExprUnaryTest{Predicate: pred, Operand: wordFromToken(f)}, p.linebreak(end), true
		}
	}

	// !extended_unary_predicate() w:word()
	if !isUnaryPredicate() {
		if w, next, ok := p.word(pos); ok {
			return &ExtendedTestExprUnaryTest{
				Predicate: UnaryPredicateStringHasNonZeroLength,
				Operand:   wordFromToken(w),
			}, next, true
		}
	}
	return nil, pos, false
}

// extendedUnaryOperand parses the operand of a unary test. A unary operator
// that is not quoted, such as -z, at the start of a test is always that
// operator. It takes the next word as its operand, even a word that looks
// like an operator: "[[ -z == ]]" tests the string "==". Only "]]" and the
// operator tokens, such as "&&", ")" and "<", cannot be the operand. With
// them, the expression is a syntax error.
//
//	rule extended_unary_operand() -> &'input Token =
//	    !specific_word("]]") w:word() { w }
func (p *tokenParser) extendedUnaryOperand(pos int) (Token, int, bool) {
	if p.lookahead(func() bool { _, _, ok := p.specificWord(pos, "]]"); return ok }) {
		return nil, pos, false
	}
	return p.word(pos)
}

// extendedBinaryOperators holds the binary operators of an extended test
// that are words, in the order of the alternatives of
// extended_test_binary_predicate, before =~.
var extendedBinaryOperators = []struct {
	word      string
	predicate BinaryPredicate
}{
	{"-eq", BinaryPredicateArithmeticEqualTo},
	{"-ne", BinaryPredicateArithmeticNotEqualTo},
	{"-lt", BinaryPredicateArithmeticLessThan},
	{"-le", BinaryPredicateArithmeticLessThanOrEqualTo},
	{"-gt", BinaryPredicateArithmeticGreaterThan},
	{"-ge", BinaryPredicateArithmeticGreaterThanOrEqualTo},
	{"-ef", BinaryPredicateFilesReferToSameDeviceAndInodeNumbers},
	{"-nt", BinaryPredicateLeftFileIsNewerOrExistsWhenRightDoesNot},
	{"-ot", BinaryPredicateLeftFileIsOlderOrDoesNotExistWhenRightDoes},
}

// extendedTestBinaryPredicate parses a binary test.
//
// Each alternative of the rule starts with left:word(). The rule has no
// effect but the failures that it records, and a rule records the same
// failures each time it runs at the same index. So the port parses the left
// word once, and then tries each operator and right side in turn.
//
//	rule extended_test_binary_predicate() -> ast::ExtendedTestExpr =
//	    // Arithmetic operators
//	    left:word() specific_word("-eq") right:word() { ... ArithmeticEqualTo ... } /
//	    left:word() specific_word("-ne") right:word() { ... ArithmeticNotEqualTo ... } /
//	    left:word() specific_word("-lt") right:word() { ... ArithmeticLessThan ... } /
//	    left:word() specific_word("-le") right:word() { ... ArithmeticLessThanOrEqualTo ... } /
//	    left:word() specific_word("-gt") right:word() { ... ArithmeticGreaterThan ... } /
//	    left:word() specific_word("-ge") right:word() { ... ArithmeticGreaterThanOrEqualTo ... } /
//	    // Non-arithmetic binary operators
//	    left:word() specific_word("-ef") right:word() { ... FilesReferToSameDeviceAndInodeNumbers ... } /
//	    left:word() specific_word("-nt") right:word() { ... LeftFileIsNewerOrExistsWhenRightDoesNot ... } /
//	    left:word() specific_word("-ot") right:word() { ... LeftFileIsOlderOrDoesNotExistWhenRightDoes ... } /
//	    left:word() (specific_word("==") / specific_word("=")) right:word()  { ... StringExactlyMatchesPattern ... } /
//	    left:word() specific_word("!=") right:word()  { ... StringDoesNotExactlyMatchPattern ... } /
//	    left:word() specific_word("=~") right:regex_word()  {
//	        if right.value.starts_with(['\'', '\"']) {
//	            // TODO(test): Confirm it ends with that too?
//	            ast::ExtendedTestExpr::BinaryTest(ast::BinaryPredicate::StringContainsSubstring, ast::Word::from(left), right)
//	        } else {
//	            ast::ExtendedTestExpr::BinaryTest(ast::BinaryPredicate::StringMatchesRegex, ast::Word::from(left), right)
//	        }
//	    } /
//	    left:word() specific_operator("<") right:word()   { ... LeftSortsBeforeRight ... } /
//	    left:word() specific_operator(">") right:word()   { ... LeftSortsAfterRight ... }
func (p *tokenParser) extendedTestBinaryPredicate(pos int) (ExtendedTestExpr, int, bool) {
	l, opPos, ok := p.word(pos)
	if !ok {
		return nil, pos, false
	}
	left := wordFromToken(l)
	test := func(pred BinaryPredicate, next int) (ExtendedTestExpr, int, bool) {
		r, end, ok := p.word(next)
		if !ok {
			return nil, pos, false
		}
		return &ExtendedTestExprBinaryTest{Predicate: pred, Left: left, Right: wordFromToken(r)}, end, true
	}
	for _, op := range extendedBinaryOperators {
		if _, next, ok := p.specificWord(opPos, op.word); ok {
			if e, end, ok := test(op.predicate, next); ok {
				return e, end, true
			}
		}
	}
	next, ok := 0, false
	if _, next, ok = p.specificWord(opPos, "=="); !ok {
		_, next, ok = p.specificWord(opPos, "=")
	}
	if ok {
		if e, end, ok := test(BinaryPredicateStringExactlyMatchesPattern, next); ok {
			return e, end, true
		}
	}
	if _, next, ok := p.specificWord(opPos, "!="); ok {
		if e, end, ok := test(BinaryPredicateStringDoesNotExactlyMatchPattern, next); ok {
			return e, end, true
		}
	}
	if _, next, ok := p.specificWord(opPos, "=~"); ok {
		if right, end, ok := p.regexWord(next); ok {
			pred := BinaryPredicateStringMatchesRegex
			if right.Value != "" && (right.Value[0] == '\'' || right.Value[0] == '"') {
				pred = BinaryPredicateStringContainsSubstring
			}
			return &ExtendedTestExprBinaryTest{Predicate: pred, Left: left, Right: right}, end, true
		}
	}
	if _, next, ok := p.specificOperator(opPos, "<"); ok {
		if e, end, ok := test(BinaryPredicateLeftSortsBeforeRight, next); ok {
			return e, end, true
		}
	}
	if _, next, ok := p.specificOperator(opPos, ">"); ok {
		if e, end, ok := test(BinaryPredicateLeftSortsAfterRight, next); ok {
			return e, end, true
		}
	}
	return nil, pos, false
}

// extendedUnaryPredicates holds the unary operators of an extended test, in
// the order of the alternatives of extended_unary_predicate.
var extendedUnaryPredicates = []struct {
	word      string
	predicate UnaryPredicate
}{
	{"-a", UnaryPredicateFileExists},
	{"-b", UnaryPredicateFileExistsAndIsBlockSpecialFile},
	{"-c", UnaryPredicateFileExistsAndIsCharSpecialFile},
	{"-d", UnaryPredicateFileExistsAndIsDir},
	{"-e", UnaryPredicateFileExists},
	{"-f", UnaryPredicateFileExistsAndIsRegularFile},
	{"-g", UnaryPredicateFileExistsAndIsSetgid},
	{"-h", UnaryPredicateFileExistsAndIsSymlink},
	{"-k", UnaryPredicateFileExistsAndHasStickyBit},
	{"-n", UnaryPredicateStringHasNonZeroLength},
	{"-o", UnaryPredicateShellOptionEnabled},
	{"-p", UnaryPredicateFileExistsAndIsFifo},
	{"-r", UnaryPredicateFileExistsAndIsReadable},
	{"-s", UnaryPredicateFileExistsAndIsNotZeroLength},
	{"-t", UnaryPredicateFdIsOpenTerminal},
	{"-u", UnaryPredicateFileExistsAndIsSetuid},
	{"-v", UnaryPredicateShellVariableIsSetAndAssigned},
	{"-w", UnaryPredicateFileExistsAndIsWritable},
	{"-x", UnaryPredicateFileExistsAndIsExecutable},
	{"-z", UnaryPredicateStringHasZeroLength},
	{"-G", UnaryPredicateFileExistsAndOwnedByEffectiveGroupID},
	{"-L", UnaryPredicateFileExistsAndIsSymlink},
	{"-N", UnaryPredicateFileExistsAndModifiedSinceLastRead},
	{"-O", UnaryPredicateFileExistsAndOwnedByEffectiveUserID},
	{"-R", UnaryPredicateShellVariableIsSetAndNameRef},
	{"-S", UnaryPredicateFileExistsAndIsSocket},
}

// extendedUnaryPredicate parses a unary operator of an extended test.
//
//	rule extended_unary_predicate() -> ast::UnaryPredicate =
//	    specific_word("-a") { ast::UnaryPredicate::FileExists } /
//	    specific_word("-b") { ast::UnaryPredicate::FileExistsAndIsBlockSpecialFile } /
//	    ...
//	    specific_word("-S") { ast::UnaryPredicate::FileExistsAndIsSocket }
func (p *tokenParser) extendedUnaryPredicate(pos int) (UnaryPredicate, int, bool) {
	for _, u := range extendedUnaryPredicates {
		if _, next, ok := p.specificWord(pos, u.word); ok {
			return u.predicate, next, true
		}
	}
	return 0, pos, false
}

// regexWord parses the regular expression after =~. It can hold "|" and
// parentheses, which are operators outside a regular expression. The word
// has no location.
//
//	rule regex_word() -> ast::Word =
//	    value:$((!specific_word("]]") regex_word_piece())+) {
//	        ast::Word::from(value)
//	    }
//
// The port departs from brush. bash reads the regular expression as one
// word, as read_token_word does under PST_REGEXP: a blank outside
// parentheses ends it, and the text in parentheses keeps its blanks. In
// [[ a =~ c a ]] and in [[ a =~ [a b] ]], the word after the regular
// expression is a syntax error, and (a  b) matches "a  b" and not "a b".
// brush takes every token up to "]]", and puts one space between two
// tokens.
func (p *tokenParser) regexWord(pos int) (Word, int, bool) {
	next := pos
	for next < len(p.tokens) {
		at := next
		if next > pos && !locationsAreContiguous(p.tokens[next-1].Location(), p.tokens[next].Location()) {
			break
		}
		if p.lookahead(func() bool { _, _, ok := p.specificWord(at, "]]"); return ok }) {
			break
		}
		end, ok := p.regexWordPiece(next)
		if !ok {
			break
		}
		next = end
	}
	if next == pos {
		return Word{}, pos, false
	}
	return NewWord(p.regexText(pos, next)), next, true
}

// regexText returns the text of the tokens from start to end, a regular
// expression. Between two tokens, it puts the blanks of the input that
// separate them, or one space when the parser does not know the input.
// brush has no such function.
func (p *tokenParser) regexText(start, end int) string {
	var b strings.Builder
	for i, t := range p.tokens[start:end] {
		loc := t.Location()
		if i > 0 {
			from, to := p.tokens[start+i-1].Location().End.Offset, loc.Start.Offset
			switch {
			case from >= to:
			case p.text != "" && from >= 0 && to <= len(p.text) && strings.Trim(p.text[from:to], " \t\n") == "":
				b.WriteString(p.text[from:to])
			default:
				b.WriteByte(' ')
			}
		}
		b.WriteString(t.Str())
	}
	return b.String()
}

// regexWordPiece parses a word, "|", or a group in parentheses of a regular
// expression.
//
//	rule regex_word_piece() =
//	    word() {} /
//	    specific_operator("|") {} /
//	    specific_operator("(") parenthesized_regex_word()* specific_operator(")") {}
func (p *tokenParser) regexWordPiece(pos int) (int, bool) {
	if _, next, ok := p.word(pos); ok {
		return next, true
	}
	if _, next, ok := p.specificOperator(pos, "|"); ok {
		return next, true
	}
	if _, next, ok := p.specificOperator(pos, "||"); ok {
		// As in bash, where a "|" is a character of the word, as in
		// [[ a =~ || ]]. brush does not take it.
		return next, true
	}
	if _, next, ok := p.specificOperator(pos, "("); ok {
		for {
			end, ok := p.parenthesizedRegexWord(next)
			if !ok {
				break
			}
			next = end
		}
		if _, end, ok := p.specificOperator(next, ")"); ok {
			return end, true
		}
	}
	return pos, false
}

// parenthesizedRegexWord parses a piece of a regular expression inside
// parentheses: a piece of any kind, or any token but ")".
//
//	rule parenthesized_regex_word() =
//	    regex_word_piece() /
//	    !specific_operator(")") !specific_operator("]]") [_]
func (p *tokenParser) parenthesizedRegexWord(pos int) (int, bool) {
	if next, ok := p.regexWordPiece(pos); ok {
		return next, true
	}
	if p.lookahead(func() bool { _, _, ok := p.specificOperator(pos, ")"); return ok }) {
		return pos, false
	}
	if p.lookahead(func() bool { _, _, ok := p.specificOperator(pos, "]]"); return ok }) {
		return pos, false
	}
	_, next, ok := p.anyToken(pos)
	return next, ok
}
