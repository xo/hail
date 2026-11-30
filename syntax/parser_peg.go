package syntax

// This file ports src/parser/peg.rs of brush-parser.
//
// The grammar token_parser of brush is a PEG grammar over tokens, on the
// crate peg. Here it is a recursive descent parser written by hand. Each
// rule is a method of tokenParser with the name of the rule in Go style, and
// the text of the rule in its comment. The rule io_fd is not ported, because
// no rule uses it.
//
// A method takes the index of the token where the rule starts. It returns
// the value of the rule, the index after the tokens that it matched, and
// false when the rule does not match. It keeps the meaning of PEG:
//
//   - An ordered choice tries each alternative from the same index, and
//     takes the first that matches.
//   - A repetition matches as many times as it can, and never gives back a
//     match to let the rest of the sequence match.
//   - A lookahead, & or !, consumes no token.
//
// A rule that fails records the index of the token where it failed, as the
// crate peg does. The error of a parse is at the farthest index that a rule
// recorded. A rule inside a lookahead or inside quiet! records nothing. The
// rules of this grammar do not use the cache of the crate peg.
//
// The port departs from brush in one place here (W25). It keeps the result
// of arithmetic_expression_piece for each index of a token, in pieceCache.
// Without the cache, the time to fail on a run of "(" doubles with each
// "(". An arithmetic command and a subshell both start with "(", so the
// parser tries an arithmetic command at each "(". In it, the rule reads a
// "(" that does not close to the end of the input, fails, takes the "(" as
// one token, and then reads the same tokens again from the next one. The
// cache gives the same results and records the same failures, so the trees
// and the errors stay those of brush.
//
// The files parser_compound.go, parser_extended.go and parser_simple.go hold
// the rest of the rules. This file holds the rules of programs, lists and
// pipelines, and the rules that read single tokens.

import "strings"

// tokenParser parses a sequence of tokens with the grammar token_parser of
// brush.
type tokenParser struct {
	tokens  []Token
	options ParserOptions

	// maxErrPos is the farthest index of a token where a rule failed and
	// recorded the failure.
	maxErrPos int
	// suppressFail counts the lookaheads and quiet! blocks that the parser
	// is in. A failure records nothing while it is not 0.
	suppressFail int

	// pieceCache holds the result of arithmeticExpressionPiece for each
	// index of a token where it ran (W25).
	pieceCache map[int]cachedPiece

	// arrayBreaks holds the index of each operator that ends the value of
	// an assignment of an array before its ")", as the "&" of a=(x & y).
	// A syntax error there is an ErrParsingInArray. brush has no such
	// field.
	arrayBreaks []int
	// noArrays is true after the name of a command that takes no
	// assignment of an array (see cmdSuffix), and arrayRejects holds the
	// index of the "(" of each such assignment. brush has neither field.
	noArrays     bool
	arrayRejects []int
	// text is the input that the offsets of the tokens count, or "" when
	// it is not known, and inArray is true in the value of an assignment
	// of an array (see procSubstWord). brush has neither field.
	text    string
	inArray bool
	// arrayOpen is the position of the "(" of the first value of an array
	// that the tokens end in, before its ")" (ErrParsingAtEndOfInput). brush
	// has no such field.
	arrayOpen *Position
	// arithForErr is the error of the first header of an arithmetic for
	// loop that does not hold three expressions. brush has no such field.
	arithForErr *ErrArithForExpressions
	// condErr is the error of the first extended test command that does
	// not parse (checkCond). brush has no such field.
	condErr *ErrCondSyntax
}

// cachedPiece is the result of arithmeticExpressionPiece at one index of a
// token.
type cachedPiece struct {
	// end is the index after the piece.
	end int
	// ok is false when no piece matched.
	ok bool
	// failPos is the farthest index where the rule recorded a failure, or
	// -1 when it recorded none. A failure inside a lookahead of the rule
	// does not count.
	failPos int
}

// newTokenParser returns a parser of tokens with the options.
func newTokenParser(tokens []Token, options ParserOptions) *tokenParser {
	return &tokenParser{tokens: tokens, options: options}
}

// fail records a failure at the token index pos. It ports mark_failure of
// the crate peg.
func (p *tokenParser) fail(pos int) {
	if p.suppressFail == 0 && pos > p.maxErrPos {
		p.maxErrPos = pos
	}
}

// lookahead runs rule with the failures in it not recorded, as the
// lookaheads & and ! of the crate peg do. It returns what rule returns.
func (p *tokenParser) lookahead(rule func() bool) bool {
	p.suppressFail++
	ok := rule()
	p.suppressFail--
	return ok
}

// slice returns the text of the tokens from the index start to the index
// end. It puts one space between two tokens that have a space between them
// in the script. It ports parse_slice of the type Tokens, which the
// operator $() of the grammar calls.
func (p *tokenParser) slice(start, end int) string {
	var b strings.Builder
	prevEnd, hasPrev := 0, false
	for _, t := range p.tokens[start:end] {
		loc := t.Location()
		if hasPrev && loc.Start.Offset > prevEnd {
			b.WriteByte(' ')
		}
		b.WriteString(t.Str())
		prevEnd, hasPrev = loc.End.Offset, true
	}
	return b.String()
}

// textBetween returns the text of the input between the tokens open and
// closing, or "" when the parser does not know the input. The words of the
// text must be the words of value, which is the same text with its spaces
// made single. Otherwise, as after an alias, the offsets do not count the
// text, and textBetween returns "". brush has no such function.
func (p *tokenParser) textBetween(open, closing Token, value string) string {
	from, to := open.Location().End.Offset, closing.Location().Start.Offset
	if p.text == "" || from < 0 || to > len(p.text) || from > to {
		return ""
	}
	text := p.text[from:to]
	if strings.Join(strings.Fields(text), " ") != strings.Join(strings.Fields(value), " ") {
		return ""
	}
	return text
}

// locationsAreContiguous returns true if the token right starts where the
// token left ends.
func locationsAreContiguous(left, right Span) bool {
	return left.End.Offset == right.Start.Offset
}

// wordFromToken returns a word with the text and the location of the token
// t. It ports the implementation of From<&Token> for Word in src/ast.rs.
func wordFromToken(t Token) Word {
	return NewWordWithLocation(t.Str(), t.Location())
}

// program parses a whole program.
//
//	pub(crate) rule program() -> ast::Program =
//	    linebreak() c:complete_commands() linebreak() { ast::Program { complete_commands: c } } /
//	    linebreak() { ast::Program { complete_commands: vec![] } }
func (p *tokenParser) program(pos int) (Program, int, bool) {
	if c, end, ok := p.completeCommands(p.linebreak(pos)); ok {
		return Program{CompleteCommands: c}, p.linebreak(end), true
	}
	return Program{}, p.linebreak(pos), true
}

// completeCommands parses complete commands separated by new lines.
//
//	rule complete_commands() -> Vec<ast::CompleteCommand> =
//	    c:complete_command() ++ newline_list()
func (p *tokenParser) completeCommands(pos int) ([]CompleteCommand, int, bool) {
	var commands []CompleteCommand
	for {
		next := pos
		if len(commands) > 0 {
			end, ok := p.newlineList(pos)
			if !ok {
				break
			}
			next = end
		}
		c, end, ok := p.completeCommand(next)
		if !ok {
			break
		}
		commands = append(commands, c)
		pos = end
	}
	return commands, pos, len(commands) > 0
}

// completeCommand parses and-or lists separated by ";" or "&". The separator
// of the last one is ";" when it has none.
//
//	rule complete_command() -> ast::CompleteCommand =
//	    first:and_or() remainder:(s:separator_op() l:and_or() { (s, l) })* last_sep:separator_op()? {
//	        ...
//	    }
func (p *tokenParser) completeCommand(pos int) (CompleteCommand, int, bool) {
	first, pos, ok := p.andOr(pos)
	if !ok {
		return CompleteCommand{}, pos, false
	}
	// Each item gets its separator when the parser finds the next one.
	items := []CompoundListItem{{AndOrList: first}}
	for {
		s, next, ok := p.separatorOp(pos)
		if !ok {
			break
		}
		l, next, ok := p.andOr(next)
		if !ok {
			break
		}
		items[len(items)-1].Separator = s
		items = append(items, CompoundListItem{AndOrList: l})
		pos = next
	}
	last, next, ok := p.separatorOp(pos)
	if ok {
		pos = next
	} else {
		last = SeparatorOperatorSequence
	}
	items[len(items)-1].Separator = last
	return CompoundList{Items: items}, pos, true
}

// andOr parses pipelines joined by && and ||.
//
//	rule and_or() -> ast::AndOrList =
//	    first:pipeline() additional:_and_or_item()* { ast::AndOrList { first, additional } }
func (p *tokenParser) andOr(pos int) (AndOrList, int, bool) {
	first, pos, ok := p.pipeline(pos)
	if !ok {
		return AndOrList{}, pos, false
	}
	var additional []AndOr
	for {
		item, next, ok := p.andOrItem(pos)
		if !ok {
			break
		}
		additional = append(additional, item)
		pos = next
	}
	return AndOrList{First: first, Additional: additional}, pos, true
}

// andOrItem parses && or || and the pipeline after it.
//
//	rule _and_or_item() -> ast::AndOr =
//	    op:_and_or_op() linebreak() p:pipeline() { op(p) }
func (p *tokenParser) andOrItem(pos int) (AndOr, int, bool) {
	op, next, ok := p.andOrOp(pos)
	if !ok {
		return nil, pos, false
	}
	pipeline, next, ok := p.pipeline(p.linebreak(next))
	if !ok {
		return nil, pos, false
	}
	return NewAndOr(op, pipeline), next, true
}

// andOrOp parses && or ||.
//
//	rule _and_or_op() -> fn(ast::Pipeline) -> ast::AndOr =
//	    specific_operator("&&") { ast::AndOr::And } /
//	    specific_operator("||") { ast::AndOr::Or }
func (p *tokenParser) andOrOp(pos int) (PipelineOperator, int, bool) {
	if _, next, ok := p.specificOperator(pos, "&&"); ok {
		return PipelineOperatorAnd, next, true
	}
	if _, next, ok := p.specificOperator(pos, "||"); ok {
		return PipelineOperatorOr, next, true
	}
	return 0, pos, false
}

// pipeline parses a pipeline, with time and ! before it. A pipeline with
// none of the three parts does not match.
//
//	rule pipeline() -> ast::Pipeline =
//	    timed:pipeline_timed()? bang:bang()* seq:pipe_sequence() {?
//	        if timed.is_none() && bang.is_empty() && seq.is_empty() {
//	            Err("empty pipeline")
//	        } else {
//	            let invert = bang.len() % 2 == 1;
//	            Ok(ast::Pipeline { timed, bang: invert, seq })
//	        }
//	    }
func (p *tokenParser) pipeline(pos int) (Pipeline, int, bool) {
	start := pos
	// As in bash, and not in brush, time and ! come in any order and any
	// number, as in ! time cmd and time time -p cmd. One -p, or one --
	// after time, gives the format of POSIX to the one report.
	var timed PipelineTimed
	bangs := 0
	for {
		if t, next, ok := p.pipelineTimed(pos); ok {
			if _, posix := timed.(*PipelineTimedTimedWithPosixOutput); timed == nil || !posix && t.IsPosixOutput() {
				timed = t
			}
			pos = next
			continue
		}
		next, ok := p.bang(pos)
		if !ok {
			break
		}
		bangs++
		pos = next
	}
	seq, pos := p.pipeSequence(pos)
	if timed == nil && bangs == 0 && len(seq) == 0 {
		p.fail(pos)
		return Pipeline{}, start, false
	}
	return Pipeline{Timed: timed, Bang: bangs%2 == 1, Seq: seq}, pos, true
}

// pipelineTimed parses time, and -p after it.
//
//	rule pipeline_timed() -> ast::PipelineTimed =
//	    non_posix_extensions_enabled() s:specific_word("time") posix_output:specific_word("-p")? {
//	        ...
//	    }
func (p *tokenParser) pipelineTimed(pos int) (PipelineTimed, int, bool) {
	if !p.nonPosixExtensionsEnabled(pos) {
		return nil, pos, false
	}
	s, next, ok := p.specificWord(pos, "time")
	if !ok {
		return nil, pos, false
	}
	if e, end, ok := p.specificWord(next, "-p"); ok {
		loc := spanWithin(s.Location(), e.Location())
		if e, after, ok := p.specificWord(end, "--"); ok {
			loc, end = spanWithin(s.Location(), e.Location()), after
		}
		return &PipelineTimedTimedWithPosixOutput{Loc: loc}, end, true
	}
	if e, end, ok := p.specificWord(next, "--"); ok {
		// bash gives time -- the format of POSIX too.
		return &PipelineTimedTimedWithPosixOutput{Loc: spanWithin(s.Location(), e.Location())}, end, true
	}
	return &PipelineTimedTimed{Loc: s.Location()}, next, true
}

// bang parses the word !.
//
//	rule bang() -> bool = specific_word("!") { true }
func (p *tokenParser) bang(pos int) (int, bool) {
	_, next, ok := p.specificWord(pos, "!")
	return next, ok
}

// pipeSequence parses commands joined by | or |&. It always matches, with no
// command when it finds none. A command before |& gets the redirection
// 2>&1.
//
//	pub(crate) rule pipe_sequence() -> Vec<ast::Command> =
//	    c:(c:command() r:&pipe_extension_redirection()? {? // check for `|&` without consuming the stream.
//	        let mut c = c;
//	        if r.is_some() {
//	            add_pipe_extension_redirection(&mut c);
//	        }
//	        Ok(c)
//	    }) ** (pipe_operator() linebreak()) {
//	        c
//	    }
func (p *tokenParser) pipeSequence(pos int) ([]Command, int) {
	var commands []Command
	for {
		next := pos
		if len(commands) > 0 {
			end, ok := p.pipeOperator(pos)
			if !ok {
				break
			}
			next = p.linebreak(end)
		}
		c, end, ok := p.command(next)
		if !ok {
			break
		}
		if p.lookahead(func() bool { _, ok := p.pipeExtensionRedirection(end); return ok }) {
			addPipeExtensionRedirection(c)
		}
		commands = append(commands, c)
		pos = end
	}
	return commands, pos
}

// pipeOperator parses | or |&.
//
//	rule pipe_operator() =
//	    specific_operator("|") /
//	    pipe_extension_redirection()
func (p *tokenParser) pipeOperator(pos int) (int, bool) {
	if _, next, ok := p.specificOperator(pos, "|"); ok {
		return next, true
	}
	return p.pipeExtensionRedirection(pos)
}

// pipeExtensionRedirection parses |&.
//
//	rule pipe_extension_redirection() -> &'input Token  =
//	    non_posix_extensions_enabled() p:specific_operator("|&") { p }
func (p *tokenParser) pipeExtensionRedirection(pos int) (int, bool) {
	if !p.nonPosixExtensionsEnabled(pos) {
		return pos, false
	}
	_, next, ok := p.specificOperator(pos, "|&")
	return next, ok
}

// addPipeExtensionRedirection adds the redirection 2>&1 to the command c,
// which comes before |&.
func addPipeExtensionRedirection(c Command) {
	r := &IoRedirectFile{
		Fd:     ioFdPtr(2),
		Kind:   IoFileRedirectKindDuplicateOutput,
		Target: &IoFileRedirectTargetFd{Fd: 1},
	}
	addToRedirectList := func(l **RedirectList) {
		if *l == nil {
			*l = &RedirectList{}
		}
		(*l).Items = append((*l).Items, r)
	}
	switch c := c.(type) {
	case *CommandSimple:
		item := &CommandPrefixOrSuffixItemIoRedirect{Redirect: r}
		if c.Command.Suffix == nil {
			c.Command.Suffix = &CommandSuffix{}
		}
		c.Command.Suffix.Items = append(c.Command.Suffix.Items, item)
	case *CommandCompound:
		addToRedirectList(&c.Redirects)
	case *CommandFunction:
		addToRedirectList(&c.Definition.Body.Redirects)
	}
}

// ioFdPtr returns a pointer to the file descriptor fd.
func ioFdPtr(fd IoFd) *IoFd {
	return &fd
}

// command parses a command. The function definition comes first, so that an
// assignment of an array is not read as one.
//
//	rule command() -> ast::Command =
//	    f:function_definition() { ast::Command::Function(f) } /
//	    c:simple_command() { ast::Command::Simple(c) } /
//	    c:compound_command() r:redirect_list()? { ast::Command::Compound(c, r) } /
//	    expected!("command")
func (p *tokenParser) command(pos int) (Command, int, bool) {
	if f, next, ok := p.functionDefinition(pos); ok {
		return &CommandFunction{Definition: f}, next, true
	}
	if c, next, ok := p.simpleCommand(pos); ok {
		return &CommandSimple{Command: c}, next, true
	}
	if c, next, ok := p.compoundCommand(pos); ok {
		cmd := &CommandCompound{Command: c}
		if r, end, ok := p.redirectList(next); ok {
			cmd.Redirects = &r
			next = end
		}
		return cmd, next, true
	}
	p.fail(pos)
	return nil, pos, false
}

// compoundList parses and-or lists separated by ";", "&" or new lines, as
// the body of a compound command holds them. The separator of an and-or list
// is ";" when it has none, or when it is a new line.
//
//	rule compound_list() -> ast::CompoundList =
//	    linebreak() first:and_or() remainder:(s:separator() l:and_or() { (s, l) })* last_sep:separator()? {
//	        ...
//	    }
func (p *tokenParser) compoundList(pos int) (CompoundList, int, bool) {
	first, pos, ok := p.andOr(p.linebreak(pos))
	if !ok {
		return CompoundList{}, pos, false
	}
	// Each item gets its separator when the parser finds the next one.
	items := []CompoundListItem{{AndOrList: first}}
	for {
		s, next, ok := p.separator(pos)
		if !ok {
			break
		}
		l, next, ok := p.andOr(next)
		if !ok {
			break
		}
		items[len(items)-1].Separator = s
		items = append(items, CompoundListItem{AndOrList: l})
		pos = next
	}
	last := SeparatorOperatorSequence
	if s, next, ok := p.separator(pos); ok {
		last = s
		pos = next
	}
	items[len(items)-1].Separator = last
	return CompoundList{Items: items}, pos, true
}

// newlineList matches one or more new lines.
//
//	rule newline_list() -> () =
//	    newline()+ {}
func (p *tokenParser) newlineList(pos int) (int, bool) {
	next, ok := p.newline(pos)
	if !ok {
		return pos, false
	}
	return p.linebreak(next), true
}

// linebreak matches zero or more new lines. It always matches.
//
//	rule linebreak() -> () =
//	    quiet! {
//	        newline()* {}
//	    }
func (p *tokenParser) linebreak(pos int) int {
	p.suppressFail++
	for {
		next, ok := p.newline(pos)
		if !ok {
			break
		}
		pos = next
	}
	p.suppressFail--
	return pos
}

// separatorOp parses "&" or ";".
//
//	rule separator_op() -> ast::SeparatorOperator =
//	    specific_operator("&") { ast::SeparatorOperator::Async } /
//	    specific_operator(";") { ast::SeparatorOperator::Sequence }
func (p *tokenParser) separatorOp(pos int) (SeparatorOperator, int, bool) {
	if _, next, ok := p.specificOperator(pos, "&"); ok {
		return SeparatorOperatorAsync, next, true
	}
	if _, next, ok := p.specificOperator(pos, ";"); ok {
		return SeparatorOperatorSequence, next, true
	}
	return 0, pos, false
}

// separator parses "&" or ";" and the new lines after it, or new lines
// alone. The separator of new lines alone is ";", which ports the None of
// brush.
//
//	rule separator() -> Option<ast::SeparatorOperator> =
//	    s:separator_op() linebreak() { Some(s) } /
//	    newline_list() { None }
func (p *tokenParser) separator(pos int) (SeparatorOperator, int, bool) {
	if s, next, ok := p.separatorOp(pos); ok {
		return s, p.linebreak(next), true
	}
	if next, ok := p.newlineList(pos); ok {
		return SeparatorOperatorSequence, next, true
	}
	return 0, pos, false
}

// sequentialSep parses ";" and the new lines after it, or new lines alone.
//
//	rule sequential_sep() -> () =
//	    specific_operator(";") linebreak() /
//	    newline_list()
func (p *tokenParser) sequentialSep(pos int) (int, bool) {
	if _, next, ok := p.specificOperator(pos, ";"); ok {
		return p.linebreak(next), true
	}
	return p.newlineList(pos)
}

// nonReservedWord parses a word that is not a reserved word.
//
//	rule non_reserved_word() -> &'input Token =
//	    !reserved_word() w:word() { w }
func (p *tokenParser) nonReservedWord(pos int) (Token, int, bool) {
	if p.lookahead(func() bool { _, _, ok := p.reservedWord(pos); return ok }) {
		return nil, pos, false
	}
	return p.word(pos)
}

// word parses a word token.
//
//	rule word() -> &'input Token =
//	    [Token::Word(_, _)]
func (p *tokenParser) word(pos int) (Token, int, bool) {
	if pos < len(p.tokens) {
		if w, ok := p.tokens[pos].(WordToken); ok {
			return w, pos + 1, true
		}
	}
	p.fail(pos)
	return nil, pos, false
}

// anyToken parses a token of any kind.
//
//	[_]
func (p *tokenParser) anyToken(pos int) (Token, int, bool) {
	if pos < len(p.tokens) {
		return p.tokens[pos], pos + 1, true
	}
	p.fail(pos)
	return nil, pos, false
}

// reservedWord parses a reserved word. The words of bash that sh does not
// reserve are reserved only when the options allow the syntax that sh does
// not have.
//
//	rule reserved_word() -> &'input Token =
//	    [Token::Word(w, _) if matches!(w.as_str(),
//	        "!" | "{" | "}" | "case" | "do" | "done" | "elif" | "else" | "esac" |
//	        "fi" | "for" | "if" | "in" | "then" | "until" | "while"
//	    )] /
//
//	    // N.B. bash also treats the following as reserved.
//	    non_posix_extensions_enabled() token:non_posix_reserved_word_token() { token }
func (p *tokenParser) reservedWord(pos int) (Token, int, bool) {
	if pos < len(p.tokens) {
		if w, ok := p.tokens[pos].(WordToken); ok {
			switch w.Text {
			case "!", "{", "}", "case", "do", "done", "elif", "else", "esac",
				"fi", "for", "if", "in", "then", "until", "while":
				return w, pos + 1, true
			}
		}
	}
	p.fail(pos)
	if !p.nonPosixExtensionsEnabled(pos) {
		return nil, pos, false
	}
	return p.nonPosixReservedWordToken(pos)
}

// nonPosixReservedWordToken parses a word that bash reserves and sh does
// not.
//
//	rule non_posix_reserved_word_token() -> &'input Token =
//	    specific_word("[[") /
//	    specific_word("]]") /
//	    specific_word("function") /
//	    specific_word("select") /
//	    specific_word("coproc")
func (p *tokenParser) nonPosixReservedWordToken(pos int) (Token, int, bool) {
	for _, w := range []string{"[[", "]]", "function", "select", "coproc"} {
		if t, next, ok := p.specificWord(pos, w); ok {
			return t, next, true
		}
	}
	return nil, pos, false
}

// newline matches a new line.
//
//	rule newline() -> () = quiet! {
//	    specific_operator("\n") {}
//	}
func (p *tokenParser) newline(pos int) (int, bool) {
	p.suppressFail++
	_, next, ok := p.specificOperator(pos, "\n")
	p.suppressFail--
	return next, ok
}

// specificOperator parses an operator token with the text expected.
//
//	rule specific_operator(expected: &str) -> &'input Token =
//	    [Token::Operator(w, _) if w.as_str() == expected]
func (p *tokenParser) specificOperator(pos int, expected string) (Token, int, bool) {
	if pos < len(p.tokens) {
		if op, ok := p.tokens[pos].(OperatorToken); ok && op.Text == expected {
			return op, pos + 1, true
		}
	}
	p.fail(pos)
	return nil, pos, false
}

// specificWord parses a word token with the text expected.
//
//	rule specific_word(expected: &str) -> &'input Token =
//	    [Token::Word(w, _) if w.as_str() == expected]
func (p *tokenParser) specificWord(pos int, expected string) (Token, int, bool) {
	if pos < len(p.tokens) {
		if w, ok := p.tokens[pos].(WordToken); ok && w.Text == expected {
			return w, pos + 1, true
		}
	}
	p.fail(pos)
	return nil, pos, false
}

// nonPosixExtensionsEnabled tests that the options allow the syntax that sh
// does not have. It consumes no token, and it does not match after the last
// token.
//
//	rule non_posix_extensions_enabled() -> () =
//	    &[_] {? if !parser_options.sh_mode { Ok(()) } else { Err("posix") } }
func (p *tokenParser) nonPosixExtensionsEnabled(pos int) bool {
	if pos >= len(p.tokens) {
		return false
	}
	if p.options.ShMode {
		p.fail(pos)
		return false
	}
	return true
}
