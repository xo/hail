package syntax

// This file ports src/tokenizer.rs of brush-parser.

import (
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

	for result == nil {
		// First give the tokens in the queue. When the queue is empty, read
		// the input.
		if len(t.crossState.queuedTokens) != 0 {
			r := t.crossState.queuedTokens[0]
			t.crossState.queuedTokens = t.crossState.queuedTokens[1:]
			return r, nil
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

		switch {
		case !ok:
			// At the end of the input, the current token, if there is one,
			// ends.
			err = t.endOfInput(state, &result)

		case isInHereDocs(frame.hereState):
			// In a here-document, add the character to the current token.
			// Also check for leading tabs to remove.
			err = t.hereDocChar(state, &result, c)

		case state.unquoted() && !state.inOperator() && inExpansion && closingChar == c && frame.closersNeeded == 1:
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

		case c == '(' && t.options.EnableExtendedGlobbing && !inParameterExpansion &&
			state.unquoted() && !state.inOperator() && endsWithExtglobStart(state.tokenSoFar):
			// An extension of bash: with extended globs on, an open
			// parenthesis after a character that can start an extended glob,
			// without quotes, starts an extended glob pattern.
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
				state.startPosition.Offset += utf8.RuneLen(c)
			}
			err = t.consumeChar()

		case !state.tokenIsOperator &&
			(inParameterExpansion || (state.startedToken() && !(c == '#' && state.onlyBlanksSoFar()))):
			// Inside a parameter expansion, all that is left belongs to the
			// word, even where no token started. A "#" there never starts a
			// comment, as in "${#x}".
			//
			// Elsewhere, the check of onlyBlanksSoFar keeps a comment inside
			// a nested expansion. The tokens there keep their blanks, so a
			// "#" after blanks follows a token in progress. That token holds
			// only blanks and is not a word, so the "#" still starts a
			// comment, as in "$( #'" with a new line and ")" after it.
			err = t.consumeChar()
			state.appendChar(c)
			if state.unquoted() {
				frame.noteUnquotedChar(c)
			}

		case c == '#':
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
		for i, tag := range frame.currentHereTags {
			tags[i] = "`" + strings.TrimRight(tag.tag, "\n") + "`"
			positions[i] = tag.position.String()
		}
		return ErrUnterminatedHereDocuments{
			Tags:      strings.Join(tags, ", "),
			Positions: strings.Join(positions, ", "),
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
		return t.consumeChar()
	}

	if err := t.consumeChar(); err != nil {
		return err
	}
	state.appendChar(c)

	switch {
	case c == '\n':
		// See if this new line follows the end tag.
		_, err := t.removeHereEndTag(state, result, true)
		return err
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
		// A ((...)) command starts with this "(".
		frame.arithmeticCommandParens = 1
	}

	reason := reasonOperatorEnd
	if state.currentToken() == "\n" {
		reason = reasonUnescapedNewLine
	}
	return t.delimit(state, reason)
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
