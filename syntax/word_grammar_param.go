package syntax

// This file ports src/word.rs of brush-parser.
//
// It holds the rules of the grammar of words that parse a parameter
// expansion. See word_grammar.go.

import (
	"strconv"
	"strings"
)

// parameterExpansion parses a parameter expansion, ${...} or $name. It
// parses a "$" that starts no expansion as text.
//
// brush keeps the result of this rule for each position (#[cache]). Each
// ${...} can match about 20 forms of expression, and without the cache a
// failure in one, such as a $( that is not closed, is found again by each
// form at each level of nesting.
//
//	#[cache]
//	rule parameter_expansion() -> WordPiece =
//	    "${" e:parameter_expression() "}" {
//	        WordPiece::ParameterExpansion(e)
//	    } /
//	    "$" parameter:unbraced_parameter() {
//	        WordPiece::ParameterExpansion(ParameterExpr::Parameter { parameter, indirect: false })
//	    } /
//	    !expansion_opener() "$" !['\''] {
//	        WordPiece::Text("$".to_owned())
//	    }
//
// The port departs from brush in one place (W29). brush reads a ${...} that
// matches no form, such as ${x!} or a ${ that is not closed, as the text
// "$" and the text after it. In bash, "${" always starts an expansion, and
// bash reports a bad substitution when it expands such a word. After the
// first alternative fails, the port reads all of it as a
// WordPieceBadSubstitution, which expansion reports when it reaches it.
func (p *wordParser) parameterExpansion(pos int) (WordPiece, int, bool) {
	if c, ok := p.parameterExpansionCache[pos]; ok {
		return c.piece, c.end, c.ok
	}
	piece, end, ok := p.parameterExpansionUncached(pos)
	if p.parameterExpansionCache == nil {
		p.parameterExpansionCache = make(map[int]cachedWordPiece)
	}
	p.parameterExpansionCache[pos] = cachedWordPiece{piece: piece, end: end, ok: ok}
	return piece, end, ok
}

// parameterExpansionUncached is the body of parameterExpansion, without
// the cache.
func (p *wordParser) parameterExpansionUncached(pos int) (WordPiece, int, bool) {
	if piece, end, ok := p.extquoteExpansion(pos); ok {
		return piece, end, true
	}
	if next, ok := p.lit(pos, "${"); ok {
		if expr, next, ok := p.parameterExpression(next); ok {
			if end, ok := p.lit(next, "}"); ok {
				return &WordPieceParameterExpansion{Expr: expr}, end, true
			}
		}
		if end, ok := p.badSubstitution(next); ok {
			return &WordPieceBadSubstitution{Text: p.input[pos:end]}, end, true
		}
	}
	if next, ok := p.lit(pos, "$"); ok {
		if param, end, ok := p.unbracedParameter(next); ok {
			return &WordPieceParameterExpansion{Expr: &ParameterExprParameter{Parameter: param}}, end, true
		}
	}
	p.quiet()
	_, opener := p.expansionOpener(pos)
	p.loud()
	if !opener {
		if end, ok := p.lit(pos, "$"); ok {
			p.quiet()
			_, _, quote := p.char(end, func(c rune) bool { return c == '\'' }, `['\'']`)
			p.loud()
			if !quote || p.options.NoDollarQuotes {
				return &WordPieceText{Text: "$"}, end, true
			}
		}
	}
	return nil, pos, false
}

// extquoteExpansion parses a ${...} that holds a $'...', after the
// rewrite of [extquote], as bash reads it. The body of a here-document
// follows [extquoteHereDoc]. The word of a ${...} in it and a prompt have
// no rewrite. It does not match when the rewrite changes nothing. It is
// not a rule of brush.
func (p *wordParser) extquoteExpansion(pos int) (WordPiece, int, bool) {
	next, ok := p.lit(pos, "${")
	if !ok || p.options.NoDollarQuotes || !strings.Contains(p.input[next:], "$'") {
		// With NoDollarQuotes, a $'...' is no quote that extquote can
		// rewrite.
		return nil, pos, false
	}
	end, ok := p.badSubstitution(next)
	if !ok {
		return nil, pos, false
	}
	text := p.input[pos:end]
	if !strings.HasSuffix(text, "}") {
		return nil, pos, false
	}
	var rewritten string
	switch {
	case !p.text || p.textKind == DoubleQuotedTextWordInDoubleQuotes:
		rewritten = extquote(text, p.dquote > 0)
	case p.textKind == DoubleQuotedTextHereDoc:
		rewritten = extquoteHereDoc(text)
	default:
		return nil, pos, false
	}
	if rewritten == text {
		return nil, pos, false
	}
	sub := &wordParser{input: rewritten, options: p.options, dquote: p.dquote, dquoteSeq: p.dquoteSeq, sqText: p.sqText, text: p.text, textKind: p.textKind}
	sub.errs.suppress = 1
	piece, subEnd, ok := sub.parameterExpansionUncached(0)
	if !ok || subEnd != len(rewritten) {
		return nil, pos, false
	}
	return piece, end, true
}

// badSubstitution matches the rest of a ${...} that matches no form of
// parameter expression, from the position after "${" to the "}" that
// closes it. As in bash, a "{" in it needs a "}" of its own before the
// one that closes it, and quotes and expansions in it are read as in a
// word. When no "}" closes it, it runs to the end of the text, as bash
// reads a ${ that is not closed in the body of a here-document or in a
// prompt. It does not match when it meets a $( or a $[ that does not
// parse, so that the word fails as it does in brush, and as bash fails
// to read it. It records no failure. It is not a rule of brush (W29).
func (p *wordParser) badSubstitution(pos int) (int, bool) {
	p.quiet()
	defer p.loud()
	depth := 0
	for {
		_, next := p.word(pos, p.stopAt("{}", `['{' | '}']`))
		if end, ok := p.lit(next, "{"); ok {
			depth++
			pos = end
			continue
		}
		end, ok := p.lit(next, "}")
		switch {
		case !ok:
			if _, opener := p.expansionOpener(next); opener {
				return pos, false
			}
			return len(p.input), true
		case depth == 0:
			return end, true
		}
		depth--
		pos = end
	}
}

// expansionOpener matches "$(" or "$[". As in bash, these always start an
// expansion, whose end the tokenizer finds. If none parses, the text is
// wrong, and its "$" is not text.
//
//	rule expansion_opener() = "$" ['(' | '[']
func (p *wordParser) expansionOpener(pos int) (int, bool) {
	next, ok := p.lit(pos, "$")
	if !ok {
		return pos, false
	}
	_, end, ok := p.char(next, func(c rune) bool { return c == '(' || c == '[' }, reprExpansionOpenerBracket)
	if !ok {
		return pos, false
	}
	return end, true
}

// indirectParameter parses the start of most forms of parameter expression:
//
//	indirect:parameter_indirection() parameter:parameter()
func (p *wordParser) indirectParameter(pos int) (bool, Parameter, int, bool) {
	indirect, next := p.parameterIndirection(pos)
	param, end, ok := p.parameter(next)
	if !ok {
		return false, nil, pos, false
	}
	return indirect, param, end, true
}

// parameterExpression parses the expression between the braces of ${...}.
//
//	rule parameter_expression() -> ParameterExpr =
//	    indirect:parameter_indirection() parameter:parameter() test_type:parameter_test_type() "-" default_value:parameter_expression_word()? {
//	        ParameterExpr::UseDefaultValues { parameter, indirect, test_type, default_value }
//	    } /
//	    indirect:parameter_indirection() parameter:parameter() test_type:parameter_test_type() "=" default_value:parameter_expression_word()? {
//	        ParameterExpr::AssignDefaultValues { parameter, indirect, test_type, default_value }
//	    } /
//	    indirect:parameter_indirection() parameter:parameter() test_type:parameter_test_type() "?" error_message:parameter_expression_word()? {
//	        ParameterExpr::IndicateErrorIfNullOrUnset { parameter, indirect, test_type, error_message }
//	    } /
//	    indirect:parameter_indirection() parameter:parameter() test_type:parameter_test_type() "+" alternative_value:parameter_expression_word()? {
//	        ParameterExpr::UseAlternativeValue { parameter, indirect, test_type, alternative_value }
//	    } /
//	    "#" parameter:parameter() {
//	        ParameterExpr::ParameterLength { parameter, indirect: false }
//	    } /
//	    indirect:parameter_indirection() parameter:parameter() "%%" pattern:parameter_expression_word()? {
//	        ParameterExpr::RemoveLargestSuffixPattern { parameter, indirect, pattern }
//	    } /
//	    indirect:parameter_indirection() parameter:parameter() "%" pattern:parameter_expression_word()? {
//	        ParameterExpr::RemoveSmallestSuffixPattern { parameter, indirect, pattern }
//	    } /
//	    indirect:parameter_indirection() parameter:parameter() "##" pattern:parameter_expression_word()? {
//	        ParameterExpr::RemoveLargestPrefixPattern { parameter, indirect, pattern }
//	    } /
//	    indirect:parameter_indirection() parameter:parameter() "#" pattern:parameter_expression_word()? {
//	        ParameterExpr::RemoveSmallestPrefixPattern { parameter, indirect, pattern }
//	    } /
//	    non_posix_extensions_enabled() e:non_posix_parameter_expression() { e } /
//	    indirect:parameter_indirection() parameter:parameter() {
//	        ParameterExpr::Parameter { parameter, indirect }
//	    }
//
// The rule parameter_expression_word always matches, so the value of each
// form is never None.
//
// The port departs from brush for the length of a special parameter. bash
// reads ${#-} and ${#?} as the length of $- and of $?, where brush reads
// $# with an empty default or error. bash reads ${#%}, ${#:}, ${#=},
// ${#+}, ${#/} and a ${#...} that changes case as a bad substitution,
// where brush reads $# with an empty operand.
//
// The length is the form only when the "}" follows the parameter. bash
// reads ${###} as $# with the pattern # removed, and ${##2} as $# with
// the pattern 2 removed. brush reads the length of $#, and then fails at
// the text after it.
func (p *wordParser) parameterExpression(pos int) (ParameterExpr, int, bool) {
	// A "'" is a quote again in a nested ${...}, until operandWord says
	// otherwise.
	saved := p.sqText
	p.sqText = false
	defer func() { p.sqText = saved }()
	if rest := p.input[pos:]; len(rest) >= 3 && rest[0] == '#' {
		switch {
		case rest[2] == '}' && rest[1] == '-':
			return &ParameterExprParameterLength{Parameter: &ParameterSpecial{Param: &SpecialParameterCurrentOptionFlags{}}}, pos + 2, true
		case rest[2] == '}' && rest[1] == '?':
			return &ParameterExprParameterLength{Parameter: &ParameterSpecial{Param: &SpecialParameterLastExitStatus{}}}, pos + 2, true
		case rest[2] == '}' && strings.IndexByte("%:=+/", rest[1]) >= 0,
			strings.IndexByte("^,~", rest[1]) >= 0:
			return nil, pos, false
		}
	}
	for _, op := range []string{"-", "=", "?", "+"} {
		indirect, param, next, ok := p.indirectParameter(pos)
		if !ok {
			continue
		}
		testType, next := p.parameterTestType(next)
		next, ok = p.lit(next, op)
		if !ok {
			continue
		}
		value, end := p.operandWord(next, false)
		switch op {
		case "-":
			return &ParameterExprUseDefaultValues{Parameter: param, Indirect: indirect, TestType: testType, DefaultValue: &value}, end, true
		case "=":
			return &ParameterExprAssignDefaultValues{Parameter: param, Indirect: indirect, TestType: testType, DefaultValue: &value}, end, true
		case "?":
			return &ParameterExprIndicateErrorIfNullOrUnset{Parameter: param, Indirect: indirect, TestType: testType, ErrorMessage: &value}, end, true
		default:
			return &ParameterExprUseAlternativeValue{Parameter: param, Indirect: indirect, TestType: testType, AlternativeValue: &value}, end, true
		}
	}
	if next, ok := p.lit(pos, "#"); ok {
		if param, end, ok := p.parameter(next); ok && strings.HasPrefix(p.input[end:], "}") {
			return &ParameterExprParameterLength{Parameter: param}, end, true
		}
	}
	for _, op := range []string{"%%", "%", "##", "#"} {
		indirect, param, next, ok := p.indirectParameter(pos)
		if !ok {
			continue
		}
		next, ok = p.lit(next, op)
		if !ok {
			continue
		}
		pattern, end := p.operandWord(next, true)
		switch op {
		case "%%":
			return &ParameterExprRemoveLargestSuffixPattern{Parameter: param, Indirect: indirect, Pattern: &pattern}, end, true
		case "%":
			return &ParameterExprRemoveSmallestSuffixPattern{Parameter: param, Indirect: indirect, Pattern: &pattern}, end, true
		case "##":
			return &ParameterExprRemoveLargestPrefixPattern{Parameter: param, Indirect: indirect, Pattern: &pattern}, end, true
		default:
			return &ParameterExprRemoveSmallestPrefixPattern{Parameter: param, Indirect: indirect, Pattern: &pattern}, end, true
		}
	}
	if p.nonPosixExtensionsEnabled(pos) {
		if expr, end, ok := p.nonPosixParameterExpression(pos); ok {
			return expr, end, true
		}
	}
	if indirect, param, end, ok := p.indirectParameter(pos); ok {
		return &ParameterExprParameter{Parameter: param, Indirect: indirect}, end, true
	}
	return nil, pos, false
}

// parameterTestType parses the ":" of a test that the parameter is unset or
// empty. It always matches.
//
//	rule parameter_test_type() -> ParameterTestType =
//	    colon:":"? {
//	        if colon.is_some() {
//	            ParameterTestType::UnsetOrNull
//	        } else {
//	            ParameterTestType::Unset
//	        }
//	    }
func (p *wordParser) parameterTestType(pos int) (ParameterTestType, int) {
	if end, ok := p.lit(pos, ":"); ok {
		return ParameterTestTypeUnsetOrNull, end
	}
	return ParameterTestTypeUnset, pos
}

// nonPosixParameterExpression parses the forms of parameter expression that
// sh does not have.
//
//	rule non_posix_parameter_expression() -> ParameterExpr =
//	    "!" variable_name:variable_name() "[*]" {
//	        ParameterExpr::MemberKeys { variable_name: variable_name.to_owned(), concatenate: true }
//	    } /
//	    "!" variable_name:variable_name() "[@]" {
//	        ParameterExpr::MemberKeys { variable_name: variable_name.to_owned(), concatenate: false }
//	    } /
//	    indirect:parameter_indirection() parameter:parameter() ":" offset:substring_offset() length:(":" l:substring_length() { l })? {
//	        ParameterExpr::Substring { parameter, indirect, offset, length }
//	    } /
//	    indirect:parameter_indirection() parameter:parameter() "@" op:non_posix_parameter_transformation_op() {
//	        ParameterExpr::Transform { parameter, indirect, op }
//	    } /
//	    "!" prefix:variable_name() "*" {
//	        ParameterExpr::VariableNames { prefix: prefix.to_owned(), concatenate: true }
//	    } /
//	    "!" prefix:variable_name() "@" {
//	        ParameterExpr::VariableNames { prefix: prefix.to_owned(), concatenate: false }
//	    } /
//	    indirect:parameter_indirection() parameter:parameter() "/#" pattern:parameter_search_pattern() replacement:parameter_replacement_str()? {
//	        ParameterExpr::ReplaceSubstring { parameter, indirect, pattern, replacement, match_kind: SubstringMatchKind::Prefix }
//	    } /
//	    indirect:parameter_indirection() parameter:parameter() "/%" pattern:parameter_search_pattern() replacement:parameter_replacement_str()? {
//	        ParameterExpr::ReplaceSubstring { parameter, indirect, pattern, replacement, match_kind: SubstringMatchKind::Suffix }
//	    } /
//	    indirect:parameter_indirection() parameter:parameter() "//" pattern:parameter_search_pattern() replacement:parameter_replacement_str()? {
//	        ParameterExpr::ReplaceSubstring { parameter, indirect, pattern, replacement, match_kind: SubstringMatchKind::Anywhere }
//	    } /
//	    indirect:parameter_indirection() parameter:parameter() "/" pattern:parameter_search_pattern() replacement:parameter_replacement_str()? {
//	        ParameterExpr::ReplaceSubstring { parameter, indirect, pattern, replacement, match_kind: SubstringMatchKind::FirstOccurrence }
//	    } /
//	    indirect:parameter_indirection() parameter:parameter() "^^" pattern:parameter_expression_word()? {
//	        ParameterExpr::UppercasePattern { parameter, indirect, pattern }
//	    } /
//	    indirect:parameter_indirection() parameter:parameter() "^" pattern:parameter_expression_word()? {
//	        ParameterExpr::UppercaseFirstChar { parameter, indirect, pattern }
//	    } /
//	    indirect:parameter_indirection() parameter:parameter() ",," pattern:parameter_expression_word()? {
//	        ParameterExpr::LowercasePattern { parameter, indirect, pattern }
//	    } /
//	    indirect:parameter_indirection() parameter:parameter() "," pattern:parameter_expression_word()? {
//	        ParameterExpr::LowercaseFirstChar { parameter, indirect, pattern }
//	    }
//
// The port adds two forms after these, which bash has and brush does not
// (W29): ${x~~pattern} and ${x~pattern} change the case of each character
// that the pattern matches, or of the first character.
//
// The port also departs from brush in ${!name[@]} and ${!name[*]}: they
// list the keys only when the "}" follows. Otherwise, as in bash, "!" is an
// indirection, so that ${!name[@]@Q} and ${!name[@]:1} parse. brush makes
// them bad substitutions.
//
// A substring needs text between its ":" and the "}". As in bash, ${x:}
// is a bad substitution, and ${x: } and ${x::} are not. brush reads ${x:}
// as the offset 0.
func (p *wordParser) nonPosixParameterExpression(pos int) (ParameterExpr, int, bool) {
	for _, keys := range []string{"[*]", "[@]"} {
		if name, end, ok := p.bangVariableName(pos, keys); ok && p.peekLit(end, "}") {
			return &ParameterExprMemberKeys{VariableName: name, Concatenate: keys == "[*]"}, end, true
		}
	}
	if indirect, param, next, ok := p.indirectParameter(pos); ok {
		if next, ok := p.lit(next, ":"); ok && !p.peekLit(next, "}") {
			offset, end := p.substringOffset(next)
			var length *UnexpandedArithmeticExpr
			if next, ok := p.lit(end, ":"); ok {
				l, next := p.substringLength(next)
				length, end = &l, next
			}
			return &ParameterExprSubstring{Parameter: param, Indirect: indirect, Offset: offset, Length: length}, end, true
		}
	}
	if indirect, param, next, ok := p.indirectParameter(pos); ok {
		if next, ok := p.lit(next, "@"); ok {
			if op, end, ok := p.nonPosixParameterTransformationOp(next); ok {
				return &ParameterExprTransform{Parameter: param, Indirect: indirect, Op: op}, end, true
			}
		}
	}
	for _, suffix := range []string{"*", "@"} {
		if prefix, end, ok := p.bangVariableName(pos, suffix); ok {
			return &ParameterExprVariableNames{Prefix: prefix, Concatenate: suffix == "*"}, end, true
		}
	}
	replacements := []struct {
		op   string
		kind SubstringMatchKind
	}{
		{"/#", SubstringMatchKindPrefix},
		{"/%", SubstringMatchKindSuffix},
		{"//", SubstringMatchKindAnywhere},
		{"/", SubstringMatchKindFirstOccurrence},
	}
	for _, r := range replacements {
		indirect, param, next, ok := p.indirectParameter(pos)
		if !ok {
			continue
		}
		next, ok = p.lit(next, r.op)
		if !ok {
			continue
		}
		start := next
		if r.op == "//" || r.op == "/" {
			// As in bash, a "/" that starts the pattern is a part of it,
			// as in ${x///a/}, whose pattern is /a. brush reads an empty
			// pattern there.
			if after, ok := p.lit(next, "/"); ok {
				next = after
			}
		}
		_, end := p.parameterSearchPattern(next)
		pattern := p.input[start:end]
		var replacement *string
		if s, next, ok := p.parameterReplacementStr(end); ok {
			replacement, end = &s, next
		}
		return &ParameterExprReplaceSubstring{Parameter: param, Indirect: indirect, Pattern: pattern, Replacement: replacement, MatchKind: r.kind}, end, true
	}
	for _, op := range []string{"^^", "^", ",,", ",", "~~", "~"} {
		indirect, param, next, ok := p.indirectParameter(pos)
		if !ok {
			continue
		}
		next, ok = p.lit(next, op)
		if !ok {
			continue
		}
		pattern, end := p.operandWord(next, true)
		switch op {
		case "^^":
			return &ParameterExprUppercasePattern{Parameter: param, Indirect: indirect, Pattern: &pattern}, end, true
		case "^":
			return &ParameterExprUppercaseFirstChar{Parameter: param, Indirect: indirect, Pattern: &pattern}, end, true
		case ",,":
			return &ParameterExprLowercasePattern{Parameter: param, Indirect: indirect, Pattern: &pattern}, end, true
		case ",":
			return &ParameterExprLowercaseFirstChar{Parameter: param, Indirect: indirect, Pattern: &pattern}, end, true
		case "~~":
			return &ParameterExprToggleCasePattern{Parameter: param, Indirect: indirect, Pattern: &pattern}, end, true
		default:
			return &ParameterExprToggleCaseFirstChar{Parameter: param, Indirect: indirect, Pattern: &pattern}, end, true
		}
	}
	return nil, pos, false
}

// bangVariableName parses "!", a variable name and the literal suffix, a
// sequence that four forms of nonPosixParameterExpression start with.
func (p *wordParser) bangVariableName(pos int, suffix string) (string, int, bool) {
	next, ok := p.lit(pos, "!")
	if !ok {
		return "", pos, false
	}
	name, next, ok := p.variableName(next)
	if !ok {
		return "", pos, false
	}
	end, ok := p.lit(next, suffix)
	if !ok {
		return "", pos, false
	}
	return name, end, true
}

// parameterIndirection parses the "!" of an indirect expansion. It always
// matches, and returns false when there is no "!".
//
//	rule parameter_indirection() -> bool =
//	    non_posix_extensions_enabled() "!" { true } /
//	    { false }
//
// The port departs from brush here (W29). brush reads each "!" as an
// indirection, so ${!} does not parse, and ${!-x} does not either. bash
// reads "!" as an indirection only before a name, a digit, "@" or "*", and
// before "#" or "?" outside the POSIX mode. Before anything else, "!" is
// the parameter $!, as in ${!}, ${!-x} and ${!:1}. The port follows bash.
func (p *wordParser) parameterIndirection(pos int) (bool, int) {
	if p.nonPosixExtensionsEnabled(pos) {
		if end, ok := p.lit(pos, "!"); ok && p.startsIndirection(end) {
			return true, end
		}
	}
	return false, pos
}

// startsIndirection reports whether the character at pos can follow the
// "!" of an indirect expansion, as the macro VALID_INDIR_PARAM and the
// function parameter_brace_expand of bash test it. It records no failure.
func (p *wordParser) startsIndirection(pos int) bool {
	if pos >= len(p.input) {
		return false
	}
	switch c := p.input[pos]; {
	case isNameChar(rune(c)), c == '@', c == '*':
		return true
	case c == '#', c == '?':
		return !p.options.PosixMode
	}
	return false
}

// nonPosixParameterTransformationOp parses the letter of ${x@op}.
//
//	rule non_posix_parameter_transformation_op() -> ParameterTransformOp =
//	    "U" { ParameterTransformOp::ToUpperCase } /
//	    "u" { ParameterTransformOp::CapitalizeInitial } /
//	    "L" { ParameterTransformOp::ToLowerCase } /
//	    "Q" { ParameterTransformOp::Quoted } /
//	    "E" { ParameterTransformOp::ExpandEscapeSequences } /
//	    "P" { ParameterTransformOp::PromptExpand } /
//	    "A" { ParameterTransformOp::ToAssignmentLogic } /
//	    "K" { ParameterTransformOp::PossiblyQuoteWithArraysExpanded { separate_words: false } } /
//	    "a" { ParameterTransformOp::ToAttributeFlags } /
//	    "k" { ParameterTransformOp::PossiblyQuoteWithArraysExpanded { separate_words: true } }
func (p *wordParser) nonPosixParameterTransformationOp(pos int) (ParameterTransformOp, int, bool) {
	for _, letter := range []string{"U", "u", "L", "Q", "E", "P", "A", "K", "a", "k"} {
		end, ok := p.lit(pos, letter)
		if !ok {
			continue
		}
		var op ParameterTransformOp
		switch letter {
		case "U":
			op = &ParameterTransformOpToUpperCase{}
		case "u":
			op = &ParameterTransformOpCapitalizeInitial{}
		case "L":
			op = &ParameterTransformOpToLowerCase{}
		case "Q":
			op = &ParameterTransformOpQuoted{}
		case "E":
			op = &ParameterTransformOpExpandEscapeSequences{}
		case "P":
			op = &ParameterTransformOpPromptExpand{}
		case "A":
			op = &ParameterTransformOpToAssignmentLogic{}
		case "K":
			op = &ParameterTransformOpPossiblyQuoteWithArraysExpanded{SeparateWords: false}
		case "a":
			op = &ParameterTransformOpToAttributeFlags{}
		default:
			op = &ParameterTransformOpPossiblyQuoteWithArraysExpanded{SeparateWords: true}
		}
		return op, end, true
	}
	return nil, pos, false
}

// unbracedParameter parses the parameter of $name, which has no braces.
//
//	rule unbraced_parameter() -> Parameter =
//	    p:unbraced_positional_parameter() { Parameter::Positional(p) } /
//	    p:special_parameter() { Parameter::Special(p) } /
//	    p:variable_name() { Parameter::Named(p.to_owned()) }
func (p *wordParser) unbracedParameter(pos int) (Parameter, int, bool) {
	if n, end, ok := p.unbracedPositionalParameter(pos); ok {
		return &ParameterPositional{N: n}, end, true
	}
	if sp, end, ok := p.specialParameter(pos); ok {
		return &ParameterSpecial{Param: sp}, end, true
	}
	if name, end, ok := p.variableName(pos); ok {
		return &ParameterNamed{Name: name}, end, true
	}
	return nil, pos, false
}

// parameter parses a parameter in braces. The index of an array is not
// syntax of sh.
//
//	pub(crate) rule parameter() -> Parameter =
//	    p:positional_parameter() { Parameter::Positional(p) } /
//	    p:special_parameter() { Parameter::Special(p) } /
//	    non_posix_extensions_enabled() p:variable_name() "[@]" { Parameter::NamedWithAllIndices { name: p.to_owned(), concatenate: false } } /
//	    non_posix_extensions_enabled() p:variable_name() "[*]" { Parameter::NamedWithAllIndices { name: p.to_owned(), concatenate: true } } /
//	    non_posix_extensions_enabled() p:variable_name() "[" index:array_index() "]" {?
//	        Ok(Parameter::NamedWithIndex { name: p.to_owned(), index: index.to_owned() })
//	    } /
//	    p:variable_name() { Parameter::Named(p.to_owned()) }
func (p *wordParser) parameter(pos int) (Parameter, int, bool) {
	if n, end, ok := p.positionalParameter(pos); ok {
		return &ParameterPositional{N: n}, end, true
	}
	if sp, end, ok := p.specialParameter(pos); ok {
		return &ParameterSpecial{Param: sp}, end, true
	}
	for _, all := range []string{"[@]", "[*]"} {
		if !p.nonPosixExtensionsEnabled(pos) {
			continue
		}
		name, next, ok := p.variableName(pos)
		if !ok {
			continue
		}
		if end, ok := p.lit(next, all); ok {
			return &ParameterNamedWithAllIndices{Name: name, Concatenate: all == "[*]"}, end, true
		}
	}
	if p.nonPosixExtensionsEnabled(pos) {
		if name, next, ok := p.variableName(pos); ok {
			if next, ok := p.lit(next, "["); ok {
				index, next := p.arrayIndex(next)
				if end, ok := p.lit(next, "]"); ok {
					return &ParameterNamedWithIndex{Name: name, Index: index}, end, true
				}
			}
		}
	}
	if name, end, ok := p.variableName(pos); ok {
		return &ParameterNamed{Name: name}, end, true
	}
	return nil, pos, false
}

// positionalParameter parses the number of a positional parameter in
// braces. A number that does not fit in a uint32 makes the rule fail.
//
//	rule positional_parameter() -> u32 =
//	    n:$(['1'..='9'](['0'..='9']*)) {? n.parse().or(Err("u32")) }
func (p *wordParser) positionalParameter(pos int) (uint32, int, bool) {
	_, next, ok := p.char(pos, isNonZeroDigit, "['1'..='9']")
	if !ok {
		return 0, pos, false
	}
	end := p.many0(next, isDigit, reprDigit)
	n, err := strconv.ParseUint(p.input[pos:end], 10, 32)
	if err != nil {
		p.errs.mark(end, "u32")
		return 0, pos, false
	}
	return uint32(n), end, true
}

// unbracedPositionalParameter parses the one digit of a positional
// parameter with no braces.
//
//	rule unbraced_positional_parameter() -> u32 =
//	    n:$(['1'..='9']) {? n.parse().or(Err("u32")) }
func (p *wordParser) unbracedPositionalParameter(pos int) (uint32, int, bool) {
	c, end, ok := p.char(pos, isNonZeroDigit, "['1'..='9']")
	if !ok {
		return 0, pos, false
	}
	return uint32(c - '0'), end, true
}

// specialParameter parses the character of a special parameter.
//
//	rule special_parameter() -> SpecialParameter =
//	    "@" { SpecialParameter::AllPositionalParameters { concatenate: false } } /
//	    "*" { SpecialParameter::AllPositionalParameters { concatenate: true } } /
//	    "#" { SpecialParameter::PositionalParameterCount } /
//	    "?" { SpecialParameter::LastExitStatus } /
//	    "-" { SpecialParameter::CurrentOptionFlags } /
//	    "$" { SpecialParameter::ProcessId } /
//	    "!" { SpecialParameter::LastBackgroundProcessId } /
//	    "0" { SpecialParameter::ShellName }
func (p *wordParser) specialParameter(pos int) (SpecialParameter, int, bool) {
	for _, c := range []string{"@", "*", "#", "?", "-", "$", "!", "0"} {
		end, ok := p.lit(pos, c)
		if !ok {
			continue
		}
		var sp SpecialParameter
		switch c {
		case "@":
			sp = &SpecialParameterAllPositionalParameters{Concatenate: false}
		case "*":
			sp = &SpecialParameterAllPositionalParameters{Concatenate: true}
		case "#":
			sp = &SpecialParameterPositionalParameterCount{}
		case "?":
			sp = &SpecialParameterLastExitStatus{}
		case "-":
			sp = &SpecialParameterCurrentOptionFlags{}
		case "$":
			sp = &SpecialParameterProcessID{}
		case "!":
			sp = &SpecialParameterLastBackgroundProcessID{}
		default:
			sp = &SpecialParameterShellName{}
		}
		return sp, end, true
	}
	return nil, pos, false
}

// variableName parses the name of a variable.
//
//	rule variable_name() -> &'input str =
//	    $(!['0'..='9'] ['_' | '0'..='9' | 'a'..='z' | 'A'..='Z']+)
func (p *wordParser) variableName(pos int) (string, int, bool) {
	p.quiet()
	_, _, digit := p.char(pos, isDigit, reprDigit)
	p.loud()
	if digit {
		return "", pos, false
	}
	end, ok := p.many1(pos, isNameChar, `['_' | '0'..='9' | 'a'..='z' | 'A'..='Z']`)
	if !ok {
		return "", pos, false
	}
	return p.input[pos:end], end, true
}

// substringOffset parses the offset of ${x:offset}. It always matches.
//
//	rule substring_offset() -> ast::UnexpandedArithmeticExpr =
//	    s:$(arithmetic_word(<[':' | '}']>)) { ast::UnexpandedArithmeticExpr { value: s.to_owned() } }
//
// The port departs from brush here, and in substringLength. As in bash, a
// ":" that ends a "?" of the conditional operator does not end the
// offset, so that ${x:j?1:0:j} has the offset j?1:0. brush ends it at the
// first ":".
func (p *wordParser) substringOffset(pos int) (UnexpandedArithmeticExpr, int) {
	end := p.substringArith(pos)
	return UnexpandedArithmeticExpr{Value: p.input[pos:end]}, end
}

// substringArith matches an arithmetic word up to a ":" or a "}", and on
// past each ":" that ends a "?" before it.
func (p *wordParser) substringArith(pos int) int {
	stop := p.stopAt(":}", `[':' | '}']`)
	end := p.arithmeticWord(pos, stop)
	for end < len(p.input) && p.input[end] == ':' && openTernaries(p.input[pos:end]) > 0 {
		end = p.arithmeticWord(end+1, stop)
	}
	return end
}

// openTernaries returns the number of "?" in the arithmetic text s that no
// ":" ends, outside parentheses, brackets, braces and quotes.
func openTernaries(s string) int {
	depth, open := 0, 0
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			} else if c == '\\' && quote == '"' {
				i++
			}
		case c == '\\':
			i++
		case c == '\'' || c == '"':
			quote = c
		case c == '(' || c == '[' || c == '{':
			depth++
		case c == ')' || c == ']' || c == '}':
			depth--
		case depth == 0 && c == '?':
			open++
		case depth == 0 && c == ':' && open > 0:
			open--
		}
	}
	return open
}

// substringLength parses the length of ${x:offset:length}. It always
// matches.
//
//	rule substring_length() -> ast::UnexpandedArithmeticExpr =
//	    s:$(arithmetic_word(<[':' | '}']>)) { ast::UnexpandedArithmeticExpr { value: s.to_owned() } }
func (p *wordParser) substringLength(pos int) (UnexpandedArithmeticExpr, int) {
	end := p.substringArith(pos)
	return UnexpandedArithmeticExpr{Value: p.input[pos:end]}, end
}

// parameterReplacementStr parses the "/" and the replacement of
// ${x/pattern/replacement}.
//
//	rule parameter_replacement_str() -> String =
//	    "/" s:$(word(<['}']>)) { s.to_owned() }
func (p *wordParser) parameterReplacementStr(pos int) (string, int, bool) {
	start, ok := p.lit(pos, "/")
	if !ok {
		return "", pos, false
	}
	_, end := p.word(start, p.stopAt("}", `['}']`))
	return p.input[start:end], end, true
}

// parameterSearchPattern parses the pattern of ${x/pattern/replacement}. It
// always matches.
//
//	rule parameter_search_pattern() -> String =
//	    s:$(word(<['}' | '/']>)) { s.to_owned() }
func (p *wordParser) parameterSearchPattern(pos int) (string, int) {
	_, end := p.word(pos, p.stopAt("}/", `['}' | '/']`))
	return p.input[pos:end], end
}

// parameterExpressionWord parses the word of a parameter expression, such
// as the word of ${x:-word}. It always matches.
//
//	rule parameter_expression_word() -> String =
//	    s:$(word(<['}']>)) { s.to_owned() }
func (p *wordParser) parameterExpressionWord(pos int) (string, int) {
	_, end := p.word(pos, p.stopAt("}", `['}']`))
	return p.input[pos:end], end
}

// operandWord parses the word after the operator of a parameter
// expression, as parameterExpressionWord does. pattern is true for an
// operator that takes a pattern, such as "#" or "/". In the POSIX mode, in
// double quotes, a "'" in the word of another operator is text, as bash
// reads it. brush reads it as a quote.
func (p *wordParser) operandWord(pos int, pattern bool) (string, int) {
	saved := p.sqText
	p.sqText = !pattern && p.options.PosixMode && p.dquote > 0
	defer func() { p.sqText = saved }()
	return p.parameterExpressionWord(pos)
}
