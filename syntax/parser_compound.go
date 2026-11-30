package syntax

// This file ports src/parser/peg.rs of brush-parser.
//
// It holds the rules of the compound commands and of function definitions.
// parser_peg.go says how the rules are ported.

// compoundCommand parses a compound command. The arithmetic command, the
// coprocess, the arithmetic for loop and the extended test are syntax that
// sh does not have.
//
//	pub(crate) rule compound_command() -> ast::CompoundCommand =
//	    non_posix_extensions_enabled() a:arithmetic_command() { ast::CompoundCommand::Arithmetic(a) } /
//	    non_posix_extensions_enabled() c:coproc_clause() { ast::CompoundCommand::Coprocess(c) } /
//	    b:brace_group() { ast::CompoundCommand::BraceGroup(b) } /
//	    s:subshell() { ast::CompoundCommand::Subshell(s) } /
//	    f:for_clause() { ast::CompoundCommand::ForClause(f) } /
//	    c:case_clause() { ast::CompoundCommand::CaseClause(c) } /
//	    i:if_clause() { ast::CompoundCommand::IfClause(i) } /
//	    w:while_clause() { ast::CompoundCommand::WhileClause(w) } /
//	    u:until_clause() { ast::CompoundCommand::UntilClause(u) } /
//	    non_posix_extensions_enabled() c:arithmetic_for_clause() { ast::CompoundCommand::ArithmeticForClause(c) } /
//	    non_posix_extensions_enabled() c:extended_test_command() { ast::CompoundCommand::ExtendedTest(c) } /
//	    expected!("compound command")
func (p *tokenParser) compoundCommand(pos int) (CompoundCommand, int, bool) {
	if p.nonPosixExtensionsEnabled(pos) {
		if a, next, ok := p.arithmeticCommand(pos); ok {
			return &CompoundCommandArithmetic{Command: a}, next, true
		}
	}
	if p.nonPosixExtensionsEnabled(pos) {
		if c, next, ok := p.coprocClause(pos); ok {
			return &CompoundCommandCoprocess{Command: c}, next, true
		}
	}
	if b, next, ok := p.braceGroup(pos); ok {
		return &CompoundCommandBraceGroup{Command: b}, next, true
	}
	if s, next, ok := p.subshell(pos); ok {
		return &CompoundCommandSubshell{Command: s}, next, true
	}
	if f, next, ok := p.forClause(pos); ok {
		return &CompoundCommandForClause{Command: f}, next, true
	}
	if f, next, ok := p.loopClause(pos, "select"); ok {
		return &CompoundCommandSelectClause{Command: f}, next, true
	}
	if c, next, ok := p.caseClause(pos); ok {
		return &CompoundCommandCaseClause{Command: c}, next, true
	}
	if i, next, ok := p.ifClause(pos); ok {
		return &CompoundCommandIfClause{Command: i}, next, true
	}
	if w, next, ok := p.whileClause(pos); ok {
		return &CompoundCommandWhileClause{Command: w}, next, true
	}
	if u, next, ok := p.untilClause(pos); ok {
		return &CompoundCommandUntilClause{Command: u}, next, true
	}
	if p.nonPosixExtensionsEnabled(pos) {
		if c, next, ok := p.arithmeticForClause(pos); ok {
			return &CompoundCommandArithmeticForClause{Command: c}, next, true
		}
	}
	if p.nonPosixExtensionsEnabled(pos) {
		if c, next, ok := p.extendedTestCommand(pos); ok {
			return &CompoundCommandExtendedTest{Command: c}, next, true
		}
	}
	p.fail(pos)
	return nil, pos, false
}

// arithmeticCommand parses an arithmetic command, such as ((x+1)). As in
// bash, the two opening parentheses must touch, and so must the two closing
// ones. Otherwise, as in "( (cmd) )", the rule does not match, and the text
// is read as nested subshells.
//
//	pub(crate) rule arithmetic_command() -> ast::ArithmeticCommand =
//	    start:specific_operator("(") open:specific_operator("(") expr:arithmetic_expression() close:specific_operator(")") end:specific_operator(")") {?
//	        if !locations_are_contiguous(start.location(), open.location())
//	            || !locations_are_contiguous(close.location(), end.location())
//	        {
//	            return Err("arithmetic command");
//	        }
//	        ...
//	    }
func (p *tokenParser) arithmeticCommand(pos int) (ArithmeticCommand, int, bool) {
	start, next, ok := p.specificOperator(pos, "(")
	if !ok {
		return ArithmeticCommand{}, pos, false
	}
	open, next, ok := p.specificOperator(next, "(")
	if !ok {
		return ArithmeticCommand{}, pos, false
	}
	expr, next := p.arithmeticExpression(next)
	closing, next, ok := p.specificOperator(next, ")")
	if !ok {
		return ArithmeticCommand{}, pos, false
	}
	end, next, ok := p.specificOperator(next, ")")
	if !ok {
		return ArithmeticCommand{}, pos, false
	}
	if !locationsAreContiguous(start.Location(), open.Location()) ||
		!locationsAreContiguous(closing.Location(), end.Location()) {
		p.fail(next)
		return ArithmeticCommand{}, pos, false
	}
	return ArithmeticCommand{
		Expr: expr,
		Text: p.textBetween(open, closing, expr.Value),
		Loc:  spanWithin(start.Location(), end.Location()),
	}, next, true
}

// arithmeticExpression parses the tokens of an arithmetic expression, and
// returns their text. It always matches.
//
//	pub(crate) rule arithmetic_expression() -> ast::UnexpandedArithmeticExpr =
//	    raw_expr:$(arithmetic_expression_piece()*) { ast::UnexpandedArithmeticExpr { value: raw_expr } }
func (p *tokenParser) arithmeticExpression(pos int) (UnexpandedArithmeticExpr, int) {
	start := pos
	for {
		next, ok := p.arithmeticExpressionPiece(pos)
		if !ok {
			break
		}
		pos = next
	}
	return UnexpandedArithmeticExpr{Value: p.slice(start, pos)}, pos
}

// arithmeticExpressionPiece parses an expression in parentheses, or one
// token. The token is not the end of the whole expression, and not a ")"
// that has no "(" before it. Such a ")" can show that the text is not an
// arithmetic expression at all, so that the parser backtracks and reads a
// subshell.
//
//	rule arithmetic_expression_piece() =
//	    specific_operator("(") (!specific_operator(")") arithmetic_expression_piece())* specific_operator(")") {} /
//	    !arithmetic_end() !specific_operator(")") [_] {}
//
// brush runs the rule again each time that the parser comes back to an
// index, and so takes time that doubles with each "(" that it cannot match.
// The port keeps the result for each index (W25). On a second call at the
// same index, it records the failures that the first call recorded, so that
// the error of a parse stays at the token where brush reports it.
func (p *tokenParser) arithmeticExpressionPiece(pos int) (int, bool) {
	if c, ok := p.pieceCache[pos]; ok {
		if c.failPos >= 0 {
			p.fail(c.failPos)
		}
		return c.end, c.ok
	}
	// Run the rule as if no lookahead were around it, to learn every
	// failure that it records, and then record them as the caller would.
	savedMax, savedSuppress := p.maxErrPos, p.suppressFail
	p.maxErrPos, p.suppressFail = -1, 0
	end, ok := p.arithmeticExpressionPieceUncached(pos)
	failPos := p.maxErrPos
	p.maxErrPos, p.suppressFail = savedMax, savedSuppress
	if failPos >= 0 {
		p.fail(failPos)
	}
	if p.pieceCache == nil {
		p.pieceCache = make(map[int]cachedPiece)
	}
	p.pieceCache[pos] = cachedPiece{end: end, ok: ok, failPos: failPos}
	return end, ok
}

// arithmeticExpressionPieceUncached is the body of
// arithmeticExpressionPiece, without the cache.
func (p *tokenParser) arithmeticExpressionPieceUncached(pos int) (int, bool) {
	if _, next, ok := p.specificOperator(pos, "("); ok {
		for {
			if p.lookahead(func() bool { _, _, ok := p.specificOperator(next, ")"); return ok }) {
				break
			}
			end, ok := p.arithmeticExpressionPiece(next)
			if !ok {
				break
			}
			next = end
		}
		if _, end, ok := p.specificOperator(next, ")"); ok {
			return end, true
		}
	}
	if p.lookahead(func() bool { _, ok := p.arithmeticEnd(pos); return ok }) {
		return pos, false
	}
	if p.lookahead(func() bool { _, _, ok := p.specificOperator(pos, ")"); return ok }) {
		return pos, false
	}
	_, next, ok := p.anyToken(pos)
	return next, ok
}

// arithmeticForExpression parses an expression in the header of an
// arithmetic for loop. The tokenizer reads ";;" as one operator, so the
// expression stops before ";;" too. It always matches.
//
//	rule arithmetic_for_expression() -> ast::UnexpandedArithmeticExpr =
//	    raw_expr:$((!specific_operator(";;") arithmetic_expression_piece())*) { ast::UnexpandedArithmeticExpr { value: raw_expr } }
func (p *tokenParser) arithmeticForExpression(pos int) (UnexpandedArithmeticExpr, int) {
	start := pos
	for {
		at := pos
		if p.lookahead(func() bool { _, _, ok := p.specificOperator(at, ";;"); return ok }) {
			break
		}
		next, ok := p.arithmeticExpressionPiece(pos)
		if !ok {
			break
		}
		pos = next
	}
	return UnexpandedArithmeticExpr{Value: p.slice(start, pos)}, pos
}

// arithmeticEnd parses the end of an arithmetic expression: "))", or the ";"
// of an arithmetic for loop.
//
//	rule arithmetic_end() -> () =
//	    specific_operator(")") specific_operator(")") {} /
//	    specific_operator(";") {}
func (p *tokenParser) arithmeticEnd(pos int) (int, bool) {
	if _, next, ok := p.specificOperator(pos, ")"); ok {
		if _, end, ok := p.specificOperator(next, ")"); ok {
			return end, true
		}
	}
	_, next, ok := p.specificOperator(pos, ";")
	return next, ok
}

// subshell parses a list in parentheses.
//
//	rule subshell() -> ast::SubshellCommand =
//	    start:specific_operator("(") list:compound_list() end:specific_operator(")") {
//	        let loc = SourceSpan::within(start.location(), end.location());
//	        ast::SubshellCommand { list, loc }
//	    }
func (p *tokenParser) subshell(pos int) (SubshellCommand, int, bool) {
	start, next, ok := p.specificOperator(pos, "(")
	if !ok {
		return SubshellCommand{}, pos, false
	}
	list, next, ok := p.compoundList(next)
	if !ok {
		return SubshellCommand{}, pos, false
	}
	end, next, ok := p.specificOperator(next, ")")
	if !ok {
		return SubshellCommand{}, pos, false
	}
	return SubshellCommand{List: list, Loc: spanWithin(start.Location(), end.Location())}, next, true
}

// forClause parses a for loop over words.
//
//	rule for_clause() -> ast::ForClauseCommand =
//	    s:specific_word("for") n:name() linebreak() _in() w:wordlist()? sequential_sep() d:do_group() {
//	        ...
//	        ast::ForClauseCommand { variable_name: n.to_owned(), values: w, body: d, loc }
//	    } /
//	    s:specific_word("for") n:name() sequential_sep()? d:do_group() {
//	        ...
//	        ast::ForClauseCommand { variable_name: n.to_owned(), values: None, body: d, loc }
//	    }
func (p *tokenParser) forClause(pos int) (ForClauseCommand, int, bool) {
	return p.loopClause(pos, "for")
}

// loopClause parses a loop over words that starts with the reserved word
// keyword: the for loop of forClause, or a select command, whose syntax is
// the same. brush-parser has no select, and the port departs from it here.
func (p *tokenParser) loopClause(pos int, keyword string) (ForClauseCommand, int, bool) {
	withIn := func() (ForClauseCommand, int, bool) {
		s, next, ok := p.specificWord(pos, keyword)
		if !ok {
			return ForClauseCommand{}, pos, false
		}
		n, next, ok := p.name(next)
		if !ok {
			return ForClauseCommand{}, pos, false
		}
		next, ok = p.in(p.linebreak(next))
		if !ok {
			return ForClauseCommand{}, pos, false
		}
		w, end, ok := p.wordlist(next)
		if ok {
			next = end
		} else {
			// bash runs the loop over no words after an "in" with none.
			// brush reads no list, and runs it over the positional
			// parameters. The port departs from it here.
			w = []Word{}
		}
		next, ok = p.sequentialSep(next)
		if !ok {
			return ForClauseCommand{}, pos, false
		}
		d, next, ok := p.loopBody(next)
		if !ok {
			return ForClauseCommand{}, pos, false
		}
		return ForClauseCommand{VariableName: n, Values: w, Body: d, Loc: spanWithin(s.Location(), d.Loc)}, next, true
	}
	if c, next, ok := withIn(); ok {
		return c, next, true
	}
	s, next, ok := p.specificWord(pos, keyword)
	if !ok {
		return ForClauseCommand{}, pos, false
	}
	n, next, ok := p.name(next)
	if !ok {
		return ForClauseCommand{}, pos, false
	}
	if end, ok := p.sequentialSep(next); ok {
		next = end
	}
	d, next, ok := p.loopBody(next)
	if !ok {
		return ForClauseCommand{}, pos, false
	}
	return ForClauseCommand{VariableName: n, Body: d, Loc: spanWithin(s.Location(), d.Loc)}, next, true
}

// loopBody parses the body of a for loop or of a select command: a do
// group, or a brace group, which bash takes too. brush takes a do group
// only, and the port departs from it here.
func (p *tokenParser) loopBody(pos int) (DoGroupCommand, int, bool) {
	if body, next, ok := p.doGroup(pos); ok {
		return body, next, true
	}
	if body, next, ok := p.braceGroup(pos); ok {
		return DoGroupCommand(body), next, true
	}
	return DoGroupCommand{}, pos, false
}

// arithmeticForClause parses an arithmetic for loop, such as
// "for ((i=0; i<3; i++)); do x; done".
//
//	rule arithmetic_for_clause() -> ast::ArithmeticForClauseCommand =
//	    s:specific_word("for")
//	    specific_operator("(") specific_operator("(")
//	        initializer:arithmetic_for_expression()?
//	        condition:arithmetic_for_condition()
//	        updater:arithmetic_for_expression()?
//	    specific_operator(")") specific_operator(")")
//	    body:arithmetic_for_body() {
//	        ...
//	    }
func (p *tokenParser) arithmeticForClause(pos int) (ArithmeticForClauseCommand, int, bool) {
	s, next, ok := p.specificWord(pos, "for")
	if !ok {
		return ArithmeticForClauseCommand{}, pos, false
	}
	// bash reads the two "(" as one token "((" only when they touch, and
	// reports a syntax error at the first "(" otherwise, as in "for()".
	// brush reads them as two tokens, and fails later. The port departs
	// from it here.
	if next+1 >= len(p.tokens) || p.tokens[next].Str() != "(" || p.tokens[next+1].Str() != "(" ||
		!locationsAreContiguous(p.tokens[next].Location(), p.tokens[next+1].Location()) {
		p.fail(next)
		return ArithmeticForClauseCommand{}, pos, false
	}
	var open Token
	for range 2 {
		if open, next, ok = p.specificOperator(next, "("); !ok {
			return ArithmeticForClauseCommand{}, pos, false
		}
	}
	first := next
	// arithmetic_for_expression always matches, so the option is always
	// Some.
	initializer, next := p.arithmeticForExpression(next)
	condition, next, ok := p.arithmeticForCondition(next)
	if !ok {
		p.checkArithForHeader(s, open, first)
		return ArithmeticForClauseCommand{}, pos, false
	}
	updater, next := p.arithmeticForExpression(next)
	closing := next
	for range 2 {
		if _, next, ok = p.specificOperator(next, ")"); !ok {
			p.checkArithForHeader(s, open, first)
			return ArithmeticForClauseCommand{}, pos, false
		}
	}
	body, next, ok := p.arithmeticForBody(next)
	if !ok {
		return ArithmeticForClauseCommand{}, pos, false
	}
	return ArithmeticForClauseCommand{
		Initializer: &initializer,
		Condition:   condition,
		Updater:     &updater,
		Text:        p.textBetween(open, p.tokens[closing], p.slice(first, closing)),
		Body:        body,
		Loc:         spanWithin(s.Location(), body.Loc),
	}, next, true
}

// checkArithForHeader keeps the error of a header of an arithmetic for loop
// that does not hold three expressions, from the token first after "((" to
// the "))" that closes it. bash counts the expressions between the ";" that
// are not in parentheses. The word for is forWord, and the second "(" is
// open. A header with no "))" stays an error of brush.
func (p *tokenParser) checkArithForHeader(forWord, open Token, first int) {
	if p.arithForErr != nil {
		return
	}
	depth, count := 0, 1
	for i := first; i < len(p.tokens); i++ {
		op, ok := p.tokens[i].(OperatorToken)
		if !ok {
			continue
		}
		switch op.Text {
		case "(":
			depth++
		case ")":
			if depth > 0 {
				depth--
				continue
			}
			if i+1 >= len(p.tokens) || p.tokens[i+1].Str() != ")" || count == 3 {
				return
			}
			text := p.textBetween(open, op, p.slice(first, i))
			if text == "" {
				text = p.slice(first, i)
			}
			p.arithForErr = &ErrArithForExpressions{Count: count, Text: text, Position: forWord.Location().Start}
			return
		case ";":
			if depth == 0 {
				count++
			}
		case ";;":
			if depth == 0 {
				count += 2
			}
		}
	}
}

// arithmeticForCondition parses the condition of an arithmetic for loop,
// with the ";" on each side of it. When the condition is empty and no space
// is between the two ";", the tokenizer reads them as one ";;".
//
//	rule arithmetic_for_condition() -> Option<ast::UnexpandedArithmeticExpr> =
//	    specific_operator(";") condition:arithmetic_expression()? specific_operator(";") { condition } /
//	    specific_operator(";;") { Some(ast::UnexpandedArithmeticExpr { value: String::new() }) }
func (p *tokenParser) arithmeticForCondition(pos int) (*UnexpandedArithmeticExpr, int, bool) {
	if _, next, ok := p.specificOperator(pos, ";"); ok {
		// arithmetic_expression always matches, so the option is always
		// Some.
		condition, next := p.arithmeticExpression(next)
		if _, end, ok := p.specificOperator(next, ";"); ok {
			return &condition, end, true
		}
	}
	if _, next, ok := p.specificOperator(pos, ";;"); ok {
		return &UnexpandedArithmeticExpr{}, next, true
	}
	return nil, pos, false
}

// arithmeticForBody parses the body of an arithmetic for loop: a do group,
// or a brace group. As in bash, a brace group can come after a separator
// too. brush takes it only right after the header, and the port departs
// from it here.
//
//	rule arithmetic_for_body() -> ast::DoGroupCommand =
//	    sequential_sep()? body:do_group() { body } /
//	    body:brace_group() { ast::DoGroupCommand { list: body.list, loc: body.loc } }
func (p *tokenParser) arithmeticForBody(pos int) (DoGroupCommand, int, bool) {
	next := pos
	if end, ok := p.sequentialSep(pos); ok {
		next = end
	}
	if body, next, ok := p.loopBody(next); ok {
		return body, next, true
	}
	if body, next, ok := p.braceGroup(pos); ok {
		return DoGroupCommand(body), next, true
	}
	return DoGroupCommand{}, pos, false
}

// name parses a word, and returns its text.
//
//	rule name() -> &'input str =
//	    w:[Token::Word(_, _)] { w.to_str() }
func (p *tokenParser) name(pos int) (string, int, bool) {
	w, next, ok := p.word(pos)
	if !ok {
		return "", pos, false
	}
	return w.Str(), next, true
}

// in parses the word in.
//
//	rule _in() -> () =
//	    specific_word("in") { }
func (p *tokenParser) in(pos int) (int, bool) {
	_, next, ok := p.specificWord(pos, "in")
	return next, ok
}

// wordlist parses one or more words.
//
//	rule wordlist() -> Vec<ast::Word> =
//	    (w:word() { ast::Word::from(w) })+
func (p *tokenParser) wordlist(pos int) ([]Word, int, bool) {
	var words []Word
	for {
		w, next, ok := p.procSubstWordAlone(pos)
		if !ok {
			w, next, ok = p.word(pos)
		}
		if !ok {
			break
		}
		words = append(words, wordFromToken(w))
		pos = next
	}
	return words, pos, len(words) > 0
}

// caseClause parses a case command.
//
//	pub(crate) rule case_clause() -> ast::CaseClauseCommand =
//	    start:specific_word("case") w:word() linebreak() _in() linebreak() first_items:case_item()* last_item:case_item_ns()? end:specific_word("esac") {
//	        ...
//	    }
func (p *tokenParser) caseClause(pos int) (CaseClauseCommand, int, bool) {
	start, next, ok := p.specificWord(pos, "case")
	if !ok {
		return CaseClauseCommand{}, pos, false
	}
	w, next, ok := p.procSubstWordAlone(next)
	if !ok {
		w, next, ok = p.word(next)
	}
	if !ok {
		return CaseClauseCommand{}, pos, false
	}
	next, ok = p.in(p.linebreak(next))
	if !ok {
		return CaseClauseCommand{}, pos, false
	}
	next = p.linebreak(next)
	var cases []CaseItem
	for {
		item, end, ok := p.caseItem(next)
		if !ok {
			break
		}
		cases = append(cases, item)
		next = end
	}
	if item, end, ok := p.caseItemNs(next); ok {
		cases = append(cases, item)
		next = end
	}
	end, next, ok := p.specificWord(next, "esac")
	if !ok {
		return CaseClauseCommand{}, pos, false
	}
	return CaseClauseCommand{
		Value: wordFromToken(w),
		Cases: cases,
		Loc:   spanWithin(start.Location(), end.Location()),
	}, next, true
}

// casePatterns parses the start of an item of a case command: an optional
// "(", the patterns, and ")". It returns the location of the start of the
// item, and false as its second result when the location is not known.
//
// It holds the part that the rules case_item_ns and case_item share. Each
// of their alternatives starts with it. The rules have no effect but the
// failures that they record, and a rule records the same failures each time
// it runs at the same index. So to parse the part once gives the same result
// as to parse it again for each alternative.
//
//	s:specific_operator("(")? p:pattern() specific_operator(")")
func (p *tokenParser) casePatterns(pos int) ([]Word, *Span, int, bool) {
	var start *Span
	next := pos
	if s, end, ok := p.specificOperator(pos, "("); ok {
		loc := s.Location()
		start = &loc
		next = end
	}
	if start == nil && next < len(p.tokens) {
		// The port departs from brush here. Without a "(" before it, bash
		// reads esac as the end of the case, and not as a pattern, so
		// "case x in esac) ;; esac" is a syntax error at the ")". The
		// words after it are not read as patterns, and "esac|in)" is a
		// syntax error at the in. brush reads esac as a pattern.
		if w, ok := p.tokens[next].(WordToken); ok && w.Text == "esac" {
			return nil, nil, pos, false
		}
	}
	patterns, next, ok := p.pattern(next)
	if !ok {
		return nil, nil, pos, false
	}
	if start == nil {
		start = patterns[0].Loc
	}
	_, next, ok = p.specificOperator(next, ")")
	if !ok {
		return nil, nil, pos, false
	}
	return patterns, start, next, true
}

// optSpanWithin returns the span from the start of start to the end of end,
// or nil when one of the two is nil. It ports maybe_location of src/ast.rs.
func optSpanWithin(start *Span, end *Span) *Span {
	if start == nil || end == nil {
		return nil
	}
	loc := spanWithin(*start, *end)
	return &loc
}

// caseItemNs parses the last item of a case command, which has no ";;"
// after it.
//
//	pub(crate) rule case_item_ns() -> ast::CaseItem =
//	    s:specific_operator("(")? p:pattern() specific_operator(")") c:compound_list() {
//	        let start = s.map(Token::location).or_else(|| p.first().and_then(|w| w.loc.as_ref()));
//	        let end = c.location();
//	        let loc = maybe_location(start, end.as_ref());
//	        ast::CaseItem { patterns: p, cmd: Some(c), post_action: ast::CaseItemPostAction::ExitCase, loc }
//	    } /
//	    s:specific_operator("(")? p:pattern() e:specific_operator(")") linebreak() {
//	        let start = s.map(Token::location).or_else(|| p.first().and_then(|w| w.loc.as_ref()));
//	        let end = Some(e.location());
//	        let loc = maybe_location(start, end);
//	        ast::CaseItem { patterns: p, cmd: None, post_action: ast::CaseItemPostAction::ExitCase, loc }
//	    }
func (p *tokenParser) caseItemNs(pos int) (CaseItem, int, bool) {
	patterns, start, next, ok := p.casePatterns(pos)
	if !ok {
		return CaseItem{}, pos, false
	}
	if c, end, ok := p.compoundList(next); ok {
		var endLoc *Span
		if loc, ok := c.Location(); ok {
			endLoc = &loc
		}
		return CaseItem{
			Patterns:   patterns,
			Cmd:        &c,
			PostAction: CaseItemPostActionExitCase,
			Loc:        optSpanWithin(start, endLoc),
		}, end, true
	}
	// The ")" is the token before next.
	e := p.tokens[next-1].Location()
	return CaseItem{
		Patterns:   patterns,
		PostAction: CaseItemPostActionExitCase,
		Loc:        optSpanWithin(start, &e),
	}, p.linebreak(next), true
}

// caseItem parses an item of a case command, with the ";;", ";;&" or ";&"
// after it.
//
//	pub(crate) rule case_item() -> ast::CaseItem =
//	    s:specific_operator("(")? p:pattern() specific_operator(")") linebreak() post_action:case_item_post_action() linebreak() {
//	        let start = s.map(Token::location).or_else(|| p.first().and_then(|w| w.loc.as_ref()));
//	        let end = Some(post_action.1);
//	        let loc = maybe_location(start, end);
//	        ast::CaseItem { patterns: p, cmd: None, post_action: post_action.0, loc }
//	    } /
//	    s:specific_operator("(")? p:pattern() specific_operator(")") c:compound_list() post_action:case_item_post_action() linebreak() {
//	        let start = s.map(Token::location).or_else(|| p.first().and_then(|w| w.loc.as_ref()));
//	        let end = Some(post_action.1);
//	        let loc = maybe_location(start, end);
//	        ast::CaseItem { patterns: p, cmd: Some(c), post_action: post_action.0, loc }
//	    }
func (p *tokenParser) caseItem(pos int) (CaseItem, int, bool) {
	patterns, start, next, ok := p.casePatterns(pos)
	if !ok {
		return CaseItem{}, pos, false
	}
	if action, endLoc, end, ok := p.caseItemPostAction(p.linebreak(next)); ok {
		return CaseItem{
			Patterns:   patterns,
			PostAction: action,
			Loc:        optSpanWithin(start, &endLoc),
		}, p.linebreak(end), true
	}
	c, next, ok := p.compoundList(next)
	if !ok {
		return CaseItem{}, pos, false
	}
	action, endLoc, next, ok := p.caseItemPostAction(next)
	if !ok {
		return CaseItem{}, pos, false
	}
	return CaseItem{
		Patterns:   patterns,
		Cmd:        &c,
		PostAction: action,
		Loc:        optSpanWithin(start, &endLoc),
	}, p.linebreak(next), true
}

// caseItemPostAction parses the operator after an item of a case command,
// and returns what it does and its location. ";;&" and ";&" are syntax that
// sh does not have.
//
//	rule case_item_post_action() -> (ast::CaseItemPostAction, &'input SourceSpan)  =
//	    s:specific_operator(";;") {
//	        (ast::CaseItemPostAction::ExitCase, s.location())
//	    } /
//	    non_posix_extensions_enabled() s:specific_operator(";;&") {
//	        (ast::CaseItemPostAction::ContinueEvaluatingCases, s.location())
//	    } /
//	    non_posix_extensions_enabled() s:specific_operator(";&") {
//	        (ast::CaseItemPostAction::UnconditionallyExecuteNextCaseItem, s.location())
//	    }
func (p *tokenParser) caseItemPostAction(pos int) (CaseItemPostAction, Span, int, bool) {
	if s, next, ok := p.specificOperator(pos, ";;"); ok {
		return CaseItemPostActionExitCase, s.Location(), next, true
	}
	if p.nonPosixExtensionsEnabled(pos) {
		if s, next, ok := p.specificOperator(pos, ";;&"); ok {
			return CaseItemPostActionContinueEvaluatingCases, s.Location(), next, true
		}
	}
	if p.nonPosixExtensionsEnabled(pos) {
		if s, next, ok := p.specificOperator(pos, ";&"); ok {
			return CaseItemPostActionUnconditionallyExecuteNextCaseItem, s.Location(), next, true
		}
	}
	return 0, Span{}, pos, false
}

// pattern parses words separated by |.
//
//	rule pattern() -> Vec<ast::Word> =
//	    (w:word() { ast::Word::from(w) }) ++ specific_operator("|")
func (p *tokenParser) pattern(pos int) ([]Word, int, bool) {
	var words []Word
	for {
		next := pos
		if len(words) > 0 {
			_, end, ok := p.specificOperator(pos, "|")
			if !ok {
				break
			}
			next = end
		}
		w, end, ok := p.word(next)
		if !ok {
			break
		}
		words = append(words, wordFromToken(w))
		pos = end
	}
	return words, pos, len(words) > 0
}

// ifClause parses an if command.
//
//	rule if_clause() -> ast::IfClauseCommand =
//	    s:specific_word("if") condition:compound_list() specific_word("then") then:compound_list() elses:else_part()? e:specific_word("fi") {
//	        ...
//	    }
func (p *tokenParser) ifClause(pos int) (IfClauseCommand, int, bool) {
	s, next, ok := p.specificWord(pos, "if")
	if !ok {
		return IfClauseCommand{}, pos, false
	}
	condition, next, ok := p.compoundList(next)
	if !ok {
		return IfClauseCommand{}, pos, false
	}
	if _, next, ok = p.specificWord(next, "then"); !ok {
		return IfClauseCommand{}, pos, false
	}
	then, next, ok := p.compoundList(next)
	if !ok {
		return IfClauseCommand{}, pos, false
	}
	elses, end, ok := p.elsePart(next)
	if ok {
		next = end
	}
	e, next, ok := p.specificWord(next, "fi")
	if !ok {
		return IfClauseCommand{}, pos, false
	}
	return IfClauseCommand{
		Condition: condition,
		Then:      then,
		Elses:     elses,
		Loc:       spanWithin(s.Location(), e.Location()),
	}, next, true
}

// elsePart parses the elif and else parts of an if command.
//
//	rule else_part() -> Vec<ast::ElseClause> =
//	    cs:_conditional_else_part()+ u:_unconditional_else_part()? {
//	        ...
//	    } /
//	    e:_unconditional_else_part() { vec![e] }
func (p *tokenParser) elsePart(pos int) ([]ElseClause, int, bool) {
	var parts []ElseClause
	next := pos
	for {
		c, end, ok := p.conditionalElsePart(next)
		if !ok {
			break
		}
		parts = append(parts, c)
		next = end
	}
	if len(parts) > 0 {
		if u, end, ok := p.unconditionalElsePart(next); ok {
			parts = append(parts, u)
			next = end
		}
		return parts, next, true
	}
	if e, end, ok := p.unconditionalElsePart(pos); ok {
		return []ElseClause{e}, end, true
	}
	return nil, pos, false
}

// conditionalElsePart parses an elif part.
//
//	rule _conditional_else_part() -> ast::ElseClause =
//	    specific_word("elif") condition:compound_list() specific_word("then") body:compound_list() {
//	        ast::ElseClause { condition: Some(condition), body }
//	    }
func (p *tokenParser) conditionalElsePart(pos int) (ElseClause, int, bool) {
	_, next, ok := p.specificWord(pos, "elif")
	if !ok {
		return ElseClause{}, pos, false
	}
	condition, next, ok := p.compoundList(next)
	if !ok {
		return ElseClause{}, pos, false
	}
	if _, next, ok = p.specificWord(next, "then"); !ok {
		return ElseClause{}, pos, false
	}
	body, next, ok := p.compoundList(next)
	if !ok {
		return ElseClause{}, pos, false
	}
	return ElseClause{Condition: &condition, Body: body}, next, true
}

// unconditionalElsePart parses an else part.
//
//	rule _unconditional_else_part() -> ast::ElseClause =
//	    specific_word("else") body:compound_list() {
//	        ast::ElseClause { condition: None, body }
//	     }
func (p *tokenParser) unconditionalElsePart(pos int) (ElseClause, int, bool) {
	_, next, ok := p.specificWord(pos, "else")
	if !ok {
		return ElseClause{}, pos, false
	}
	body, next, ok := p.compoundList(next)
	if !ok {
		return ElseClause{}, pos, false
	}
	return ElseClause{Body: body}, next, true
}

// whileClause parses a while loop.
//
//	rule while_clause() -> ast::WhileOrUntilClauseCommand =
//	    s:specific_word("while") c:compound_list() d:do_group() {
//	        ...
//	    }
func (p *tokenParser) whileClause(pos int) (WhileOrUntilClauseCommand, int, bool) {
	return p.whileOrUntilClause(pos, "while")
}

// untilClause parses an until loop.
//
//	rule until_clause() -> ast::WhileOrUntilClauseCommand =
//	    s:specific_word("until") c:compound_list() d:do_group() {
//	        ...
//	    }
func (p *tokenParser) untilClause(pos int) (WhileOrUntilClauseCommand, int, bool) {
	return p.whileOrUntilClause(pos, "until")
}

// whileOrUntilClause parses a loop that starts with the word keyword, which
// is while or until.
func (p *tokenParser) whileOrUntilClause(pos int, keyword string) (WhileOrUntilClauseCommand, int, bool) {
	s, next, ok := p.specificWord(pos, keyword)
	if !ok {
		return WhileOrUntilClauseCommand{}, pos, false
	}
	c, next, ok := p.compoundList(next)
	if !ok {
		return WhileOrUntilClauseCommand{}, pos, false
	}
	d, next, ok := p.doGroup(next)
	if !ok {
		return WhileOrUntilClauseCommand{}, pos, false
	}
	return WhileOrUntilClauseCommand{Condition: c, Body: d, Loc: spanWithin(s.Location(), d.Loc)}, next, true
}

// coprocClause parses a coprocess, a bash extension.
//
//	rule coproc_clause() -> ast::CoprocessCommand =
//	    s:specific_word("coproc") linebreak() name:coproc_name()? body:command() {
//	        let start = s.location();
//	        let loc = body.location().unwrap_or_else(|| start.clone());
//
//	        ast::CoprocessCommand { name, body: Box::new(body), loc: SourceSpan::within(start, &loc) }
//	    }
func (p *tokenParser) coprocClause(pos int) (CoprocessCommand, int, bool) {
	s, next, ok := p.specificWord(pos, "coproc")
	if !ok {
		return CoprocessCommand{}, pos, false
	}
	next = p.linebreak(next)
	var name *Word
	if w, end, ok := p.coprocName(next); ok {
		name = &w
		next = end
	}
	body, next, ok := p.command(next)
	if !ok {
		return CoprocessCommand{}, pos, false
	}
	loc, ok := body.Location()
	if !ok {
		loc = s.Location()
	}
	return CoprocessCommand{Name: name, Body: body, Loc: spanWithin(s.Location(), loc)}, next, true
}

// coprocName parses the name of a coprocess. A "{" or "(" that starts a
// compound command comes after it.
//
//	rule coproc_name() -> ast::Word =
//	    w:fname() linebreak() &(specific_word("{") / specific_operator("(")) {
//	        w
//	    }
func (p *tokenParser) coprocName(pos int) (Word, int, bool) {
	w, next, ok := p.fname(pos)
	if !ok {
		return Word{}, pos, false
	}
	next = p.linebreak(next)
	if !p.lookahead(func() bool {
		if _, _, ok := p.specificWord(next, "{"); ok {
			return true
		}
		_, _, ok := p.specificOperator(next, "(")
		return ok
	}) {
		return Word{}, pos, false
	}
	return w, next, true
}

// functionDefinition parses a function definition. Without the word
// function, the name cannot be a reserved word, as in bash, which rejects
// "for (){ :; }". With it, the name can be one: bash accepts
// "function for { :; }".
//
//	rule function_definition() -> ast::FunctionDefinition =
//	    specific_word("function") fname:fname() body:function_parens_and_body() {
//	        ast::FunctionDefinition { fname, body }
//	    } /
//	    fname:non_reserved_fname() body:function_parens_and_body() {
//	        ast::FunctionDefinition { fname, body }
//	    } /
//	    specific_word("function") fname:fname() linebreak() body:function_body() {
//	        ast::FunctionDefinition { fname, body }
//	    } /
//	    expected!("function definition")
func (p *tokenParser) functionDefinition(pos int) (FunctionDefinition, int, bool) {
	if _, next, ok := p.specificWord(pos, "function"); ok {
		if fname, next, ok := p.fname(next); ok {
			if body, next, ok := p.functionParensAndBody(next); ok {
				return FunctionDefinition{Name: fname, Body: body}, next, true
			}
		}
	}
	if fname, next, ok := p.nonReservedFname(pos); ok {
		if body, next, ok := p.functionParensAndBody(next); ok {
			return FunctionDefinition{Name: fname, Body: body}, next, true
		}
	}
	if fname, next, ok := p.procSubstFname(pos); ok {
		if body, next, ok := p.functionParensAndBody(next); ok {
			return FunctionDefinition{Name: fname, Body: body}, next, true
		}
	}
	if _, next, ok := p.specificWord(pos, "function"); ok {
		if fname, next, ok := p.fname(next); ok {
			if body, next, ok := p.functionBody(p.linebreak(next)); ok {
				return FunctionDefinition{Name: fname, Body: body}, next, true
			}
		}
	}
	p.fail(pos)
	return FunctionDefinition{}, pos, false
}

// functionParensAndBody parses "()" and the body of a function.
//
//	pub(crate) rule function_parens_and_body() -> ast::FunctionBody =
//	    specific_operator("(") specific_operator(")") linebreak() body:function_body() { body }
func (p *tokenParser) functionParensAndBody(pos int) (FunctionBody, int, bool) {
	_, next, ok := p.specificOperator(pos, "(")
	if !ok {
		return FunctionBody{}, pos, false
	}
	if _, next, ok = p.specificOperator(next, ")"); !ok {
		return FunctionBody{}, pos, false
	}
	body, next, ok := p.functionBody(p.linebreak(next))
	if !ok {
		return FunctionBody{}, pos, false
	}
	return body, next, true
}

// functionBody parses the body of a function: a compound command, as POSIX
// asks, and its redirections.
//
//	rule function_body() -> ast::FunctionBody =
//	    c:compound_command() r:redirect_list()? { ast::FunctionBody(c, r) }
func (p *tokenParser) functionBody(pos int) (FunctionBody, int, bool) {
	c, next, ok := p.compoundCommand(pos)
	if !ok {
		return FunctionBody{}, pos, false
	}
	body := FunctionBody{Command: c}
	if r, end, ok := p.redirectList(next); ok {
		body.Redirects = &r
		next = end
	}
	return body, next, true
}

// fname parses the name of a function. The name cannot end with "=", so
// that some assignments of declarations are not read as function
// definitions. A word that ends with "=" and is no name and "=", such as
// a pair of quotes and "=", is a name, as in bash, which reports it when it
// defines the function. brush rejects every such word, and the port departs
// from it.
//
//	rule fname() -> ast::Word =
//	    w:[Token::Word(word, l) if !word.ends_with('=')] { ast::Word::with_location(word, l) }
func (p *tokenParser) fname(pos int) (Word, int, bool) {
	if pos < len(p.tokens) {
		if w, ok := p.tokens[pos].(WordToken); ok && !isArrayNameEquals(w.Text, p.options) {
			return NewWordWithLocation(w.Text, w.Span), pos + 1, true
		}
	}
	p.fail(pos)
	return Word{}, pos, false
}

// nonReservedFname parses the name of a function that is not a reserved
// word.
//
//	rule non_reserved_fname() -> ast::Word =
//	    !reserved_word() w:fname() { w }
func (p *tokenParser) nonReservedFname(pos int) (Word, int, bool) {
	if p.lookahead(func() bool { _, _, ok := p.reservedWord(pos); return ok }) {
		return Word{}, pos, false
	}
	return p.fname(pos)
}

// procSubstFname parses a process substitution as the name of a function,
// as in "<(:) () { :; }". bash reads <(:) as a word there, and the shell
// rejects the name when it runs the definition. The name is the text of the
// input, so the rule matches only where that text is known. brush has no
// such rule.
func (p *tokenParser) procSubstFname(pos int) (Word, int, bool) {
	if p.text == "" {
		return Word{}, pos, false
	}
	p.suppressFail++
	_, _, end, ok := p.processSubstitution(pos)
	p.suppressFail--
	if !ok {
		return Word{}, pos, false
	}
	start, stop := p.tokens[pos].Location().Start, p.tokens[end-1].Location().End
	if start.Offset < 0 || stop.Offset > len(p.text) || start.Offset > stop.Offset {
		return Word{}, pos, false
	}
	return NewWordWithLocation(p.text[start.Offset:stop.Offset], Span{Start: start, End: stop}), end, true
}

// braceGroup parses a list in braces.
//
//	rule brace_group() -> ast::BraceGroupCommand =
//	    start:specific_word("{") list:compound_list() end:specific_word("}") {
//	        let loc = SourceSpan::within(start.location(), end.location());
//	        ast::BraceGroupCommand { list, loc }
//	    }
func (p *tokenParser) braceGroup(pos int) (BraceGroupCommand, int, bool) {
	start, next, ok := p.specificWord(pos, "{")
	if !ok {
		return BraceGroupCommand{}, pos, false
	}
	list, next, ok := p.compoundList(next)
	if !ok {
		return BraceGroupCommand{}, pos, false
	}
	end, next, ok := p.specificWord(next, "}")
	if !ok {
		return BraceGroupCommand{}, pos, false
	}
	return BraceGroupCommand{List: list, Loc: spanWithin(start.Location(), end.Location())}, next, true
}

// doGroup parses a list between do and done.
//
//	rule do_group() -> ast::DoGroupCommand =
//	    start:specific_word("do") list:compound_list() end:specific_word("done") {
//	        let loc = SourceSpan::within(start.location(), end.location());
//	        ast::DoGroupCommand { list, loc }
//	    }
func (p *tokenParser) doGroup(pos int) (DoGroupCommand, int, bool) {
	start, next, ok := p.specificWord(pos, "do")
	if !ok {
		return DoGroupCommand{}, pos, false
	}
	list, next, ok := p.compoundList(next)
	if !ok {
		return DoGroupCommand{}, pos, false
	}
	end, next, ok := p.specificWord(next, "done")
	if !ok {
		return DoGroupCommand{}, pos, false
	}
	return DoGroupCommand{List: list, Loc: spanWithin(start.Location(), end.Location())}, next, true
}
