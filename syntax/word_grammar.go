package syntax

// This file ports src/word.rs of brush-parser.
//
// It ports the grammar expansion_parser of brush, which the macro peg::parser!
// writes as a PEG grammar over the characters of a word. Here it is a
// recursive descent parser written by hand. Each rule of the grammar is a
// method of wordParser with the name of the rule in Go style, and the rule
// in its comment. This file holds the rules of the pieces of a word. The
// rules of parameter expansions are in word_grammar_param.go, the rules of
// brace expansion in word_grammar_brace.go, and the rules of assignments in
// word_grammar_assign.go.
//
// The methods keep the meaning of PEG, as the crate peg does:
//
//   - A rule takes the position in bytes where it starts. It returns the
//     position after the text that it matched, and false when it does not
//     match. A rule that does not match consumes nothing.
//   - A choice tries its alternatives in order, and the first that matches
//     wins.
//   - The operators *, + and ? are greedy, and do not backtrack.
//   - A lookahead, & or !, consumes nothing, and the failures in it are not
//     reported.
//
// The rules also report the failures as the crate peg does, so that an error
// tells where the parse failed and what the grammar expected there. See
// pegErrorState.
//
// The rule traced of brush prints a trace of the parse for a debug build. The
// port does not trace. The rules tilde_expr_after_colon and extglob_enabled
// of brush are not used, and are not ported.

import (
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// pegErrorState collects the failures of a parse, as the type ErrorState of
// the crate peg does. It keeps the farthest position where a rule failed,
// and what the rules expected at that position.
//
// The crate peg parses a second time when the first parse fails, and
// collects what was expected only then. The two parses do the same steps, so
// one parse that collects the failures as it goes gives the same result.
type pegErrorState struct {
	// suppress is more than 0 in a lookahead, where failures are not
	// reported.
	suppress int
	// maxPos is the farthest position of a failure.
	maxPos int
	// expected holds what was expected at maxPos, with no duplicates.
	expected []string
	// lits holds the literals that were expected at maxPos, not quoted
	// yet, with no duplicates. Most failures are never reported, so
	// location quotes them only when it reports one.
	lits []string
}

// wants reports whether a failure at pos changes the state. The caller can
// skip the work of describing a failure that does not.
func (s *pegErrorState) wants(pos int) bool {
	return s.suppress == 0 && pos >= s.maxPos
}

// mark reports a failure at pos, where the grammar expected the thing that
// expected describes.
func (s *pegErrorState) mark(pos int, expected string) {
	if !s.wants(pos) {
		return
	}
	s.advance(pos)
	if !slices.Contains(s.expected, expected) {
		s.expected = append(s.expected, expected)
	}
}

// markLit reports a failure at pos, where the grammar expected the literal
// lit. location reports it quoted, as Rust writes a string literal.
func (s *pegErrorState) markLit(pos int, lit string) {
	if !s.wants(pos) {
		return
	}
	s.advance(pos)
	if !slices.Contains(s.lits, lit) {
		s.lits = append(s.lits, lit)
	}
}

// advance moves the farthest position of a failure to pos, when pos is
// farther, and drops what was expected before it.
func (s *pegErrorState) advance(pos int) {
	if pos > s.maxPos {
		s.maxPos = pos
		s.expected = s.expected[:0]
		s.lits = s.lits[:0]
	}
}

// location returns the error of a parse of input that failed.
func (s *pegErrorState) location(input string) *ParseErrorLocation {
	before := input[:s.maxPos]
	lineStart := strings.LastIndexByte(before, '\n') + 1
	expected := slices.Clone(s.expected)
	for _, lit := range s.lits {
		if q := strconv.Quote(lit); !slices.Contains(expected, q) {
			expected = append(expected, q)
		}
	}
	slices.Sort(expected)
	return &ParseErrorLocation{
		Position: Position{
			Offset: s.maxPos,
			Line:   strings.Count(before, "\n") + 1,
			Column: utf8.RuneCountInString(before[lineStart:]) + 1,
		},
		Expected: expected,
	}
}

// stopRule is a rule that a rule of the grammar takes as an argument, to
// tell where the text that it reads stops. It is the rule<T> of the crate
// peg, and returns the position after the text that it matched.
type stopRule func(pos int) (int, bool)

// cachedWordPiece is the result of a rule that returns a WordPiece, kept by
// position.
type cachedWordPiece struct {
	piece WordPiece
	end   int
	ok    bool
}

// cachedBraceExpr is the result of the rule brace_expr, kept by position.
type cachedBraceExpr struct {
	expr BraceExpression
	end  int
	ok   bool
}

// wordParser parses one text with the grammar of words. A new one is made
// for each parse.
type wordParser struct {
	input   string
	options ParserOptions
	errs    pegErrorState

	// The results of the rules that brush marks #[cache], by position.
	// Most words have no expansion, so each map is made at its first
	// result.
	parameterExpansionCache map[int]cachedWordPiece
	braceExprCache          map[int]cachedBraceExpr

	// The fields below are additions of hail. brush has none of them.

	// dquote counts the double quotes around the position. dquoteSeq
	// counts only those that the text holds, and not the quotes that the
	// body of a here-document or the word of a ${...} in double quotes is
	// read as if in.
	dquote, dquoteSeq int
	// sqText is true where a "'" is text and starts no quote: in the
	// POSIX mode, in the word of ${x+word} and of the other operators that
	// take no pattern, in double quotes (see posixQuoteIsText).
	sqText bool
	// text is true when the input is text of the kind textKind, read by
	// ParseDoubleQuotedText. It sets how a $'...' in a ${...} is read
	// (see extquoteExpansion).
	text     bool
	textKind DoubleQuotedTextKind
}

// runWordRule parses input with rule, as a public rule of the crate peg
// does. The rule must match all of input. If it does not, runWordRule
// returns the location of the error.
func runWordRule[T any](input string, options ParserOptions, rule func(*wordParser, int) (T, int, bool)) (T, *ParseErrorLocation) {
	p := &wordParser{input: input, options: options}
	v, end, ok := rule(p, 0)
	if ok && end == len(input) {
		return v, nil
	}
	if ok {
		p.errs.mark(end, "EOF")
	}
	var zero T
	return zero, p.errs.location(input)
}

// matchWordRule parses input with rule, as runWordRule does, and reports
// only whether the rule matched all of input. It records no failure, so
// that a caller that drops the error does not pay to describe it.
func matchWordRule[T any](input string, options ParserOptions, rule func(*wordParser, int) (T, int, bool)) (T, bool) {
	p := &wordParser{input: input, options: options}
	p.errs.suppress = 1
	v, end, ok := rule(p, 0)
	if ok && end == len(input) {
		return v, true
	}
	var zero T
	return zero, false
}

// quiet starts a lookahead, in which failures are not reported.
func (p *wordParser) quiet() { p.errs.suppress++ }

// loud ends a lookahead that quiet started.
func (p *wordParser) loud() { p.errs.suppress-- }

// lit matches the literal s at pos. A failure reports s as Rust writes a
// string literal, such as "\"${\"".
func (p *wordParser) lit(pos int, s string) (int, bool) {
	return p.litRepr(pos, s, "")
}

// litRepr matches the literal s at pos. A failure reports repr, which is the
// literal as the grammar of brush writes it, or s quoted when repr is empty.
func (p *wordParser) litRepr(pos int, s, repr string) (int, bool) {
	if strings.HasPrefix(p.input[pos:], s) {
		return pos + len(s), true
	}
	if repr == "" {
		p.errs.markLit(pos, s)
	} else {
		p.errs.mark(pos, repr)
	}
	return pos, false
}

// peekLit reports whether the literal s is at pos. It is the lookahead !"s"
// or &"s", which reports no failure.
func (p *wordParser) peekLit(pos int, s string) bool {
	return strings.HasPrefix(p.input[pos:], s)
}

// char matches one character at pos for which match returns true. A
// failure reports repr, which is the pattern as the grammar of brush writes
// it, such as "['0'..='9']".
func (p *wordParser) char(pos int, match func(rune) bool, repr string) (rune, int, bool) {
	if pos < len(p.input) {
		c, size := utf8.DecodeRuneInString(p.input[pos:])
		if p.options.Big5 && p.input[pos] >= utf8.RuneSelf {
			// A character of Big5 is one character, whose trail byte is
			// not special.
			c, size = decodeChar(p.input[pos:], true)
		}
		if match(c) {
			return c, pos + size, true
		}
	}
	p.errs.mark(pos, repr)
	return 0, pos, false
}

// anyChar matches any one character, [_].
func (p *wordParser) anyChar(pos int) (int, bool) {
	_, end, ok := p.char(pos, anyRune, "[_]")
	return end, ok
}

// anyStar matches all the characters to the end of the input, [_]*.
func (p *wordParser) anyStar(pos int) int {
	p.errs.mark(len(p.input), "[_]")
	return len(p.input)
}

// many0 matches zero or more characters for which match returns true.
func (p *wordParser) many0(pos int, match func(rune) bool, repr string) int {
	for {
		_, end, ok := p.char(pos, match, repr)
		if !ok {
			return pos
		}
		pos = end
	}
}

// many1 matches one or more characters for which match returns true.
func (p *wordParser) many1(pos int, match func(rune) bool, repr string) (int, bool) {
	_, end, ok := p.char(pos, match, repr)
	if !ok {
		return pos, false
	}
	return p.many0(end, match, repr), true
}

// gate ports a rule that tests an option:
//
//	&[_] {? if on { Ok(()) } else { Err(msg) } }
//
// It does not match at the end of the input.
func (p *wordParser) gate(pos int, on bool, msg string) bool {
	if pos >= len(p.input) {
		return false
	}
	if !on {
		p.errs.mark(pos, msg)
		return false
	}
	return true
}

// atEOF is the stop condition ![_], which matches at the end of the input.
func (p *wordParser) atEOF(pos int) (int, bool) {
	return pos, pos >= len(p.input)
}

// stopAt returns the stop condition that matches one character of set.
// repr is the pattern as the grammar of brush writes it.
func (p *wordParser) stopAt(set, repr string) stopRule {
	return func(pos int) (int, bool) {
		_, end, ok := p.char(pos, func(c rune) bool { return strings.ContainsRune(set, c) }, repr)
		return end, ok
	}
}

// stopAtLit returns the stop condition that matches the literal s.
func (p *wordParser) stopAtLit(s string) stopRule {
	return func(pos int) (int, bool) { return p.lit(pos, s) }
}

// The patterns of characters of the grammar.

func anyRune(rune) bool { return true }

func isDigit(c rune) bool { return '0' <= c && c <= '9' }

func isNonZeroDigit(c rune) bool { return '1' <= c && c <= '9' }

func isASCIIAlpha(c rune) bool { return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' }

func isNameChar(c rune) bool { return c == '_' || isDigit(c) || isASCIIAlpha(c) }

func isAlphaOrUnderscore(c rune) bool { return c == '_' || isASCIIAlpha(c) }

func isPortableFilenameChar(c rune) bool {
	return isASCIIAlpha(c) || isDigit(c) || c == '.' || c == '_' || c == '-'
}

func notSingleQuote(c rune) bool { return c != '\'' }

func notDoubleQuote(c rune) bool { return c != '"' }

func notBackquote(c rune) bool { return c != '`' }

func isUnquotedLiteralChar(c rune) bool {
	return c != '\'' && c != '"' && c != '$' && c != '`'
}

func isBackquoteEscapable(c rune) bool { return c == '$' || c == '`' || c == '\\' }

func isDoubleQuoteEscapable(c rune) bool {
	return c == '$' || c == '`' || c == '"' || c == '\\'
}

func isTildeTerminatorChar(c rune) bool {
	return c == '/' || c == ':'
}

// The patterns as the grammar of brush writes them, for the errors.
const (
	reprDigit                  = "['0'..='9']"
	reprUnquotedLiteralChar    = "[^'\\'' | '\\\"' | '$' | '`']"
	reprBackquoteEscapable     = "['$' | '`' | '\\\\']"
	reprDoubleQuoteEscapable   = "['$' | '`' | '\\\"' | '\\\\']"
	reprNotSingleQuote         = `[^'\'']`
	reprNotDoubleQuote         = `[^'\"']`
	reprNotBackquote           = "[^'`']"
	reprTildeTerminatorChar    = `['/' | ':']`
	reprPortableFilenameChar   = `['A'..='Z' | 'a'..='z' | '0'..='9' | '.' | '_' | '-']`
	reprExpansionOpenerBracket = `['(' | '[']`
)

// unexpandedWord parses a word.
//
//	pub(crate) rule unexpanded_word() -> Vec<WordPieceWithSource> = traced(<word(<![_]>)>)
//
// The port departs from brush here. bash reads a process substitution
// without quotes, <(command) or >(command), as a piece of the word, so the
// text with no quotes also stops at one. The pieces of a parameter
// expansion, an arithmetic expression or a brace expansion do not stop
// there. expand parses the words of a parameter expansion again with
// ParseWord when it expands them.
func (p *wordParser) unexpandedWord(pos int) ([]WordPieceWithSource, int, bool) {
	stop := func(q int) (int, bool) {
		if end, ok := p.atEOF(q); ok {
			return end, true
		}
		if p.startsProcessSubstitution(q) {
			return q, true
		}
		return q, false
	}
	pieces, pos := p.word(pos, stop)
	for p.startsProcessSubstitution(pos) {
		piece, end, ok := p.processSubstitution(pos)
		if !ok {
			// A "<(" that no ")" closes is text.
			piece, end = &WordPieceText{Text: p.input[pos : pos+2]}, pos+2
		}
		pieces = append(pieces, WordPieceWithSource{Piece: piece, StartIndex: pos, EndIndex: end})
		pos = end
		for {
			piece, end, ok := p.wordPieceWithSource(pos, stop)
			if !ok {
				break
			}
			pieces = append(pieces, piece)
			pos = end
		}
	}
	return pieces, pos, true
}

// startsProcessSubstitution reports whether a process substitution starts
// at pos: "<(" or ">(". It records no failure.
func (p *wordParser) startsProcessSubstitution(pos int) bool {
	return strings.HasPrefix(p.input[pos:], "<(") || strings.HasPrefix(p.input[pos:], ">(")
}

// processSubstitution parses a process substitution at pos, <(command) or
// >(command), up to the ")" that closes it. The tokenizer finds where the
// command ends, as for $(command). brush has no such rule.
func (p *wordParser) processSubstitution(pos int) (WordPiece, int, bool) {
	if !p.startsProcessSubstitution(pos) {
		return nil, pos, false
	}
	kind := ProcessSubstitutionKindRead
	if p.input[pos] == '>' {
		kind = ProcessSubstitutionKindWrite
	}
	body, next, ok := p.commandSubstitutionBody(pos + 2)
	if !ok {
		return nil, pos, false
	}
	end, ok := p.lit(next, ")")
	if !ok {
		return nil, pos, false
	}
	return &WordPieceProcessSubstitution{Kind: kind, Command: body}, end, true
}

// word parses the pieces of a word, up to stop. It always matches.
//
//	rule word<T>(stop_condition: rule<T>) -> Vec<WordPieceWithSource> =
//	    tilde:tilde_expr_prefix_with_source()? pieces:word_piece_with_source(<stop_condition()>)*
func (p *wordParser) word(pos int, stop stopRule) ([]WordPieceWithSource, int) {
	var pieces []WordPieceWithSource
	if tilde, end, ok := p.tildeExprPrefixWithSource(pos); ok {
		pieces = append(pieces, tilde)
		pos = end
	}
	for {
		piece, end, ok := p.wordPieceWithSource(pos, stop)
		if !ok {
			return pieces, pos
		}
		pieces = append(pieces, piece)
		pos = end
	}
}

// isArithmeticWord matches a whole text that is an arithmetic word.
//
//	pub(crate) rule is_arithmetic_word() = arithmetic_word(<![_]>)
func (p *wordParser) isArithmeticWord(pos int) (struct{}, int, bool) {
	return struct{}{}, p.arithmeticWord(pos, p.atEOF), true
}

// arithmeticWord matches the pieces of an arithmetic expression, up to
// stop. It always matches.
//
//	rule arithmetic_word<T>(stop_condition: rule<T>) =
//	    arithmetic_word_piece(<stop_condition()>)* {}
func (p *wordParser) arithmeticWord(pos int, stop stopRule) int {
	for {
		end, ok := p.arithmeticWordPiece(pos, stop)
		if !ok {
			return pos
		}
		pos = end
	}
}

// isArithmeticWordPiece matches a whole text that is one piece of an
// arithmetic word.
//
//	pub(crate) rule is_arithmetic_word_piece() = arithmetic_word_piece(<![_]>)
func (p *wordParser) isArithmeticWordPiece(pos int) (struct{}, int, bool) {
	end, ok := p.arithmeticWordPiece(pos, p.atEOF)
	return struct{}{}, end, ok
}

// arithmeticWordPiece matches one piece of an arithmetic expression: text in
// parentheses with its closing parenthesis, the name of an element of an
// array, or a piece of a word that stops at stop or at "(".
//
//	rule arithmetic_word_piece<T>(stop_condition: rule<T>) =
//	    "(" arithmetic_word_plus_right_paren() {} /
//	    array_element_name() {} /
//	    !"(" word_piece(<param_rule_or_open_paren(<stop_condition()>)>) {}
func (p *wordParser) arithmeticWordPiece(pos int, stop stopRule) (int, bool) {
	if end, ok := p.lit(pos, "("); ok {
		if end, ok := p.arithmeticWordPlusRightParen(end); ok {
			return end, true
		}
	}
	if _, _, end, ok := p.arrayElementName(pos); ok {
		return end, true
	}
	if !p.peekLit(pos, "(") {
		inner := func(q int) (int, bool) { return p.paramRuleOrOpenParen(q, stop) }
		if _, end, ok := p.wordPiece(pos, inner); ok {
			return end, true
		}
	}
	return pos, false
}

// paramRuleOrOpenParen matches stop or "(".
//
//	rule param_rule_or_open_paren<T>(stop_condition: rule<T>) -> () =
//	    stop_condition() {} /
//	    "(" {}
func (p *wordParser) paramRuleOrOpenParen(pos int, stop stopRule) (int, bool) {
	if end, ok := stop(pos); ok {
		return end, true
	}
	return p.lit(pos, "(")
}

// arithmeticWordPlusRightParen matches an arithmetic word and the ")" after
// it.
//
//	rule arithmetic_word_plus_right_paren() =
//	    arithmetic_word(<[')']>) ")"
func (p *wordParser) arithmeticWordPlusRightParen(pos int) (int, bool) {
	end := p.arithmeticWord(pos, p.stopAt(")", `[')']`))
	if end, ok := p.lit(end, ")"); ok {
		return end, true
	}
	return pos, false
}

// wordPieceWithSource parses a piece of a word, and where it is.
//
//	rule word_piece_with_source<T>(stop_condition: rule<T>) -> WordPieceWithSource =
//	    start_index:position!() piece:word_piece(<stop_condition()>) end_index:position!()
func (p *wordParser) wordPieceWithSource(pos int, stop stopRule) (WordPieceWithSource, int, bool) {
	piece, end, ok := p.wordPiece(pos, stop)
	if !ok {
		return WordPieceWithSource{}, pos, false
	}
	return WordPieceWithSource{Piece: piece, StartIndex: pos, EndIndex: end}, end, true
}

// wordPiece parses a piece of a word. Text with no quotes stops at stop.
//
//	rule word_piece<T>(stop_condition: rule<T>) -> WordPiece =
//	    s:double_quoted_sequence() { WordPiece::DoubleQuotedSequence(s) } /
//	    s:single_quoted_literal_text() { WordPiece::SingleQuotedText(s.to_owned()) } /
//	    s:ansi_c_quoted_text() { WordPiece::AnsiCQuotedText(s.to_owned()) } /
//	    s:gettext_double_quoted_sequence() { WordPiece::GettextDoubleQuotedSequence(s) } /
//	    dollar_sign_word_piece() /
//	    normal_escape_sequence() /
//	    enabled_tilde_expr_after_colon() /
//	    unquoted_literal_text(<stop_condition()>)
func (p *wordParser) wordPiece(pos int, stop stopRule) (WordPiece, int, bool) {
	if s, end, ok := p.doubleQuotedSequence(pos); ok {
		return &WordPieceDoubleQuotedSequence{Pieces: s}, end, true
	}
	if !p.sqText {
		if s, end, ok := p.singleQuotedLiteralText(pos); ok {
			return &WordPieceSingleQuotedText{Text: s}, end, true
		}
	}
	if s, end, ok := p.ansiCQuotedText(pos); ok {
		return &WordPieceAnsiCQuotedText{Text: s}, end, true
	}
	if s, end, ok := p.gettextDoubleQuotedSequence(pos); ok {
		return &WordPieceGettextDoubleQuotedSequence{Pieces: s}, end, true
	}
	if piece, end, ok := p.dollarSignWordPiece(pos); ok {
		return piece, end, true
	}
	if piece, end, ok := p.normalEscapeSequence(pos); ok {
		return piece, end, true
	}
	if piece, end, ok := p.enabledTildeExprAfterColon(pos); ok {
		return piece, end, true
	}
	return p.unquotedLiteralText(pos, stop)
}

// dollarSignWordPiece parses a piece that starts with "$", or a command
// substitution in backquotes.
//
//	rule dollar_sign_word_piece() -> WordPiece =
//	    arithmetic_expansion() /
//	    legacy_arithmetic_expansion() /
//	    command_substitution() /
//	    parameter_expansion()
func (p *wordParser) dollarSignWordPiece(pos int) (WordPiece, int, bool) {
	if piece, end, ok := p.arithmeticExpansion(pos); ok {
		return piece, end, true
	}
	if piece, end, ok := p.legacyArithmeticExpansion(pos); ok {
		return piece, end, true
	}
	if piece, end, ok := p.commandSubstitution(pos); ok {
		return piece, end, true
	}
	return p.parameterExpansion(pos)
}

// doubleQuotedWordPiece parses a piece in double quotes.
//
//	rule double_quoted_word_piece() -> WordPiece =
//	    arithmetic_expansion() /
//	    legacy_arithmetic_expansion() /
//	    command_substitution() /
//	    parameter_expansion() /
//	    double_quoted_escape_sequence() /
//	    double_quoted_text()
func (p *wordParser) doubleQuotedWordPiece(pos int) (WordPiece, int, bool) {
	if piece, end, ok := p.arithmeticExpansion(pos); ok {
		return piece, end, true
	}
	if piece, end, ok := p.legacyArithmeticExpansion(pos); ok {
		return piece, end, true
	}
	if piece, end, ok := p.commandSubstitution(pos); ok {
		return piece, end, true
	}
	if piece, end, ok := p.parameterExpansion(pos); ok {
		return piece, end, true
	}
	if piece, end, ok := p.doubleQuotedEscapeSequence(pos); ok {
		return piece, end, true
	}
	return p.doubleQuotedText(pos)
}

// doubleQuotedSequence parses text in double quotes.
//
//	rule double_quoted_sequence() -> Vec<WordPieceWithSource> =
//	    "\"" i:double_quoted_sequence_inner()* "\"" { i }
func (p *wordParser) doubleQuotedSequence(pos int) ([]WordPieceWithSource, int, bool) {
	end, ok := p.lit(pos, `"`)
	if !ok {
		return nil, pos, false
	}
	return p.doubleQuotedSequenceRest(pos, end)
}

// gettextDoubleQuotedSequence parses text in double quotes after a "$".
//
//	rule gettext_double_quoted_sequence() -> Vec<WordPieceWithSource> =
//	    "$\"" i:double_quoted_sequence_inner()* "\"" { i }
func (p *wordParser) gettextDoubleQuotedSequence(pos int) ([]WordPieceWithSource, int, bool) {
	if p.options.NoDollarQuotes {
		return nil, pos, false
	}
	end, ok := p.lit(pos, `$"`)
	if !ok {
		return nil, pos, false
	}
	return p.doubleQuotedSequenceRest(pos, end)
}

// doubleQuotedSequenceRest parses the pieces of a double-quoted sequence
// from cur, and the closing quote. The sequence starts at pos.
func (p *wordParser) doubleQuotedSequenceRest(pos, cur int) ([]WordPieceWithSource, int, bool) {
	p.dquote++
	p.dquoteSeq++
	defer func() { p.dquote--; p.dquoteSeq-- }()
	var pieces []WordPieceWithSource
	for {
		piece, end, ok := p.doubleQuotedSequenceInner(cur)
		if !ok {
			break
		}
		pieces = append(pieces, piece)
		cur = end
	}
	end, ok := p.lit(cur, `"`)
	if !ok {
		return nil, pos, false
	}
	return pieces, end, true
}

// doubleQuotedSequenceInner parses a piece in double quotes, and where it
// is.
//
//	rule double_quoted_sequence_inner() -> WordPieceWithSource =
//	    start_index:position!() piece:double_quoted_word_piece() end_index:position!()
func (p *wordParser) doubleQuotedSequenceInner(pos int) (WordPieceWithSource, int, bool) {
	piece, end, ok := p.doubleQuotedWordPiece(pos)
	if !ok {
		return WordPieceWithSource{}, pos, false
	}
	return WordPieceWithSource{Piece: piece, StartIndex: pos, EndIndex: end}, end, true
}

// singleQuotedLiteralText parses text in single quotes, and returns the text
// between them.
//
//	rule single_quoted_literal_text() -> &'input str =
//	    "\'" inner:$([^'\'']*) "\'" { inner }
func (p *wordParser) singleQuotedLiteralText(pos int) (string, int, bool) {
	start, ok := p.litRepr(pos, "'", `"\'"`)
	if !ok {
		return "", pos, false
	}
	end := p.many0(start, notSingleQuote, reprNotSingleQuote)
	after, ok := p.litRepr(end, "'", `"\'"`)
	if !ok {
		return "", pos, false
	}
	return p.input[start:end], after, true
}

// ansiCQuotedText parses text in ANSI-C quotes, and returns the text between
// them.
//
//	rule ansi_c_quoted_text() -> &'input str =
//	    r"$'" inner:$((r"\\" / r"\'" / [^'\''])*) r"'" { inner }
func (p *wordParser) ansiCQuotedText(pos int) (string, int, bool) {
	if p.options.NoDollarQuotes {
		return "", pos, false
	}
	start, ok := p.litRepr(pos, "$'", `r"$'"`)
	if !ok {
		return "", pos, false
	}
	end := start
	for {
		if next, ok := p.litRepr(end, `\\`, `r"\\"`); ok {
			end = next
			continue
		}
		if next, ok := p.litRepr(end, `\'`, `r"\'"`); ok {
			end = next
			continue
		}
		if _, next, ok := p.char(end, notSingleQuote, reprNotSingleQuote); ok {
			end = next
			continue
		}
		break
	}
	after, ok := p.litRepr(end, "'", `r"'"`)
	if !ok {
		return "", pos, false
	}
	return p.input[start:end], after, true
}

// unquotedLiteralText parses text with no quotes, up to stop.
//
//	rule unquoted_literal_text<T>(stop_condition: rule<T>) -> WordPiece =
//	    s:$(unquoted_literal_text_piece(<stop_condition()>)+) { WordPiece::Text(s.to_owned()) }
func (p *wordParser) unquotedLiteralText(pos int, stop stopRule) (WordPiece, int, bool) {
	end, ok := p.unquotedLiteralTextPiece(pos, stop)
	if !ok {
		return nil, pos, false
	}
	for {
		next, ok := p.unquotedLiteralTextPiece(end, stop)
		if !ok {
			break
		}
		end = next
	}
	return &WordPieceText{Text: p.input[pos:end]}, end, true
}

// unquotedLiteralTextPiece matches one character of text with no quotes.
//
//	rule unquoted_literal_text_piece<T>(stop_condition: rule<T>) =
//	    !stop_condition() !normal_escape_sequence() !enabled_tilde_expr_after_colon() [^'\'' | '\"' | '$' | '`'] {}
func (p *wordParser) unquotedLiteralTextPiece(pos int, stop stopRule) (int, bool) {
	p.quiet()
	_, blocked := stop(pos)
	if !blocked {
		_, _, blocked = p.normalEscapeSequence(pos)
	}
	if !blocked {
		_, _, blocked = p.enabledTildeExprAfterColon(pos)
	}
	p.loud()
	if blocked {
		return pos, false
	}
	match := isUnquotedLiteralChar
	if p.sqText {
		match = func(c rune) bool { return c == '\'' || isUnquotedLiteralChar(c) }
	}
	_, end, ok := p.char(pos, match, reprUnquotedLiteralChar)
	return end, ok
}

// enabledTildeExprAfterColon parses a tilde expression after a colon, when
// the options ask for it.
//
//	rule enabled_tilde_expr_after_colon() -> WordPiece =
//	    tilde_exprs_after_colon_enabled() last_char_is_colon() piece:tilde_expression_piece() { piece }
func (p *wordParser) enabledTildeExprAfterColon(pos int) (WordPiece, int, bool) {
	if !p.tildeExprsAfterColonEnabled(pos) || !p.lastCharIsColon(pos) {
		return nil, pos, false
	}
	return p.tildeExpressionPiece(pos)
}

// lastCharIsColon reports whether the character before pos is a colon. It
// is a rule that brush writes in Rust, and that reports no failure.
func (p *wordParser) lastCharIsColon(pos int) bool {
	return pos > 0 && p.input[pos-1] == ':'
}

// doubleQuotedText parses text in double quotes that is not a special piece.
//
//	rule double_quoted_text() -> WordPiece =
//	    s:double_quote_body_text() { WordPiece::Text(s.to_owned()) }
func (p *wordParser) doubleQuotedText(pos int) (WordPiece, int, bool) {
	end, ok := p.doubleQuoteBodyText(pos)
	if !ok {
		return nil, pos, false
	}
	return &WordPieceText{Text: p.input[pos:end]}, end, true
}

// doubleQuoteBodyText matches the characters of text in double quotes, up to
// an escape, an expansion or a double quote.
//
//	rule double_quote_body_text() -> &'input str =
//	    $((!double_quoted_escape_sequence() !dollar_sign_word_piece() !expansion_opener() [^'\"'])+)
func (p *wordParser) doubleQuoteBodyText(pos int) (int, bool) {
	end := pos
	for {
		p.quiet()
		_, _, blocked := p.doubleQuotedEscapeSequence(end)
		if !blocked {
			_, _, blocked = p.dollarSignWordPiece(end)
		}
		if !blocked {
			_, blocked = p.expansionOpener(end)
		}
		p.loud()
		if blocked {
			break
		}
		_, next, ok := p.char(end, notDoubleQuote, reprNotDoubleQuote)
		if !ok {
			break
		}
		end = next
	}
	return end, end > pos
}

// unexpandedDoubleQuotedText parses text that is read as if it were in
// double quotes, but that does not include the quotes, such as the body of a
// here-document or a prompt.
//
//	pub(crate) rule unexpanded_double_quoted_text(o: &DoubleQuotedTextRules) -> Vec<WordPieceWithSource> =
//	    runs:quoted_text_run(o)* ![_] { runs.into_iter().flatten().collect() }
func (p *wordParser) unexpandedDoubleQuotedText(pos int, o doubleQuotedTextRules) ([]WordPieceWithSource, int, bool) {
	p.dquote++
	defer func() { p.dquote-- }()
	var pieces []WordPieceWithSource
	for {
		run, end, ok := p.quotedTextRun(pos, o)
		if !ok {
			break
		}
		pieces = append(pieces, run...)
		pos = end
	}
	if pos < len(p.input) {
		return nil, pos, false
	}
	return pieces, pos, true
}

// quotedTextRun parses the text between a pair of quotes that are removed,
// or one piece. A pair of quotes that is not closed runs to the end of the
// text.
//
//	rule quoted_text_run(o: &DoubleQuotedTextRules) -> Vec<WordPieceWithSource> =
//	    quotes_removed(o) "\"" pieces:quoted_text_piece_with_source(o, true)* "\""? {
//	        pieces.into_iter().flatten().collect()
//	    } /
//	    piece:quoted_text_piece_with_source(o, false) { piece.into_iter().collect() }
func (p *wordParser) quotedTextRun(pos int, o doubleQuotedTextRules) ([]WordPieceWithSource, int, bool) {
	if p.quotesRemoved(pos, o) {
		if cur, ok := p.lit(pos, `"`); ok {
			var pieces []WordPieceWithSource
			for {
				piece, has, end, ok := p.quotedTextPieceWithSource(cur, o, true)
				if !ok {
					break
				}
				if has {
					pieces = append(pieces, piece)
				}
				cur = end
			}
			if end, ok := p.lit(cur, `"`); ok {
				cur = end
			}
			return pieces, cur, true
		}
	}
	piece, has, end, ok := p.quotedTextPieceWithSource(pos, o, false)
	if !ok {
		return nil, pos, false
	}
	if !has {
		return nil, end, true
	}
	return []WordPieceWithSource{piece}, end, true
}

// quotedTextPieceWithSource parses a piece of double-quoted text, and where
// it is. The second result is false for text that gives no piece.
//
//	rule quoted_text_piece_with_source(o: &DoubleQuotedTextRules, between_quotes: bool) -> Option<WordPieceWithSource> =
//	    start_index:position!() piece:quoted_text_piece(o, between_quotes) end_index:position!()
func (p *wordParser) quotedTextPieceWithSource(pos int, o doubleQuotedTextRules, betweenQuotes bool) (WordPieceWithSource, bool, int, bool) {
	piece, end, ok := p.quotedTextPiece(pos, o, betweenQuotes)
	if !ok {
		return WordPieceWithSource{}, false, pos, false
	}
	if piece == nil {
		return WordPieceWithSource{}, false, end, true
	}
	return WordPieceWithSource{Piece: piece, StartIndex: pos, EndIndex: end}, true, end, true
}

// quotedTextPiece parses a piece of double-quoted text. The piece is nil for
// text that gives no piece, which is the None of brush.
//
//	rule quoted_text_piece(o: &DoubleQuotedTextRules, between_quotes: bool) -> Option<WordPiece> =
//	    line_continuation(o) { None } /
//	    piece:arithmetic_expansion() { Some(piece) } /
//	    piece:legacy_arithmetic_expansion() { Some(piece) } /
//	    piece:command_substitution() { Some(piece) } /
//	    piece:quoted_text_dollar_quoted(o, between_quotes) { Some(piece) } /
//	    piece:parameter_expansion() { Some(piece) } /
//	    piece:quoted_text_escape_sequence(o, between_quotes) { Some(piece) } /
//	    piece:quoted_text_literal(o, between_quotes) { Some(piece) }
func (p *wordParser) quotedTextPiece(pos int, o doubleQuotedTextRules, betweenQuotes bool) (WordPiece, int, bool) {
	if end, ok := p.lineContinuation(pos, o); ok {
		return nil, end, true
	}
	if piece, end, ok := p.arithmeticExpansion(pos); ok {
		return piece, end, true
	}
	if piece, end, ok := p.legacyArithmeticExpansion(pos); ok {
		return piece, end, true
	}
	if piece, end, ok := p.commandSubstitution(pos); ok {
		return piece, end, true
	}
	if piece, end, ok := p.quotedTextDollarQuoted(pos, o, betweenQuotes); ok {
		return piece, end, true
	}
	if piece, end, ok := p.parameterExpansion(pos); ok {
		return piece, end, true
	}
	if piece, end, ok := p.quotedTextEscapeSequence(pos, o, betweenQuotes); ok {
		return piece, end, true
	}
	return p.quotedTextLiteral(pos, o, betweenQuotes)
}

// quotedTextEscapeSequence parses an escape in double-quoted text.
//
//	rule quoted_text_escape_sequence(o: &DoubleQuotedTextRules, between_quotes: bool) -> WordPiece =
//	    s:$("\\" ['$' | '`' | '\\']) { WordPiece::EscapeSequence(s.to_owned()) } /
//	    escaped_quotes(o) s:$("\\\"") { WordPiece::EscapeSequence(s.to_owned()) } /
//	    quotes_removed(o) s:$("\\}") { WordPiece::EscapeSequence(s.to_owned()) } /
//	    s:$("\\" [_]) {? if between_quotes { Ok(WordPiece::EscapeSequence(s.to_owned())) } else { Err("escape between quotes") } }
func (p *wordParser) quotedTextEscapeSequence(pos int, o doubleQuotedTextRules, betweenQuotes bool) (WordPiece, int, bool) {
	if next, ok := p.lit(pos, `\`); ok {
		if _, end, ok := p.char(next, isBackquoteEscapable, reprBackquoteEscapable); ok {
			return &WordPieceEscapeSequence{Text: p.input[pos:end]}, end, true
		}
	}
	if p.escapedQuotes(pos, o) {
		if end, ok := p.lit(pos, `\"`); ok {
			return &WordPieceEscapeSequence{Text: p.input[pos:end]}, end, true
		}
	}
	if p.quotesRemoved(pos, o) {
		if end, ok := p.lit(pos, `\}`); ok {
			return &WordPieceEscapeSequence{Text: p.input[pos:end]}, end, true
		}
	}
	if next, ok := p.lit(pos, `\`); ok {
		if end, ok := p.anyChar(next); ok {
			if betweenQuotes {
				return &WordPieceEscapeSequence{Text: p.input[pos:end]}, end, true
			}
			p.errs.mark(end, "escape between quotes")
		}
	}
	return nil, pos, false
}

// quotedTextDollarQuoted parses $'...' or $"..." in double-quoted text, when
// the rules make them quotes.
//
//	rule quoted_text_dollar_quoted(o: &DoubleQuotedTextRules, between_quotes: bool) -> WordPiece =
//	    dollar_quotes(o, between_quotes) s:ansi_c_quoted_text() { WordPiece::AnsiCQuotedText(s.to_owned()) } /
//	    dollar_quotes(o, between_quotes) s:gettext_double_quoted_sequence() { WordPiece::GettextDoubleQuotedSequence(s) }
func (p *wordParser) quotedTextDollarQuoted(pos int, o doubleQuotedTextRules, betweenQuotes bool) (WordPiece, int, bool) {
	if p.dollarQuotes(pos, o, betweenQuotes) {
		if s, end, ok := p.ansiCQuotedText(pos); ok {
			return &WordPieceAnsiCQuotedText{Text: s}, end, true
		}
	}
	if p.dollarQuotes(pos, o, betweenQuotes) {
		if s, end, ok := p.gettextDoubleQuotedSequence(pos); ok {
			return &WordPieceGettextDoubleQuotedSequence{Pieces: s}, end, true
		}
	}
	return nil, pos, false
}

// quotedTextLiteral parses text in double-quoted text that is not a special
// piece.
//
//	rule quoted_text_literal(o: &DoubleQuotedTextRules, between_quotes: bool) -> WordPiece =
//	    s:$((!quoted_text_special(o, between_quotes) [^'`'])+) { WordPiece::Text(s.to_owned()) }
func (p *wordParser) quotedTextLiteral(pos int, o doubleQuotedTextRules, betweenQuotes bool) (WordPiece, int, bool) {
	end := pos
	for {
		p.quiet()
		special := p.quotedTextSpecial(end, o, betweenQuotes)
		p.loud()
		if special {
			break
		}
		_, next, ok := p.char(end, notBackquote, reprNotBackquote)
		if !ok {
			break
		}
		end = next
	}
	if end == pos {
		return nil, pos, false
	}
	return &WordPieceText{Text: p.input[pos:end]}, end, true
}

// quotedTextSpecial reports whether what is at pos ends a run of literal
// text.
//
//	rule quoted_text_special(o: &DoubleQuotedTextRules, between_quotes: bool) =
//	    line_continuation(o) {} /
//	    quoted_text_escape_sequence(o, between_quotes) {} /
//	    quoted_text_dollar_quoted(o, between_quotes) {} /
//	    dollar_sign_word_piece() {} /
//	    expansion_opener() {} /
//	    quotes_removed(o) "\"" {}
func (p *wordParser) quotedTextSpecial(pos int, o doubleQuotedTextRules, betweenQuotes bool) bool {
	if _, ok := p.lineContinuation(pos, o); ok {
		return true
	}
	if _, _, ok := p.quotedTextEscapeSequence(pos, o, betweenQuotes); ok {
		return true
	}
	if _, _, ok := p.quotedTextDollarQuoted(pos, o, betweenQuotes); ok {
		return true
	}
	if _, _, ok := p.dollarSignWordPiece(pos); ok {
		return true
	}
	if _, ok := p.expansionOpener(pos); ok {
		return true
	}
	if p.quotesRemoved(pos, o) {
		if _, ok := p.lit(pos, `"`); ok {
			return true
		}
	}
	return false
}

// lineContinuation matches a backslash and a new line, when the rules
// remove them.
//
//	rule line_continuation(o: &DoubleQuotedTextRules) =
//	    line_continuations(o) "\\\n"
func (p *wordParser) lineContinuation(pos int, o doubleQuotedTextRules) (int, bool) {
	if !p.lineContinuations(pos, o) {
		return pos, false
	}
	return p.lit(pos, "\\\n")
}

// lineContinuations tests that the rules remove a line continuation.
//
//	rule line_continuations(o: &DoubleQuotedTextRules) =
//	    &[_] {? if o.line_continuations { Ok(()) } else { Err("no line continuations") } }
func (p *wordParser) lineContinuations(pos int, o doubleQuotedTextRules) bool {
	return p.gate(pos, o.lineContinuations, "no line continuations")
}

// escapedQuotes tests that \" stands for a double quote.
//
//	rule escaped_quotes(o: &DoubleQuotedTextRules) =
//	    &[_] {? if o.escaped_quotes { Ok(()) } else { Err("no escaped quotes") } }
func (p *wordParser) escapedQuotes(pos int, o doubleQuotedTextRules) bool {
	return p.gate(pos, o.escapedQuotes, "no escaped quotes")
}

// quotesRemoved tests that the double quotes of the text are removed.
//
//	rule quotes_removed(o: &DoubleQuotedTextRules) =
//	    &[_] {? if o.quotes_removed { Ok(()) } else { Err("quotes are text") } }
func (p *wordParser) quotesRemoved(pos int, o doubleQuotedTextRules) bool {
	return p.gate(pos, o.quotesRemoved, "quotes are text")
}

// dollarQuotes tests that $'...' and $"..." are quotes.
//
//	rule dollar_quotes(o: &DoubleQuotedTextRules, between_quotes: bool) =
//	    &[_] {? if o.dollar_quotes && !between_quotes { Ok(()) } else { Err("no dollar quotes") } }
func (p *wordParser) dollarQuotes(pos int, o doubleQuotedTextRules, betweenQuotes bool) bool {
	return p.gate(pos, o.dollarQuotes && !betweenQuotes, "no dollar quotes")
}

// normalEscapeSequence parses a backslash and the character after it.
//
//	rule normal_escape_sequence() -> WordPiece =
//	    s:$("\\" [c]) { WordPiece::EscapeSequence(s.to_owned()) }
func (p *wordParser) normalEscapeSequence(pos int) (WordPiece, int, bool) {
	next, ok := p.lit(pos, `\`)
	if !ok {
		return nil, pos, false
	}
	_, end, ok := p.char(next, anyRune, "[c]")
	if !ok {
		return nil, pos, false
	}
	return &WordPieceEscapeSequence{Text: p.input[pos:end]}, end, true
}

// doubleQuotedEscapeSequence parses an escape in double quotes.
//
//	rule double_quoted_escape_sequence() -> WordPiece =
//	    s:$("\\" ['$' | '`' | '\"' | '\\']) { WordPiece::EscapeSequence(s.to_owned()) }
func (p *wordParser) doubleQuotedEscapeSequence(pos int) (WordPiece, int, bool) {
	next, ok := p.lit(pos, `\`)
	if !ok {
		return nil, pos, false
	}
	_, end, ok := p.char(next, isDoubleQuoteEscapable, reprDoubleQuoteEscapable)
	if !ok {
		return nil, pos, false
	}
	return &WordPieceEscapeSequence{Text: p.input[pos:end]}, end, true
}

// tildeExprPrefixWithSource parses a tilde expression at the start of a
// word, and where it is.
//
//	rule tilde_expr_prefix_with_source() -> WordPieceWithSource =
//	    start_index:position!() piece:tilde_expr_prefix() end_index:position!()
func (p *wordParser) tildeExprPrefixWithSource(pos int) (WordPieceWithSource, int, bool) {
	piece, end, ok := p.tildeExprPrefix(pos)
	if !ok {
		return WordPieceWithSource{}, pos, false
	}
	return WordPieceWithSource{Piece: piece, StartIndex: pos, EndIndex: end}, end, true
}

// tildeExprPrefix parses a tilde expression at the start of a word, when the
// options ask for it.
//
//	rule tilde_expr_prefix() -> WordPiece =
//	    tilde_exprs_at_word_start_enabled() piece:tilde_expression_piece() { piece }
func (p *wordParser) tildeExprPrefix(pos int) (WordPiece, int, bool) {
	if !p.tildeExprsAtWordStartEnabled(pos) {
		return nil, pos, false
	}
	return p.tildeExpressionPiece(pos)
}

// tildeExpressionPiece parses "~" and the tilde expression after it.
//
//	rule tilde_expression_piece() -> WordPiece =
//	    "~" expr:tilde_expression() { WordPiece::TildeExpansion(expr) }
func (p *wordParser) tildeExpressionPiece(pos int) (WordPiece, int, bool) {
	next, ok := p.lit(pos, "~")
	if !ok {
		return nil, pos, false
	}
	expr, end, ok := p.tildeExpression(next)
	if !ok {
		return nil, pos, false
	}
	return &WordPieceTildeExpansion{Expr: expr}, end, true
}

// tildeExpression parses what comes after the "~" of a tilde expression.
//
//	rule tilde_expression() -> TildeExpr =
//	    &tilde_terminator() { TildeExpr::Home } /
//	    "+" &tilde_terminator() { TildeExpr::WorkingDir } /
//	    plus:("+"?) n:$(['0'..='9']*) &tilde_terminator() {? n.parse().map_or_else(|_| Err("dir stack index out of range"), |n| Ok(TildeExpr::NthDirFromTopOfDirStack { n, plus_used: plus.is_some() })) } /
//	    "-" &tilde_terminator() { TildeExpr::OldWorkingDir } /
//	    "-" n:$(['0'..='9']*) &tilde_terminator() {? n.parse().map_or_else(|_| Err("dir stack index out of range"), |n| Ok(TildeExpr::NthDirFromBottomOfDirStack { n })) } /
//	    user:$(portable_filename_char()*) &tilde_terminator() { TildeExpr::UserHome(user.to_owned()) }
//
// A run of digits that does not fit in an int makes the rule of the index
// fail, so that the text is read as the name of a user. brush does the same
// for a run that does not fit in a usize.
func (p *wordParser) tildeExpression(pos int) (TildeExpr, int, bool) {
	if p.atTildeTerminator(pos) {
		return &TildeExprHome{}, pos, true
	}
	if end, ok := p.lit(pos, "+"); ok && p.atTildeTerminator(end) {
		return &TildeExprWorkingDir{}, end, true
	}
	{
		cur, plus := pos, false
		if end, ok := p.lit(cur, "+"); ok {
			cur, plus = end, true
		}
		end := p.many0(cur, isDigit, reprDigit)
		if p.atTildeTerminator(end) {
			if n, ok := parseDirStackIndex(p.input[cur:end]); ok {
				return &TildeExprNthDirFromTopOfDirStack{N: n, PlusUsed: plus}, end, true
			}
			p.errs.mark(end, "dir stack index out of range")
		}
	}
	if end, ok := p.lit(pos, "-"); ok && p.atTildeTerminator(end) {
		return &TildeExprOldWorkingDir{}, end, true
	}
	if cur, ok := p.lit(pos, "-"); ok {
		end := p.many0(cur, isDigit, reprDigit)
		if p.atTildeTerminator(end) {
			if n, ok := parseDirStackIndex(p.input[cur:end]); ok {
				return &TildeExprNthDirFromBottomOfDirStack{N: n}, end, true
			}
			p.errs.mark(end, "dir stack index out of range")
		}
	}
	end := p.many0(pos, isPortableFilenameChar, reprPortableFilenameChar)
	if p.atTildeTerminator(end) {
		return &TildeExprUserHome{User: p.input[pos:end]}, end, true
	}
	return nil, pos, false
}

// parseDirStackIndex parses the digits of an index in the directory stack.
// It returns false when there are no digits, or when the number does not fit
// in an int.
func parseDirStackIndex(digits string) (int, bool) {
	n, err := strconv.ParseInt(digits, 10, 0)
	return int(n), err == nil
}

// atTildeTerminator is the lookahead &tilde_terminator().
func (p *wordParser) atTildeTerminator(pos int) bool {
	p.quiet()
	_, ok := p.tildeTerminator(pos)
	p.loud()
	return ok
}

// tildeTerminator matches what ends a tilde expression.
//
//	rule tilde_terminator() = ['/' | ':' | ';' | '}'] / ![_]
//
// The port departs from brush here. As in bash, a tilde prefix runs to the
// next "/" or ":", or to the end of the word, so that ~; and ~} are text.
func (p *wordParser) tildeTerminator(pos int) (int, bool) {
	if _, end, ok := p.char(pos, isTildeTerminatorChar, reprTildeTerminatorChar); ok {
		return end, true
	}
	return p.atEOF(pos)
}

// tildeExprsAtWordStartEnabled tests that the options expand a tilde at the
// start of a word.
//
//	rule tilde_exprs_at_word_start_enabled() -> () =
//	    &[_] {? if parser_options.tilde_expansion_at_word_start { Ok(()) } else { Err("no tilde expansion at word start") } }
func (p *wordParser) tildeExprsAtWordStartEnabled(pos int) bool {
	return p.gate(pos, p.options.TildeExpansionAtWordStart, "no tilde expansion at word start")
}

// tildeExprsAfterColonEnabled tests that the options expand a tilde after a
// colon.
//
//	rule tilde_exprs_after_colon_enabled() -> () =
//	    &[_] {? if parser_options.tilde_expansion_after_colon { Ok(()) } else { Err("no tilde expansion after colon") } }
func (p *wordParser) tildeExprsAfterColonEnabled(pos int) bool {
	return p.gate(pos, p.options.TildeExpansionAfterColon, "no tilde expansion after colon")
}

// nonPosixExtensionsEnabled tests that the options allow the syntax that sh
// does not have.
//
//	rule non_posix_extensions_enabled() -> () =
//	    &[_] {? if !parser_options.sh_mode { Ok(()) } else { Err("posix") } }
func (p *wordParser) nonPosixExtensionsEnabled(pos int) bool {
	return p.gate(pos, !p.options.ShMode, "posix")
}

// commandSubstitution parses a command substitution, $(...) or `...`.
//
//	pub(crate) rule command_substitution() -> WordPiece =
//	    "$(" c:command_substitution_body() ")" { WordPiece::CommandSubstitution(c.to_owned()) } /
//	    "`" c:backquoted_command() "`" { WordPiece::BackquotedCommandSubstitution(c) }
//
// The port also reads the ${ command; } and ${| command; } of bash 5.3
// here (WordPieceFunctionSubstitution).
func (p *wordParser) commandSubstitution(pos int) (WordPiece, int, bool) {
	if piece, end, ok := p.functionSubstitution(pos); ok {
		return piece, end, true
	}
	if next, ok := p.lit(pos, "$("); ok {
		if body, next, ok := p.commandSubstitutionBody(next); ok {
			if end, ok := p.lit(next, ")"); ok {
				return &WordPieceCommandSubstitution{Command: body}, end, true
			}
		}
	}
	if next, ok := p.lit(pos, "`"); ok {
		command, next := p.backquotedCommand(next)
		if end, ok := p.lit(next, "`"); ok {
			return &WordPieceBackquotedCommandSubstitution{Command: command}, end, true
		}
	}
	return nil, pos, false
}

// functionSubstitution parses a ${ command; } or a ${| command; }. The
// tokenizer finds where the command ends, at a "}" where a reserved word
// can be. It records no failure. It is not a rule of brush (W42).
func (p *wordParser) functionSubstitution(pos int) (WordPiece, int, bool) {
	if !strings.HasPrefix(p.input[pos:], "${") || len(p.input) < pos+3 {
		return nil, pos, false
	}
	start := pos + 2
	c := rune(p.input[start])
	if !isFunctionSubstitutionChar(c) {
		return nil, pos, false
	}
	value := c == '|'
	if value {
		start++
	}
	body, err := expansionBody(p.input[start:], p.options.TokenizerOptions(), expFunctionSubstitution)
	if err != nil {
		return nil, pos, false
	}
	end := start + len(body) + 1
	if end > len(p.input) {
		return nil, pos, false
	}
	return &WordPieceFunctionSubstitution{Command: body, Value: value}, end, true
}

// commandSubstitutionBody matches the command of a command substitution, up
// to the ")" that closes it. The tokenizer finds where the command ends, and
// skips the bodies of here-documents. It is a rule that brush writes in
// Rust, and that reports no failure.
//
//	rule command_substitution_body() -> &'input str = #{|input, pos| { ... }}
func (p *wordParser) commandSubstitutionBody(pos int) (string, int, bool) {
	body, err := commandSubstitutionBody(p.input[pos:], p.options.TokenizerOptions())
	if err != nil {
		return "", pos, false
	}
	return body, pos + len(body), true
}

// backquotedCommand parses the command of a command substitution in
// backquotes. It always matches.
//
//	rule backquoted_command() -> String =
//	    chars:(backquoted_char()*) {
//	        let mut command: String = chars.into_iter().collect();
//	        if command.chars().rev().take_while(|c| *c == '\\').count() % 2 == 1 {
//	            command.push('\\');
//	        }
//	        command
//	    }
//
// The tokenizer of brush reports a backslash at the end of the input as an
// escape that is not terminated, but bash reads it as text. So a backslash
// that is left at the end of the command is escaped, to keep it as text.
func (p *wordParser) backquotedCommand(pos int) (string, int) {
	var b strings.Builder
	for {
		s, end, ok := p.backquotedChar(pos)
		if !ok {
			break
		}
		b.WriteString(s)
		pos = end
	}
	command := b.String()
	trailing := len(command) - len(strings.TrimRight(command, `\`))
	if trailing%2 == 1 {
		command += `\`
	}
	return command, pos
}

// backquotedChar parses one character of a command in backquotes. As in
// bash, a backslash is removed before "$", "`" and "\" only, and in double
// quotes before a '"' too. It stays in a here-document, and in the word of a
// ${...} in double quotes, when no double quotes of their own are around the
// backquotes. brush keeps the backslash before a '"'.
//
//	rule backquoted_char() -> &'input str =
//	    "\\" s:$(['$' | '`' | '\\']) { s } /
//	    s:$([^'`']) { s }
func (p *wordParser) backquotedChar(pos int) (string, int, bool) {
	if next, ok := p.lit(pos, `\`); ok {
		if _, end, ok := p.char(next, isBackquoteEscapable, reprBackquoteEscapable); ok {
			return p.input[next:end], end, true
		}
		if end, ok := p.lit(next, `"`); ok && p.dquoteSeq > 0 {
			return `"`, end, true
		}
	}
	if _, end, ok := p.char(pos, notBackquote, reprNotBackquote); ok {
		return p.input[pos:end], end, true
	}
	return "", pos, false
}

// arithmeticExpansion parses an arithmetic expansion, $((...)).
//
//	rule arithmetic_expansion() -> WordPiece =
//	    "$((" e:$(arithmetic_word(<"))">)) "))" { WordPiece::ArithmeticExpression(ast::UnexpandedArithmeticExpr { value: e.to_owned() } ) }
func (p *wordParser) arithmeticExpansion(pos int) (WordPiece, int, bool) {
	start, ok := p.lit(pos, "$((")
	if !ok {
		return nil, pos, false
	}
	exprEnd := p.arithmeticWord(start, p.stopAtLit("))"))
	end, ok := p.lit(exprEnd, "))")
	if !ok {
		return nil, pos, false
	}
	return &WordPieceArithmeticExpression{Expr: UnexpandedArithmeticExpr{Value: p.input[start:exprEnd]}}, end, true
}

// legacyArithmeticExpansion parses an arithmetic expansion in the old form,
// $[...].
//
//	rule legacy_arithmetic_expansion() -> WordPiece =
//	    "$[" e:legacy_arithmetic_expansion_body() "]" { WordPiece::ArithmeticExpression(ast::UnexpandedArithmeticExpr { value: e.to_owned() } ) }
func (p *wordParser) legacyArithmeticExpansion(pos int) (WordPiece, int, bool) {
	start, ok := p.lit(pos, "$[")
	if !ok {
		return nil, pos, false
	}
	body, exprEnd, ok := p.legacyArithmeticExpansionBody(start)
	if !ok {
		return nil, pos, false
	}
	end, ok := p.lit(exprEnd, "]")
	if !ok {
		return nil, pos, false
	}
	if p.dquoteSeq > 0 && hasUnescapedQuote(body) {
		// When bash expands double quotes, it ends them at a '"' in a
		// $[...], as string_extract_double_quoted passes only $(...) and
		// ${...} through. The $[ then has no "]", a bad substitution.
		// brush reads the expression. The port departs from it here.
		return &WordPieceBadSubstitution{Text: p.input[pos:end]}, end, true
	}
	if p.dquoteSeq > 0 {
		// The backslash of a \" goes with the double quotes, and the '"'
		// is a quote of the expression, which its expansion removes.
		body = strings.ReplaceAll(body, `\"`, `"`)
	}
	return &WordPieceArithmeticExpression{Expr: UnexpandedArithmeticExpr{Value: body}}, end, true
}

// legacyArithmeticExpansionBody matches the expression of $[...], up to the
// "]" that closes it. The tokenizer counts the brackets with no recursion.
// It is a rule that brush writes in Rust, and that reports no failure.
//
//	rule legacy_arithmetic_expansion_body() -> &'input str = #{|input, pos| { ... }}
func (p *wordParser) legacyArithmeticExpansionBody(pos int) (string, int, bool) {
	body, err := legacyArithmeticExpansionBody(p.input[pos:], p.options.TokenizerOptions())
	if err != nil {
		return "", pos, false
	}
	return body, pos + len(body), true
}

// hasUnescapedQuote reports whether text holds a '"' that no backslash
// escapes.
func hasUnescapedQuote(text string) bool {
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '\\':
			i++
		case '"':
			return true
		}
	}
	return false
}
