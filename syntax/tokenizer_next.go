package syntax

// This file ports src/tokenizer.rs of brush-parser.

import (
	"bytes"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// nextToken returns the next token of the input.
//
// Inside the contents of a nested expansion, the closing character that ends
// the expansion ends the token in progress. The next call reports that
// character on its own (see reasonExpansionClosingChar). The tokens there
// keep their blanks, so that the text of the expansion can be given back as
// written.
func (t *tokenizer) nextToken() (tokenizeResult, error) {
	state := t.takeState(t.crossState.cursor)
	result, err := t.readToken(state)
	t.giveState(state)
	return result, err
}

// readToken reads the next token, as nextToken does, with state.
func (t *tokenizer) readToken(state *tokenParseState) (tokenizeResult, error) {
	var result *tokenizeResult

	frame := &t.crossState.frame
	expansion, inExpansion := frame.expansion, frame.hasExpansion
	var closingChar rune
	if inExpansion {
		closingChar = expansion.closingChar()
	}
	includeSpace := inExpansion
	// Right inside ${...}, the text is a word, not a command. Bash finds no
	// here-documents, comments or extended globs there.
	inParameterExpansion := inExpansion && expansion == expParameterExpansion
	inArithmeticExpansion := inExpansion && expansion.isArithmetic()
	// As in bash, a "#" in $((...)), in $[...] or in a ((...)) command is
	// a character of the expression, and starts no comment. The expression
	// is then wrong, as in "(( 1 # c ))". brush reads a comment.
	inArithmetic := inArithmeticExpansion || frame.arithmeticCommandParens > 0

	for result == nil {
		// First give the tokens in the queue. When the queue is empty, read
		// the input.
		if len(t.crossState.queuedTokens) != 0 {
			r := t.crossState.queuedTokens[0]
			t.crossState.queuedTokens = t.crossState.queuedTokens[1:]
			return r, nil
		}

		// At the end of the text of an alias, outside quotes, comments and
		// here-documents, bash can add a blank (endText).
		if t.alias != nil && !inExpansion && state.unquoted() && !isInHereDocs(frame.hereState) {
			if f := t.alias.endingText(); f != nil {
				next, ok, err := t.peekChar()
				if err != nil {
					return tokenizeResult{}, err
				}
				if !ok {
					next = 0
				}
				f.endText(next)
			}
		}

		// As bash does when it reads input, drop the line continuations
		// before the next character, unless the backslash is literal. A
		// token that has not started starts after them.
		next, ok, err := t.peekChar()
		if err != nil {
			return tokenizeResult{}, err
		}
		if ok && next == '\\' {
			newline, err := t.peekSecondIs('\n')
			if err != nil {
				return tokenizeResult{}, err
			}
			if newline && !t.backslashIsLiteral(state) {
				if err := t.skipLineContinuations(); err != nil {
					return tokenizeResult{}, err
				}
				if !state.startedToken() {
					state.startPosition = t.crossState.cursor
				}
				if next, ok, err = t.peekChar(); err != nil {
					return tokenizeResult{}, err
				}
			}
		}
		c := next
		if !ok {
			c = 0
		}

		// bash reads "<(" or ">(" after the text of a word as a process
		// substitution in the word, as in x=<(command) or a<(command)b.
		// brush ends the word there, and the port departs from it. A
		// process substitution that starts a word is still an operator and
		// a subshell, as in brush.
		procSubst := false
		if (c == '<' || c == '>') && state.unquoted() && !state.tokenIsOperator &&
			state.startedToken() && !state.onlyBlanksSoFar() &&
			!inArithmeticExpansion && !inParameterExpansion && frame.arithmeticCommandParens == 0 &&
			!isInHereDocs(frame.hereState) {
			if procSubst, err = t.peekSecondIs('('); err != nil {
				return tokenizeResult{}, err
			}
		}

		// With the expander of aliases, which knows where a command can
		// start, bash reads the subscript of an array element in an
		// assignment as one piece of the word, blanks and all, as in
		// a[1 + 1]=x and in the [k ey]=v of a=([k ey]=v). brush ends the
		// word at the blank.
		subscript := false
		if c == '[' && t.alias != nil && state.unquoted() && !inExpansion && !state.tokenIsOperator &&
			frame.arithmeticCommandParens == 0 && !isInHereDocs(frame.hereState) {
			if state.startedToken() {
				subscript = isVarName(string(state.tokenSoFar)) && t.alias.assignmentAcceptable()
			} else {
				subscript = t.alias.array > 0
			}
		}

		switch {
		case procSubst:
			err = t.consumeProcessSubstitution(state, c)

		case subscript:
			err = t.consumeSubscript(state)

		case !ok:
			// At the end of the input, the current token, if there is one,
			// ends.
			err = t.endOfInput(state, &result)

		case isInHereDocs(frame.hereState):
			// In a here-document, add the character to the current token.
			// Also check for leading tabs to remove.
			err = t.hereDocChar(state, &result, c)

		case state.unquoted() && !state.inOperator() && inExpansion && closingChar == c && frame.closersNeeded == 1 &&
			!frame.inCasePattern() && (expansion != expFunctionSubstitution || t.closesFunctionSubstitution(state)):
			// Look for the closing character that ends the nested expansion.
			// A closing character that closes an opening character in the
			// contents is read like all other characters, below. An operator
			// in progress is delimited first, below, so that it takes
			// effect: a new line can start the body of a here-document, and
			// a "<<" expects its tag, and reports it missing. All other
			// tokens in progress are delimited here, and the next call
			// reports the closing character on its own.
			reason := reasonExpansionClosingChar
			if state.startedToken() {
				reason = reasonOther
			}
			result, err = t.delimit(state, reason)

		case state.inOperator():
			// In an operator, see if this character continues it, or if it
			// must be a separate token because it does not make the prefix
			// of an operator.
			result, err = t.operatorChar(state, c, inArithmeticExpansion, inParameterExpansion)

		case c == '\'' && inParameterExpansion && frame.inDoubleQuotes && t.options.PosixMode &&
			state.unquoted() && posixQuoteIsText(state.tokenSoFar):
			// In the POSIX mode, a "'" in a ${...} in double quotes is
			// text, as in "${x+'a}". brush reads it as a quote.
			err = t.consumeChar()
			state.appendChar(c)

		case doesCharNewlyAffectQuoting(state, c):
			// The character changes the escape or the quotes.
			switch c {
			case '\\':
				err = t.consumeChar()
				state.inEscape = true
				state.appendChar(c)
			case '\'':
				// The tokenizer took a "$'" as an ANSI C quote already, where
				// it read its "$".
				state.quoteMode = quoteSingle{pos: t.crossState.cursor}
				err = t.consumeChar()
				state.appendChar(c)
			case '"':
				state.quoteMode = quoteDouble{pos: t.crossState.cursor}
				err = t.consumeChar()
				state.appendChar(c)
			}

		case !state.inEscape && isSingleOrAnsiC(state.quoteMode) && c == '\'',
			!state.inEscape && isDoubleQuote(state.quoteMode) && c == '"':
			// The end of single quotes, double quotes, or an ANSI C quote.
			state.quoteMode = quoteNone{}
			err = t.consumeChar()
			state.appendChar(c)

		case state.inEscape:
			// The end of an escape.
			state.inEscape = false
			err = t.consumeChar()
			state.appendChar(c)

		case (state.unquoted() || (isDoubleQuote(state.quoteMode) && !state.inEscape)) && (c == '$' || c == '`'):
			err = t.consumeDollarOrBackquote(state, c, isDoubleQuote(state.quoteMode))

		case c == '(' && (t.options.EnableExtendedGlobbing || !inExpansion && t.alias != nil && t.alias.condPattern) && !inParameterExpansion &&
			state.unquoted() && !state.inOperator() && endsWithExtglobStart(state.tokenSoFar):
			// An extension of bash: with extended globs on, an open
			// parenthesis after a character that can start an extended glob,
			// without quotes, starts an extended glob pattern. bash reads
			// the pattern after the ==, = or != of [[ ]] so even with
			// extended globs off. brush does not, and the port departs
			// from it there.
			err = t.consumeExtglob(state, c)

		case state.unquoted() && canStartOperator(c):
			// A character that can start an operator starts one.
			if state.startedToken() {
				result, err = t.delimit(state, reasonOperatorStart)
			} else {
				state.tokenIsOperator = true
				err = t.consumeChar()
				state.appendChar(c)
				frame.noteUnquotedChar(c)
				if err == nil && c == '\n' && t.lineAtATime {
					// No operator starts with a new line and goes on, so
					// end it without a look at the next line.
					result, err = t.endOperator(state, 0, inArithmeticExpansion, inParameterExpansion)
				}
			}

		case state.unquoted() && isBlank(c):
			// A blank is dropped, and delimits tokens.
			if state.startedToken() {
				result, err = t.delimit(state, reasonNonNewLineBlank)
				if err != nil {
					return tokenizeResult{}, err
				}
				// Where blanks are kept, this one starts the next token, as
				// written. When the word was an alias, the text of the
				// alias comes before the blank.
				if includeSpace || t.takeAliasPushed() {
					continue
				}
			} else if includeSpace {
				state.appendChar(c)
			} else {
				// Do not include this character in the span of the token.
				// A blank of the text of an alias moves only the offset.
				if t.alias == nil || !t.alias.reading() {
					state.startPosition.Column++
				}
				state.startPosition.Offset += charLen(c)
			}
			err = t.consumeChar()

		case !state.tokenIsOperator &&
			(inParameterExpansion || (state.startedToken() && !(c == '#' && state.onlyBlanksSoFar() && !inArithmetic))):
			// Inside a parameter expansion, all that is left belongs to the
			// word, even where no token started. A "#" there never starts a
			// comment, as in "${#x}".
			//
			// Elsewhere, the check of onlyBlanksSoFar keeps a comment inside
			// a nested expansion. The tokens there keep their blanks, so a
			// "#" after blanks follows a token in progress. That token holds
			// only blanks and is not a word, so the "#" still starts a
			// comment, as in "$( #'" with a new line and ")" after it.
			// In arithmetic, a "#" starts no comment.
			err = t.consumeChar()
			state.appendChar(c)
			if state.unquoted() {
				frame.noteUnquotedChar(c)
			}

		case c == '#' && !inArithmetic:
			// Consume the comment, up to the new line or the end of the
			// input, and start the loop again as if it was not there.
			err = t.consumeComment()

		case state.startedToken():
			// In all other cases with a token in progress, delimit it here.
			result, err = t.delimit(state, reasonOther)

		default:
			// No token is in progress, and no operator starts. Add the
			// character to a new token.
			err = t.consumeChar()
			state.appendChar(c)
			frame.noteUnquotedChar(c)
		}
		if err != nil {
			return tokenizeResult{}, err
		}
	}
	return *result, nil
}

// closesFunctionSubstitution returns true if a "}" that comes next ends
// the ${ command; } whose contents the tokenizer reads. As in bash, it ends
// it only where a reserved word can be, at the start of a word. It can
// still be joined to the text after it, as in "${ echo a; }b".
func (t *tokenizer) closesFunctionSubstitution(state *tokenParseState) bool {
	return t.crossState.frame.commandWord && (!state.startedToken() || state.onlyBlanksSoFar())
}

// endOfInput handles the end of the input in nextToken. It leaves result
// nil when nextToken must start its loop again.
func (t *tokenizer) endOfInput(state *tokenParseState, result **tokenizeResult) error {
	// Check that the input ends outside all escapes and quotes.
	if state.inEscape {
		return ErrUnterminatedEscapeSequence{}
	}
	switch q := state.quoteMode.(type) {
	case quoteAnsiC:
		return ErrUnterminatedAnsiCQuote{Pos: q.pos}
	case quoteSingle:
		return ErrUnterminatedSingleQuote{Pos: q.pos}
	case quoteDouble:
		return ErrUnterminatedDoubleQuote{Pos: q.pos}
	}

	// Check that the input ends outside here-documents.
	frame := &t.crossState.frame
	if !isHereNone(frame.hereState) {
		// If the input ends where a here tag is expected, end the tag in
		// progress, so that it is recorded and reported below. Without
		// one, the tag is missing.
		if awaitingTag(frame.hereState) && state.startedToken() {
			if _, err := t.delimit(state, reasonEndOfInput); err != nil {
				return err
			}
		}
		if awaitingTag(frame.hereState) {
			return ErrMissingHereTagAtEndOfInput{}
		}

		// Only a body can end at an end tag, so the check is made only in a
		// body. Outside one, an empty tag matches on every pass and makes no
		// progress, and the loop does not end.
		if isInHereDocs(frame.hereState) {
			removed, err := t.removeHereEndTag(state, result, false)
			if err != nil {
				return err
			}
			if removed {
				// The end tag had no new line after it. Try to get the next
				// token.
				return nil
			}
		}

		tags := make([]string, len(frame.currentHereTags))
		positions := make([]string, len(frame.currentHereTags))
		bodyLines := make([]string, len(frame.currentHereTags))
		for i, tag := range frame.currentHereTags {
			tags[i] = "`" + strings.TrimRight(tag.tag, "\n") + "`"
			positions[i] = tag.position.String()
			bodyLines[i] = strconv.Itoa(tag.bodyLine)
		}
		return ErrUnterminatedHereDocuments{
			Tags:      strings.Join(tags, ", "),
			Positions: strings.Join(positions, ", "),
			BodyLines: strings.Join(bodyLines, ", "),
		}
	}

	r, err := t.delimit(state, reasonEndOfInput)
	*result = r
	return err
}

// hereDocChar handles the character c of the body of a here-document in
// nextToken.
func (t *tokenizer) hereDocChar(state *tokenParseState, result **tokenizeResult, c rune) error {
	tags := t.crossState.frame.currentHereTags
	if len(tags) != 0 && tags[0].removeTabs &&
		(!state.startedToken() || state.endsWith("\n")) && c == '\t' {
		// Consume the tab, but do not include it.
		t.hereTabs++
		return t.consumeChar()
	}

	if err := t.consumeChar(); err != nil {
		return err
	}
	state.appendChar(c)

	switch {
	case c == '\n':
		// See if this new line follows the end tag.
		removed, err := t.removeHereEndTag(state, result, true)
		t.hereTabs = 0
		if err != nil || removed {
			return err
		}
		return t.cutHereDocAtClose(state, result)
	case c == '\\' && len(t.crossState.frame.currentHereTags) != 0 &&
		!t.crossState.frame.currentHereTags[0].tagWasEscapedOrQuoted:
		// In the body of a here-document whose tag is not quoted, a
		// backslash escapes the next character. Take that character as it
		// is too. It is not a new line, because that is a line continuation,
		// which the tokenizer removed already.
		escaped, ok, err := t.nextChar()
		if err != nil {
			return err
		}
		if ok {
			state.appendChar(escaped)
		}
	}
	return nil
}

// consumeSubscript consumes the subscript of an element of an array, from
// its "[" (the next character) to the "]" that closes it, and adds it to
// the token of state. As in parse_matched_pair of bash, a "[" in it needs a
// "]" of its own, and the quotes and the expansions in it are read as in a
// word. brush has no such step (see readToken).
func (t *tokenizer) consumeSubscript(state *tokenParseState) error {
	if err := t.appendNextChar(state); err != nil {
		return err
	}
	depth := 1
	// quote is the quote that the next character is in, or 0. escapes
	// tells if a backslash escapes in single quotes, as in $'...'.
	var quote rune
	escapes := false
	for depth > 0 {
		if quote != '\'' {
			if err := t.skipLineContinuations(); err != nil {
				return err
			}
		}
		c, ok, err := t.peekChar()
		if err != nil {
			return err
		}
		if !ok {
			return ErrUnterminatedSubscript{Pos: t.crossState.cursor}
		}
		if quote == 0 && c == '$' {
			second, _, err := t.peekSecondChar()
			if err != nil {
				return err
			}
			if second == '\'' {
				// $'...' is a quote in which a backslash escapes.
				if err := t.appendNextChar(state); err != nil {
					return err
				}
				if err := t.appendNextChar(state); err != nil {
					return err
				}
				quote, escapes = '\'', true
				continue
			}
		}
		if quote != '\'' && (c == '$' || c == '`') {
			if err := t.consumeDollarOrBackquote(state, c, quote == '"'); err != nil {
				return err
			}
			continue
		}
		if err := t.appendNextChar(state); err != nil {
			return err
		}
		switch {
		case c == '\\' && (quote != '\'' || escapes):
			// Take the escaped character as it is.
			escaped, ok, err := t.nextChar()
			if err != nil {
				return err
			}
			if ok {
				state.appendChar(escaped)
			}
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '\'' || c == '"':
			quote, escapes = c, false
		case c == '[':
			depth++
		case c == ']':
			depth--
		}
	}
	return nil
}

// cutHereDocAtClose ends the body of the first pending here-document in the
// contents of a command substitution, when the line that the body just
// read starts with the tag and has a ")" after it, as "EOF)" does. bash
// ends the body there, and reads the rest of the line again, so that its
// ")" can close the command substitution. It warns that the body ends at
// the end of the file, and the tokenizer notes a HereDocCut for the
// warning. The text of the command substitution ends the body with its tag
// on a line of its own, so that it parses again with the same body. brush
// has no such step, and reads on to the end of the input. It sets result
// when it ends the body.
func (t *tokenizer) cutHereDocAtClose(state *tokenParseState, result **tokenizeResult) error {
	frame := &t.crossState.frame
	if !frame.hasExpansion || frame.expansion != expCommandSubstitution || len(frame.currentHereTags) == 0 {
		return nil
	}
	next := &frame.currentHereTags[0]
	tag := next.tag
	if next.tagWasEscapedOrQuoted {
		tag = UnquoteHereTag(tag)
	}
	tag = strings.TrimSuffix(tag, "\n")
	body := state.tokenSoFar[:len(state.tokenSoFar)-1]
	start := bytes.LastIndexByte(body, '\n') + 1
	line := body[start:]
	if tag == "" || !bytes.HasPrefix(line, []byte(tag)) || bytes.IndexByte(line[len(tag):], ')') < 0 {
		return nil
	}
	// Give back the rest of the line, with its new line, in the reverse
	// order that unreadChars keeps.
	rest := decodeChars(string(state.tokenSoFar[start+len(tag):]), t.options.Big5)
	slices.Reverse(rest)
	resumeAt := t.crossState.cursor
	t.crossState.cursor.Line--
	t.crossState.cursor.Column = utf8.RuneCount(line[:len(tag)]) + 1
	t.crossState.cursor.Offset -= len(state.tokenSoFar) - start - len(tag)
	if t.unread != nil {
		rest = append(t.unread.chars, rest...)
		resumeAt = t.unread.resumeAt
	}
	t.unread = &unreadChars{chars: rest, resumeAt: resumeAt}
	state.tokenSoFar = state.tokenSoFar[:start]
	t.hereCuts = append(t.hereCuts, HereDocCut{Tag: tag, Line: next.position.Line, EndLine: t.crossState.cursor.Line})
	r, err := t.delimit(state, reasonHereDocumentBodyEnd)
	if err != nil {
		return err
	}
	*result = r
	return nil
}

// operatorChar handles the character c after an operator in progress in
// nextToken.
func (t *tokenizer) operatorChar(state *tokenParseState, c rune, inArithmeticExpansion, inParameterExpansion bool) (*tokenizeResult, error) {
	if state.unquoted() && extendsOperator(t, state.tokenSoFar, c) {
		if err := t.consumeChar(); err != nil {
			return nil, err
		}
		state.appendChar(c)
		return nil, nil
	}

	return t.endOperator(state, c, inArithmeticExpansion, inParameterExpansion)
}

// extendsOperator returns true if op followed by c is an operator. Each
// operator has at most three bytes, all ASCII, so the text is built on the
// stack.
func extendsOperator(t *tokenizer, op []byte, c rune) bool {
	if len(op) >= 3 || c >= utf8.RuneSelf {
		return false
	}
	var b [3]byte
	n := copy(b[:], op)
	b[n] = byte(c)
	return t.isOperator(string(b[:n+1]))
}

// endOperator ends the operator in progress, before the character c. c is
// 0 when the operator is a new line that ends at once (see lineAtATime).
func (t *tokenizer) endOperator(state *tokenParseState, c rune, inArithmeticExpansion, inParameterExpansion bool) (*tokenizeResult, error) {
	if !state.startedToken() {
		panic("syntax: an operator in progress holds no text")
	}

	// If the operator that ends starts a here-document, note that the next
	// token is the here tag.
	//
	// In an arithmetic context, "<<" and "<<-" are not special. They are not
	// here-documents. They are a left shift, or a left shift and a unary
	// minus.
	frame := &t.crossState.frame
	switch {
	case inArithmeticExpansion || inParameterExpansion:
		// Operators have no effect here. The contents of an arithmetic
		// expansion are arithmetic, and the contents of ${...} are a word,
		// not a command.
	case frame.arithmeticCommandParens > 0:
		// A ((...)) command ends at the ")" that balances its first "(".
		if state.isSpecificOperator("(") {
			frame.arithmeticCommandParens++
		} else if state.isSpecificOperator(")") {
			frame.arithmeticCommandParens--
		}
	case state.isSpecificOperator("<<"):
		frame.hereState = hereNextTokenIsHereTag{removeTabs: false}
	case state.isSpecificOperator("<<-"):
		frame.hereState = hereNextTokenIsHereTag{removeTabs: true}
	case state.isSpecificOperator("(") && c == '(':
		// A ((...)) command starts with this "(", unless the text after it
		// is two nested subshells.
		arith, ended, err := t.dparenIsArithmetic()
		if err != nil {
			return nil, err
		}
		if ended && t.alias != nil && (t.alias.last == symFor || reservedWordAcceptable(t.alias.last, t.alias.beforeLast)) {
			// bash reads the text to its ")" only where a reserved word
			// can be, and after for.
			return nil, ErrUnterminatedArithmeticCommand{Pos: state.startPosition}
		}
		if arith {
			frame.arithmeticCommandParens = 1
		}
	}

	reason := reasonOperatorEnd
	if state.currentToken() == "\n" {
		reason = reasonUnescapedNewLine
	}
	return t.delimit(state, reason)
}

// dparenIsArithmetic reports whether the "((" that the next character
// completes starts an arithmetic command, as parse_arith_cmd of bash finds
// it. bash reads the text after the "((" to the ")" that balances the
// second "(". When the next character is not a ")", the text is a subshell
// in a subshell, as in ((cmd) ). The function reads ahead and consumes
// nothing. Parentheses in quotes and in ${...} do not count. ended is
// true when the input ends before the ")", outside a quote. A quote that
// does not end is arithmetic, and the tokenizer finds its error later.
// brush reads a ((...)) command as the parser of tokens matches it, and has
// no such function.
func (t *tokenizer) dparenIsArithmetic() (arith, ended bool, err error) {
	depth := 1
	afterDollar := false
	for i := 1; ; {
		c, ok, err := t.peekAt(i)
		if err != nil || !ok {
			return true, err == nil, err
		}
		i++
		wasDollar := afterDollar
		afterDollar = c == '$'
		switch {
		case c == '\\':
			i++
		case c == '\'' || c == '"' || c == '`':
			escapes := c != '\'' || wasDollar
			if i, ok, err = t.skipQuotedAhead(i, c, escapes); err != nil || !ok {
				return true, false, err
			}
		case c == '{' && wasDollar:
			if i, ok, err = t.skipBracesAhead(i); err != nil || !ok {
				return true, false, err
			}
		case c == '(':
			depth++
		case c == ')':
			depth--
			if depth == 0 {
				next, ok, err := t.peekAt(i)
				return ok && next == ')', false, err
			}
		}
	}
}

// skipQuotedAhead returns the index, for peekAt, after the quote closer
// that closes the quote that opens before the index i. With escapes, a
// backslash escapes the next character. ok is false when the input ends
// first.
func (t *tokenizer) skipQuotedAhead(i int, closer rune, escapes bool) (int, bool, error) {
	for {
		c, ok, err := t.peekAt(i)
		if err != nil || !ok {
			return i, false, err
		}
		i++
		switch {
		case escapes && c == '\\':
			i++
		case c == closer:
			return i, true, nil
		}
	}
}

// skipBracesAhead returns the index, for peekAt, after the "}" that closes
// the "${" that opens before the index i. It skips quotes and nested
// braces. ok is false when the input ends first.
func (t *tokenizer) skipBracesAhead(i int) (int, bool, error) {
	depth := 1
	for {
		c, ok, err := t.peekAt(i)
		if err != nil || !ok {
			return i, false, err
		}
		i++
		switch c {
		case '\\':
			i++
		case '\'', '"', '`':
			if i, ok, err = t.skipQuotedAhead(i, c, c != '\''); err != nil || !ok {
				return i, false, err
			}
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i, true, nil
			}
		}
	}
}

// consumeExtglob consumes an extended glob pattern, from its "(" (c, the
// next character) to the ")" that closes it, and adds it to the token of
// state.
func (t *tokenizer) consumeExtglob(state *tokenParseState, c rune) error {
	// Consume and add the "(".
	if err := t.consumeChar(); err != nil {
		return err
	}
	state.appendChar(c)

	parenDepth := 1
	// quoteClose is the character that closes the current quote, when
	// inQuote is true. quoteEscapes tells if a backslash escapes inside it.
	// It does not in '...', but does in "..." and in $'...'.
	var (
		inQuote      bool
		quoteClose   rune
		quoteEscapes bool
	)
	afterDollar := false

	// Consume up to the matching ")". A parenthesis in quotes is a literal
	// character of the pattern, not a delimiter. As in bash, $(...) and
	// ${...} are nested constructs only inside double quotes. Elsewhere
	// their parentheses count toward the nesting.
	for parenDepth > 0 {
		// Only single quotes, also in $'...', keep line continuations.
		// Double quotes do not.
		if !(inQuote && quoteClose == '\'') {
			if err := t.skipLineContinuations(); err != nil {
				return err
			}
		}
		extglobChar, ok, err := t.peekChar()
		if err != nil {
			return err
		}
		if !ok {
			return ErrUnterminatedExtendedGlob{Pos: t.crossState.cursor}
		}
		wasAfterDollar := afterDollar
		afterDollar = false

		var startsNestedConstruct bool
		switch {
		case !inQuote:
			startsNestedConstruct = extglobChar == '`'
		case quoteClose == '"':
			startsNestedConstruct = extglobChar == '`' || extglobChar == '$'
		}
		if startsNestedConstruct {
			// A "$" gets here only inside double quotes, so it is never
			// taken as the start of $'...'. That start sets the quote mode
			// of state, not the quote of this loop.
			if err := t.consumeDollarOrBackquote(state, extglobChar, inQuote); err != nil {
				return err
			}
			continue
		}

		// Add it to the token.
		if err := t.consumeChar(); err != nil {
			return err
		}
		state.appendChar(extglobChar)

		switch {
		case extglobChar == '\\' && (!inQuote || quoteEscapes):
			// Take the escaped character as it is. If the input ends
			// instead, the next pass reports the extended glob that the
			// input does not close.
			escaped, ok, err := t.nextChar()
			if err != nil {
				return err
			}
			if ok {
				state.appendChar(escaped)
			}
		case inQuote && quoteClose == extglobChar:
			inQuote = false
		case inQuote:
		case extglobChar == '\'':
			inQuote, quoteClose, quoteEscapes = true, '\'', wasAfterDollar
		case extglobChar == '"':
			inQuote, quoteClose, quoteEscapes = true, '"', true
		case extglobChar == '$':
			// "$$" is a parameter, not a "$" that can start "$'".
			afterDollar = !wasAfterDollar
		case extglobChar == '(':
			parenDepth++
		case extglobChar == ')':
			parenDepth--
		}
	}
	return nil
}

// consumeComment consumes a comment: the "#", which is the next character,
// and all up to the next new line or the end of the input.
func (t *tokenizer) consumeComment() error {
	if err := t.consumeChar(); err != nil {
		return err
	}
	for {
		c, ok, err := t.peekChar()
		if err != nil {
			return err
		}
		if !ok || c == '\n' {
			return nil
		}
		// The character is part of the comment.
		if err := t.consumeChar(); err != nil {
			return err
		}
	}
}

// endsWithExtglobStart returns true if s ends with a character that can
// start an extended glob pattern.
func endsWithExtglobStart(s []byte) bool {
	c, size := utf8.DecodeLastRune(s)
	return size != 0 && canStartExtglob(c)
}

// isSingleOrAnsiC returns true if q is quoteSingle or quoteAnsiC.
func isSingleOrAnsiC(q quoteMode) bool {
	switch q.(type) {
	case quoteSingle, quoteAnsiC:
		return true
	}
	return false
}

// isDoubleQuote returns true if q is quoteDouble.
func isDoubleQuote(q quoteMode) bool {
	_, ok := q.(quoteDouble)
	return ok
}
