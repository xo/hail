package syntax

// This file ports src/word.rs of brush-parser.
//
// It holds the rules of the grammar of words that parse a word for brace
// expansion. See word_grammar.go.

import (
	"math"
	"strings"
)

// braceExpansions parses a word for brace expansion. It returns nil when no
// piece parses, which is the None of brush. The rule always matches, but the
// first alternative can stop before the end of the word, and then the parse
// fails.
//
//	pub(crate) rule brace_expansions() -> Option<Vec<BraceExpressionOrText>> =
//	    pieces:(brace_expansion_piece(<![_]>)+) { Some(pieces) } /
//	    [_]* { None }
func (p *wordParser) braceExpansions(pos int) ([]BraceExpressionOrText, int, bool) {
	var pieces []BraceExpressionOrText
	cur := pos
	for {
		piece, end, ok := p.braceExpansionPiece(cur, p.atEOF)
		if !ok {
			break
		}
		pieces = append(pieces, piece)
		cur = end
	}
	if len(pieces) > 0 {
		return pieces, cur, true
	}
	return nil, p.anyStar(pos), true
}

// braceExpansionPiece parses a whole brace expression, or text that is not a
// brace expression, up to stop.
//
//	rule brace_expansion_piece<T>(stop_condition: rule<T>) -> BraceExpressionOrText =
//	    expr:brace_expr() {
//	        BraceExpressionOrText::Expr(expr)
//	    } /
//	    text:$(non_brace_expr_text(<stop_condition()>)+) { BraceExpressionOrText::Text(text.to_owned()) }
func (p *wordParser) braceExpansionPiece(pos int, stop stopRule) (BraceExpressionOrText, int, bool) {
	if expr, end, ok := p.braceExpr(pos); ok {
		return &BraceExpressionOrTextExpr{Expr: expr}, end, true
	}
	end, ok := p.nonBraceExprText(pos, stop)
	if !ok {
		return nil, pos, false
	}
	for {
		next, ok := p.nonBraceExprText(end, stop)
		if !ok {
			break
		}
		end = next
	}
	return &BraceExpressionOrTextText{Text: p.input[pos:end]}, end, true
}

// nonBraceExprText matches text that holds no brace expression.
//
//	rule non_brace_expr_text<T>(stop_condition: rule<T>) -> () =
//	    !"{" word_piece(<['{'] {} / stop_condition() {}>) {} /
//	    !brace_expr() !stop_condition() "{" {}
//
// The port departs from brush here. As in bash, a ${...} is text up to the
// "}" that matches its "{", with each "{" and "}" in it counted, so that
// x{a,${u:-{1..2}}}y has the two members a and ${u:-{1..2}}. brush ends
// the ${...} at the first "}".
func (p *wordParser) nonBraceExprText(pos int, stop stopRule) (int, bool) {
	if end, ok := dollarBraceEnd(p.input, pos); ok {
		return end, true
	}
	if end, ok := p.shortDoubleQuotes(pos); ok {
		return end, true
	}
	if !p.peekLit(pos, "{") {
		inner := func(q int) (int, bool) {
			if _, end, ok := p.char(q, func(c rune) bool { return c == '{' }, `['{']`); ok {
				return end, true
			}
			return stop(q)
		}
		if _, end, ok := p.wordPiece(pos, inner); ok {
			return end, true
		}
	}
	p.quiet()
	_, _, blocked := p.braceExpr(pos)
	if !blocked {
		_, blocked = stop(pos)
	}
	p.loud()
	if blocked {
		return pos, false
	}
	return p.lit(pos, "{")
}

// shortDoubleQuotes matches double quotes at pos that end before the
// quotes that the grammar of words finds. bash looks for a brace expression
// before it parses the word, as brace_gobbler does, and ends double quotes
// at the next '"' that no backslash escapes. A "{" right after a "$" in
// them is text, and so is a $(...) in them. So the '"' in the ${...} of
// "${a["{1..2}"]}" ends the first quotes, and the brace expression after
// it is not in quotes. brush has no such rule.
func (p *wordParser) shortDoubleQuotes(pos int) (int, bool) {
	s := p.input
	if pos >= len(s) || s[pos] != '"' {
		return pos, false
	}
	end := -1
	for i := pos + 1; i < len(s); i++ {
		switch {
		case s[i] == '\\':
			i++
		case strings.HasPrefix(s[i:], "${"):
			i++
		case strings.HasPrefix(s[i:], "$("):
			body, err := commandSubstitutionBody(s[i+2:], p.options.TokenizerOptions())
			if err != nil {
				return pos, false
			}
			i += 2 + len(body)
		case s[i] == '"':
			end = i + 1
		}
		if end >= 0 {
			break
		}
	}
	if end < 0 {
		return pos, false
	}
	p.quiet()
	_, full, ok := p.wordPiece(pos, p.atEOF)
	p.loud()
	if ok && full <= end {
		return pos, false
	}
	return end, true
}

// braceExpr parses a whole brace expression, with no prefix and no suffix.
//
// brush keeps the result of this rule for each position (#[cache]). Each
// "{" is tried both as the start of a brace expression and as text, and each
// try parses the rest of the word again, so a run of "{" that are not closed
// takes time exponential in its length without the cache.
//
//	#[cache]
//	pub(crate) rule brace_expr() -> BraceExpression =
//	    "{" inner:brace_expr_inner() "}" { inner }
func (p *wordParser) braceExpr(pos int) (BraceExpression, int, bool) {
	if c, ok := p.braceExprCache[pos]; ok {
		return c.expr, c.end, c.ok
	}
	expr, end, ok := p.braceExprUncached(pos)
	if p.braceExprCache == nil {
		p.braceExprCache = make(map[int]cachedBraceExpr)
	}
	p.braceExprCache[pos] = cachedBraceExpr{expr: expr, end: end, ok: ok}
	return expr, end, ok
}

// braceExprUncached is the body of braceExpr, without the cache.
func (p *wordParser) braceExprUncached(pos int) (BraceExpression, int, bool) {
	next, ok := p.lit(pos, "{")
	if !ok {
		return nil, pos, false
	}
	inner, next, ok := p.braceExprInner(next)
	if !ok {
		return nil, pos, false
	}
	end, ok := p.lit(next, "}")
	if !ok {
		return nil, pos, false
	}
	return inner, end, true
}

// braceExprInner parses the text in the braces of a brace expression.
//
//	pub(crate) rule brace_expr_inner() -> BraceExpression =
//	    brace_text_list_expr() /
//	    seq:brace_sequence_expr() { vec![seq] }
func (p *wordParser) braceExprInner(pos int) (BraceExpression, int, bool) {
	if members, end, ok := p.braceTextListExpr(pos); ok {
		return members, end, true
	}
	seq, end, ok := p.braceSequenceExpr(pos)
	if !ok {
		return nil, pos, false
	}
	return BraceExpression{seq}, end, true
}

// braceTextListExpr parses two or more members of a brace expression, and
// the commas between them. It does not parse the braces.
//
//	pub(crate) rule brace_text_list_expr() -> BraceExpression =
//	    brace_text_list_member() **<2,> ","
func (p *wordParser) braceTextListExpr(pos int) (BraceExpression, int, bool) {
	var members BraceExpression
	cur := pos
	for {
		at := cur
		if len(members) > 0 {
			next, ok := p.lit(at, ",")
			if !ok {
				break
			}
			at = next
		}
		member, end, ok := p.braceTextListMember(at)
		if !ok {
			break
		}
		members = append(members, member)
		cur = end
	}
	if len(members) < 2 {
		return nil, pos, false
	}
	return members, cur, true
}

// braceTextListMember parses a member of a list in braces, without the
// comma or the brace after it. A member can be empty, and can hold text and
// nested brace expressions.
//
//	pub(crate) rule brace_text_list_member() -> BraceExpressionMember =
//	    &[',' | '}'] { BraceExpressionMember::Child(vec![BraceExpressionOrText::Text(String::new())]) } /
//	    child_pieces:(brace_expansion_piece(<[',' | '}']>)+) {
//	        BraceExpressionMember::Child(child_pieces)
//	    }
func (p *wordParser) braceTextListMember(pos int) (BraceExpressionMember, int, bool) {
	isEnd := func(c rune) bool { return c == ',' || c == '}' }
	p.quiet()
	_, _, atEnd := p.char(pos, isEnd, `[',' | '}']`)
	p.loud()
	if atEnd {
		return &BraceExpressionMemberChild{Children: []BraceExpressionOrText{&BraceExpressionOrTextText{Text: ""}}}, pos, true
	}
	stop := p.stopAt(",}", `[',' | '}']`)
	var children []BraceExpressionOrText
	cur := pos
	// depth counts the "{" of the member that start no brace expression.
	// As brace_gobbler of bash does, the "}" that matches such a "{" is
	// text, and so is a "," before it, so that {a,{b}} has the members a
	// and {b}. brush ends the member at the first "}".
	depth := 0
	text := -1
	for {
		if depth > 0 && cur < len(p.input) && (p.input[cur] == '}' || p.input[cur] == ',') {
			if p.input[cur] == '}' {
				depth--
			}
			if text < 0 {
				text = cur
			}
			cur++
			continue
		}
		if expr, end, ok := p.braceExpr(cur); ok {
			if text >= 0 {
				children = append(children, &BraceExpressionOrTextText{Text: p.input[text:cur]})
				text = -1
			}
			children = append(children, &BraceExpressionOrTextExpr{Expr: expr})
			cur = end
			continue
		}
		end, ok := p.nonBraceExprText(cur, stop)
		if !ok {
			break
		}
		if end == cur+1 && p.input[cur] == '{' {
			depth++
		}
		if text < 0 {
			text = cur
		}
		cur = end
	}
	if text >= 0 {
		children = append(children, &BraceExpressionOrTextText{Text: p.input[text:cur]})
	}
	if len(children) == 0 {
		return nil, pos, false
	}
	return &BraceExpressionMemberChild{Children: children}, cur, true
}

// braceSequenceExpr parses a sequence of numbers or of characters. As in
// bash 5.3, a sequence with an increment of the smallest int64 is left as
// text, in either direction, because its magnitude overflows.
//
//	pub(crate) rule brace_sequence_expr() -> BraceExpressionMember =
//	    start:sequence_bound() ".." end:sequence_bound() increment:(".." n:number() { n })? {?
//	        if increment == Some(i64::MIN) {
//	            Err("increment out of range")
//	        } else {
//	            Ok(BraceExpressionMember::NumberSequence {
//	                start: start.0,
//	                end: end.0,
//	                increment: increment.unwrap_or(1),
//	                zero_padded_width: zero_padded_width(start.1, end.1),
//	            })
//	        }
//	    } /
//	    start:character() ".." end:character() increment:(".." n:number() { n })? {?
//	        if increment == Some(i64::MIN) {
//	            Err("increment out of range")
//	        } else {
//	            Ok(BraceExpressionMember::CharSequence { start, end, increment: increment.unwrap_or(1) })
//	        }
//	    }
func (p *wordParser) braceSequenceExpr(pos int) (BraceExpressionMember, int, bool) {
	if start, startText, next, ok := p.sequenceBound(pos); ok {
		if next, ok := p.lit(next, ".."); ok {
			if end, endText, next, ok := p.sequenceBound(next); ok {
				increment, hasIncrement, next := p.sequenceIncrement(next)
				if hasIncrement && increment == math.MinInt64 {
					p.errs.mark(next, "increment out of range")
				} else {
					if !hasIncrement {
						increment = 1
					}
					seq := &BraceExpressionMemberNumberSequence{Start: start, End: end, Increment: increment}
					if width, ok := zeroPaddedWidth(startText, endText); ok {
						seq.ZeroPaddedWidth = &width
					}
					return seq, next, true
				}
			}
		}
	}
	if start, next, ok := p.character(pos); ok {
		if next, ok := p.lit(next, ".."); ok {
			if end, next, ok := p.character(next); ok {
				increment, hasIncrement, next := p.sequenceIncrement(next)
				if hasIncrement && increment == math.MinInt64 {
					p.errs.mark(next, "increment out of range")
				} else {
					if !hasIncrement {
						increment = 1
					}
					return &BraceExpressionMemberCharSequence{Start: start, End: end, Increment: increment}, next, true
				}
			}
		}
	}
	return nil, pos, false
}

// sequenceIncrement parses the increment of a sequence, the optional part
// (".." n:number() { n })? of brace_sequence_expr. It always matches, and
// returns false when there is no increment.
func (p *wordParser) sequenceIncrement(pos int) (int64, bool, int) {
	if next, ok := p.lit(pos, ".."); ok {
		if n, end, ok := p.number(next); ok {
			return n, true, end
		}
	}
	return 0, false, pos
}

// sequenceBound parses an end of a sequence of numbers, and returns it with
// the text it was written as. The text tells whether the numbers are padded
// with zeros, so {01..3} and {1..3} differ.
//
//	rule sequence_bound() -> (i64, &'input str) = text:$(number_sign()? ['0'..='9']+) {?
//	    parse_sequence_bound(text).map(|n| (n, text)).ok_or("number out of range")
//	}
func (p *wordParser) sequenceBound(pos int) (int64, string, int, bool) {
	end, ok := p.signedDigits(pos)
	if !ok {
		return 0, "", pos, false
	}
	text := p.input[pos:end]
	n, ok := parseSequenceBound(text)
	if !ok {
		p.errs.mark(end, "number out of range")
		return 0, "", pos, false
	}
	return n, text, end, true
}

// number parses the increment of a sequence. A number that does not fit in
// an int64 makes the rule of the sequence fail, so that the expression is
// text, as in bash.
//
//	rule number() -> i64 = text:$(number_sign()? ['0'..='9']+) {?
//	    parse_sequence_bound(text).ok_or("number out of range")
//	}
func (p *wordParser) number(pos int) (int64, int, bool) {
	end, ok := p.signedDigits(pos)
	if !ok {
		return 0, pos, false
	}
	n, ok := parseSequenceBound(p.input[pos:end])
	if !ok {
		p.errs.mark(end, "number out of range")
		return 0, pos, false
	}
	return n, end, true
}

// signedDigits matches number_sign()? ['0'..='9']+, the text of sequenceBound
// and number.
func (p *wordParser) signedDigits(pos int) (int, bool) {
	cur := pos
	if _, next, ok := p.numberSign(cur); ok {
		cur = next
	}
	end, ok := p.many1(cur, isDigit, reprDigit)
	if !ok {
		return pos, false
	}
	return end, true
}

// numberSign parses the sign of a number.
//
//	rule number_sign() -> i64 =
//	    ['-'] { -1 } /
//	    ['+'] { 1 }
func (p *wordParser) numberSign(pos int) (int64, int, bool) {
	if _, end, ok := p.char(pos, func(c rune) bool { return c == '-' }, `['-']`); ok {
		return -1, end, true
	}
	if _, end, ok := p.char(pos, func(c rune) bool { return c == '+' }, `['+']`); ok {
		return 1, end, true
	}
	return 0, pos, false
}

// character parses a letter of a sequence of characters.
//
//	rule character() -> char = ['a'..='z' | 'A'..='Z']
func (p *wordParser) character(pos int) (rune, int, bool) {
	return p.char(pos, isASCIIAlpha, `['a'..='z' | 'A'..='Z']`)
}

// dollarBraceEnd returns the offset after the "}" that matches the "${" at
// pos in s, with each "{" and "}" between counted, and quotes and
// backslashes skipped. ok is false when no "${" is at pos, or when no "}"
// matches it.
func dollarBraceEnd(s string, pos int) (int, bool) {
	if !strings.HasPrefix(s[pos:], "${") {
		return pos, false
	}
	depth := 1
	for i := pos + 2; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '\'':
			end := strings.IndexByte(s[i+1:], '\'')
			if end < 0 {
				return pos, false
			}
			i += end + 1
		case '"':
			for i++; i < len(s) && s[i] != '"'; i++ {
				if s[i] == '\\' {
					i++
				}
			}
			if i >= len(s) {
				return pos, false
			}
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i + 1, true
			}
		}
	}
	return pos, false
}
