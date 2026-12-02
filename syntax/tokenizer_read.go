package syntax

// This file ports src/tokenizer.rs of brush-parser.

import (
	"errors"
	"io"
	"strings"
)

// tokenizer breaks a shell script into tokens.
type tokenizer struct {
	charReader *charReader
	// unread holds characters that the tokenizer read ahead and put back.
	// The tokenizer reads them again before more input. See
	// readHereDocBodiesLeftPending.
	unread *unreadChars
	// readBodiesLeftPending makes the tokenizer read the bodies of
	// here-documents that are still pending when a nested expansion ends.
	// See readHereDocBodiesLeftPending. commandSubstitutionBody turns it
	// off, because it wants only the text before the ")", and the bodies
	// come after it.
	readBodiesLeftPending bool
	crossState            crossTokenParseState
	options               TokenizerOptions

	// The fields below are additions of hail, for Reader. brush has none
	// of them.

	// alias expands aliases while the tokenizer reads, when it is not nil
	// (W24).
	alias *aliasExpander
	// recording makes nextChar keep each character that it consumes in
	// recorded, from the input or from the text of an alias, so that
	// recorded holds the text that the offsets of the tokens count.
	recording bool
	recorded  []byte
	// lineAtATime makes a new line end its token at once. The tokenizer
	// then never reads past the new line that ends a command, so that a
	// command that reads the same input finds the next line (W28).
	lineAtATime bool
	// aliasPushed is true when delimit replaced a word with the text of an
	// alias, until takeAliasPushed takes it.
	aliasPushed bool
	// freeStates holds the states of tokens that nextToken gave back, for
	// the next tokens, so that each token does not make a new one.
	freeStates []*tokenParseState
	// hereCuts holds the here-documents in command substitutions that
	// cutHereDocAtClose ended, for the warnings of bash.
	hereCuts []HereDocCut
	// hereLeft holds the command substitutions that readHereDocBodiesLeftPending
	// completed, for the warnings of bash.
	hereLeft []HereDocLeft
	// paramInDoubleQuotes tells consumeNestedExpansion that the ${...}
	// that it consumes is in double quotes.
	paramInDoubleQuotes bool
	// checkSubst, when it is not nil, makes the tokenizer parse the
	// command of each command substitution with these options when it
	// reads it, as bash does, and fail with an ErrSubstSyntax. Reader sets
	// it. brush has no such step.
	checkSubst *ParserOptions
	// hereTabs counts the tabs that the tokenizer removed at the start of
	// the current line of the body of a here-document with <<-.
	hereTabs int
}

// HereDocLeft is a command substitution that ended before the bodies of
// its here-documents, as in $(cat <<EOF). bash reads the bodies from the
// lines after it, and warns. brush has no such type.
type HereDocLeft struct {
	// Count is the number of here-documents whose bodies were left.
	Count int
	// Line is the line where the command substitution ends. It counts
	// from 1 at the start of the text read.
	Line int
}

// HereDocCut is a here-document in a command substitution whose body
// ended at a line of its tag and the ")" that closes the command
// substitution, such as "EOF)". bash ends the body there, and warns that
// it ends at the end of the file. brush has no such type.
type HereDocCut struct {
	// Tag is the tag, with its quotes removed.
	Tag string
	// Line is the line of the here tag, and EndLine the line that ended
	// the body. They count from 1 at the start of the text read.
	Line, EndLine int
}

// takeAliasPushed returns true if delimit replaced a word with the text of
// an alias since the last call. The character that the caller peeked is
// then no longer the next one.
func (t *tokenizer) takeAliasPushed() bool {
	pushed := t.aliasPushed
	t.aliasPushed = false
	return pushed
}

// unreadChars holds characters that the tokenizer read ahead and put back.
type unreadChars struct {
	// chars holds the characters in reverse order, the next one last.
	chars []rune
	// resumeAt is the position of the cursor after the tokenizer reads all
	// of them again. It is the position after the read ahead, not the
	// position after the characters.
	resumeAt Position
}

// newTokenizer returns a tokenizer that reads r.
func newTokenizer(r io.Reader, options TokenizerOptions) *tokenizer {
	cr := newCharReader(r)
	cr.big5 = options.Big5
	return &tokenizer{
		options:               options,
		charReader:            cr,
		readBodiesLeftPending: true,
		crossState: crossTokenParseState{
			cursor: Position{Offset: 0, Line: 1, Column: 1},
			frame:  newExpansionFrame(),
		},
	}
}

// currentLocation returns the position of the cursor.
func (t *tokenizer) currentLocation() Position {
	return t.crossState.cursor
}

// nextChar reads and consumes the next character, and moves the cursor
// past it. ok is false at the end of the input.
func (t *tokenizer) nextChar() (c rune, ok bool, err error) {
	if t.alias != nil {
		// The text of an alias comes first. Its characters move the
		// offset, so that it counts the text that the tokenizer read, but
		// not the line and the column, which count the input.
		if c, ok := t.alias.next(); ok {
			t.crossState.cursor.Offset += charLen(c)
			t.record(c)
			return c, true, nil
		}
	}
	fromUnread := false
	if t.unread != nil && len(t.unread.chars) != 0 {
		fromUnread = true
		n := len(t.unread.chars)
		c, ok = t.unread.chars[n-1], true
		t.unread.chars = t.unread.chars[:n-1]
	} else {
		next := t.charReader.next()
		if next.ok && next.res.err != nil {
			return 0, false, ErrRead{Err: next.res.err}
		}
		c, ok = next.res.c, next.ok
	}

	if ok {
		if c == '\n' {
			t.crossState.cursor.Line++
			t.crossState.cursor.Column = 1
		} else {
			t.crossState.cursor.Column++
		}
		t.crossState.cursor.Offset += charLen(c)
		if !fromUnread {
			// A character that was put back was recorded when it was
			// first read.
			t.record(c)
		}
	}

	if t.unread != nil && len(t.unread.chars) == 0 {
		t.crossState.cursor = t.unread.resumeAt
		t.unread = nil
	}
	return c, ok, nil
}

// record keeps c in recorded, when the tokenizer records what it reads.
func (t *tokenizer) record(c rune) {
	if t.recording {
		t.recorded = appendChar(t.recorded, c)
	}
}

// consumeChar consumes the next character.
func (t *tokenizer) consumeChar() error {
	_, _, err := t.nextChar()
	return err
}

// peekChar returns the next character, and does not consume it. ok is false
// at the end of the input.
func (t *tokenizer) peekChar() (c rune, ok bool, err error) {
	if t.alias != nil {
		if c, ok, _ := t.alias.peek(0); ok {
			return c, true, nil
		}
	}
	if t.unread != nil && len(t.unread.chars) != 0 {
		return t.unread.chars[len(t.unread.chars)-1], true, nil
	}
	return peekedChar(t.charReader.peek())
}

// peekSecondChar returns the character after the next one, and consumes
// neither. ok is false at the end of the input.
func (t *tokenizer) peekSecondChar() (c rune, ok bool, err error) {
	// The text of an alias comes first.
	if t.alias != nil {
		c, ok, held := t.alias.peek(1)
		switch {
		case ok:
			return c, true, nil
		case held == 1:
			// The text holds one character. The one after it is the next
			// one of the rest.
			if t.unread != nil && len(t.unread.chars) != 0 {
				return t.unread.chars[len(t.unread.chars)-1], true, nil
			}
			return peekedChar(t.charReader.peek())
		}
	}
	// The unread characters come first. They are in reverse order, the next
	// one last.
	var unread []rune
	if t.unread != nil {
		unread = t.unread.chars
	}
	switch len(unread) {
	case 0:
		return peekedChar(t.charReader.peekSecond())
	case 1:
		return peekedChar(t.charReader.peek())
	}
	return unread[len(unread)-2], true, nil
}

// peekAt returns the character i places after the next one, and consumes
// nothing. peekAt(0) is peekChar. ok is false past the end of the input.
func (t *tokenizer) peekAt(i int) (c rune, ok bool, err error) {
	if t.alias != nil {
		c, ok, held := t.alias.peek(i)
		if ok {
			return c, true, nil
		}
		i -= held
	}
	if t.unread != nil {
		n := len(t.unread.chars)
		if i < n {
			return t.unread.chars[n-1-i], true, nil
		}
		i -= n
	}
	return peekedChar(t.charReader.peekAt(i))
}

// peekedChar returns the character of a peeked item. A peeked item that is
// an error gives ErrFailedDecoding.
func peekedChar(item charOption) (rune, bool, error) {
	switch {
	case !item.ok:
		return 0, false, nil
	case item.res.err != nil:
		return 0, false, ErrFailedDecoding{}
	}
	return item.res.c, true, nil
}

// peekIs returns true if the next character is c.
func (t *tokenizer) peekIs(c rune) (bool, error) {
	next, ok, err := t.peekChar()
	return ok && next == c, err
}

// peekSecondIs returns true if the character after the next one is c.
func (t *tokenizer) peekSecondIs(c rune) (bool, error) {
	next, ok, err := t.peekSecondChar()
	return ok && next == c, err
}

// skipLineContinuations consumes the line continuations (a backslash and a
// new line) that are next in the input. Bash removes them as it reads the
// input, before all else sees it. The exceptions are the places where a
// backslash is literal: right after a backslash that escapes, in single
// quotes (also in $'...'), in a comment, and in the body of a here-document
// whose tag is quoted. The tokenizer calls this function at each place where
// it reads input from which they are removed.
func (t *tokenizer) skipLineContinuations() error {
	for {
		backslash, err := t.peekIs('\\')
		if err != nil || !backslash {
			return err
		}
		newline, err := t.peekSecondIs('\n')
		if err != nil || !newline {
			return err
		}
		if err := t.consumeChar(); err != nil {
			return err
		}
		if err := t.consumeChar(); err != nil {
			return err
		}
	}
}

// backslashIsLiteral returns true if a backslash next in the input is
// literal, for the state of the token in progress. Otherwise it can start a
// line continuation. See skipLineContinuations.
func (t *tokenizer) backslashIsLiteral(state *tokenParseState) bool {
	if state.inEscape {
		return true
	}
	switch state.quoteMode.(type) {
	case quoteSingle, quoteAnsiC:
		return true
	}

	// The body of a here-document follows the new line that ends the line
	// that holds its tag.
	frame := &t.crossState.frame
	inHereDocBody := false
	switch frame.hereState.(type) {
	case hereInHereDocs:
		inHereDocBody = true
	case hereNextLineIsHereDoc:
		inHereDocBody = state.isNewline()
	}
	if !inHereDocBody {
		return false
	}

	// The whole body is literal if its tag was quoted. Otherwise, the
	// tokenizer reads a backslash that escapes another together with it, so
	// the next one is never escaped.
	return len(frame.currentHereTags) != 0 && frame.currentHereTags[0].tagWasEscapedOrQuoted
}

// consumeNestedExpansion consumes the rest of a nested expansion, and adds it
// to the token of state. The opening of the expansion, such as "$(", is
// already in the token.
func (t *tokenizer) consumeNestedExpansion(state *tokenParseState, expansion nestedExpansion) error {
	// This function and nextToken call each other, as deep as the input
	// nests expansions. A limit keeps input with deep nesting from an
	// overflow of the stack.
	depth := t.crossState.frame.depth + 1
	if depth > maxExpansionNesting {
		return ErrExpansionNestingTooDeep{}
	}

	// Push a frame for the contents of the expansion. No state of the
	// enclosing frame applies to them: they are all part of one word, so no
	// token of theirs can be, or end, a here tag pending before it, and they
	// cannot be in a ((...)) command. Pop the frame, which restores the
	// enclosing frame, when they end.
	frame := newExpansionFrame()
	frame.expansion = expansion
	frame.hasExpansion = true
	frame.depth = depth
	frame.start = t.crossState.cursor
	frame.closersNeeded = expansion.closersAfterOpening()
	frame.commandWord = true
	frame.inDoubleQuotes = expansion == expParameterExpansion && t.paramInDoubleQuotes
	t.paramInDoubleQuotes = false

	// The frames share the queue of tokens, but no token is queued across a
	// push or a pop. The tokenizer reads tokens from the input, and so
	// consumes expansions, only when the queue is empty, and the consumption
	// of one leaves it empty.
	//
	// In the POSIX mode, bash expands the aliases of the command of a
	// command substitution when it reads it, and the text of the word
	// holds their texts (W42). The command starts as a command does.
	// brush expands no alias there.
	a := t.alias
	if a != nil && a.posix && a.lookup != nil && (expansion == expCommandSubstitution || expansion == expFunctionSubstitution) {
		frame.aliases = true
		saved, savedDepth, savedProcSubst := a.lexState, a.depth, len(a.procSubst)
		a.lexState = lexState{}
		defer func() {
			a.lexState, a.depth, a.procSubst = saved, savedDepth, a.procSubst[:savedProcSubst]
		}()
	}
	enclosing := t.crossState.frame
	t.crossState.frame = frame
	err := t.consumeExpansionContents(state, expansion)
	t.crossState.frame = enclosing
	return err
}

// consumeExpansionContents consumes the tokens of the contents of a nested
// expansion, through its closing character, and adds their text to the
// token of state.
func (t *tokenizer) consumeExpansionContents(state *tokenParseState, expansion nestedExpansion) error {
	var bodies strings.Builder
	// The tokens of the command, when the tokenizer checks its syntax.
	check := t.checkSubst != nil && (expansion == expCommandSubstitution || expansion == expFunctionSubstitution)
	var tokens []Token

	for {
		result, err := t.nextToken()
		if err != nil {
			return err
		}

		switch result.reason {
		case reasonUnescapedNewLine:
			// The bodies set aside go after the rest of the line that holds
			// their tags.
			state.appendStr(bodies.String())
			bodies.Reset()

		case reasonExpansionClosingChar:
			// The closing character comes next. Consume it too.
			closingChar, ok, err := t.nextChar()
			if err != nil {
				return err
			}
			if !ok {
				return expansion.unterminatedError(t.crossState.frame.start)
			}

			here := t.crossState.frame.hereState
			if awaitingTag(here) {
				// The expansion ended right after a here-document operator,
				// as in "$(cat <<)".
				return ErrMissingHereTag{Found: string(closingChar)}
			} else if _, next := here.(hereNextLineIsHereDoc); next && t.readBodiesLeftPending {
				if err := t.readHereDocBodiesLeftPending(state); err != nil {
					return err
				}
				// The bodies come after the rest of the line. The command
				// runs with them, and its syntax is checked then.
				check = false
			}
			if check {
				if err := t.checkSubstSyntax(tokens, closingChar); err != nil {
					return err
				}
			}

			state.appendChar(closingChar)
			return nil

		case reasonEndOfInput:
			return expansion.unterminatedError(t.crossState.frame.start)
		}

		if check && result.token != nil {
			if tok, ok := trimTokenBlanks(result.token); ok {
				tokens = append(tokens, tok)
			}
		}
		if (expansion == expCommandSubstitution || expansion == expFunctionSubstitution) && result.token != nil &&
			result.reason != reasonHereDocumentBodyStart && result.reason != reasonHereDocumentBodyEnd &&
			result.reason != reasonHereDocumentEndTag {
			t.crossState.frame.noteToken(result.token)
		}
		appendExpansionToken(state, &bodies, result)
	}
}

// checkSubstSyntax parses tokens, the command of a command substitution
// that ends at the character closer, as bash parses it when it reads the
// script. A syntax error in it is an ErrSubstSyntax.
func (t *tokenizer) checkSubstSyntax(tokens []Token, closer rune) error {
	_, err := ParseTokens(tokens, *t.checkSubst)
	if err == nil {
		return nil
	}
	var near ErrParsingNear
	if errors.As(err, &near) {
		return ErrSubstSyntax{Near: &near.Position, Closer: closer}
	}
	return ErrSubstSyntax{Closer: closer}
}

// trimTokenBlanks returns tok without the blanks that the tokens of a
// nested expansion keep before them, as the token would be at the top
// level. ok is false for a token of blanks only. An empty token, such as
// the body of an empty here-document, stays.
func trimTokenBlanks(tok Token) (Token, bool) {
	text := tok.Str()
	trimmed := strings.TrimLeft(text, " \t")
	if trimmed == "" && text != "" {
		return nil, false
	}
	n := len(text) - len(trimmed)
	if n == 0 {
		return tok, true
	}
	span := tok.Location()
	span.Start.Offset += n
	span.Start.Column += n
	if _, op := tok.(OperatorToken); op {
		return OperatorToken{Text: trimmed, Span: span}, true
	}
	return WordToken{Text: trimmed, Span: span}, true
}

// readHereDocBodiesLeftPending reads the bodies of the here-documents that
// are still pending when the contents of a nested expansion end, as in
// "$(cat <<EOF)". This completes the text of the expansion. The function adds
// to the token of state the tokens held back for the bodies, and then the
// bodies, as if the line ended right before the closing character of the
// expansion. That character is consumed, but not yet added.
//
// Bash accepts this, with a warning. It reads the bodies from the lines
// after the current one, before the other here-documents pending by then.
// So the function sets the rest of the line aside, reads the bodies, and
// puts the rest of the line back, to be tokenized as if the bodies were not
// there.
func (t *tokenizer) readHereDocBodiesLeftPending(state *tokenParseState) error {
	restOfLineStart := t.crossState.cursor
	t.hereLeft = append(t.hereLeft, HereDocLeft{Count: len(t.crossState.frame.currentHereTags), Line: restOfLineStart.Line})
	var restOfLine []rune
	for {
		c, ok, err := t.nextChar()
		if err != nil {
			return err
		}
		if !ok {
			break
		}
		restOfLine = append(restOfLine, c)
		if c == '\n' {
			break
		}
	}

	// As when a line ends, the held tokens come out in order, with the
	// bodies and the end tags between them. The bodies go after all of them.
	t.crossState.frame.hereState = hereInHereDocs{}
	var bodies strings.Builder
	for !isHereNone(t.crossState.frame.hereState) || len(t.crossState.queuedTokens) != 0 {
		result, err := t.nextToken()
		if err != nil {
			return err
		}
		appendExpansionToken(state, &bodies, result)
	}
	state.appendStr(bodies.String())
	state.appendChar('\n')

	if len(restOfLine) != 0 {
		for i, j := 0, len(restOfLine)-1; i < j; i, j = i+1, j-1 {
			restOfLine[i], restOfLine[j] = restOfLine[j], restOfLine[i]
		}
		resumeAt := t.crossState.cursor
		t.crossState.cursor = restOfLineStart
		t.unread = &unreadChars{chars: restOfLine, resumeAt: resumeAt}
	}
	return nil
}

// consumeDollarOrBackquote consumes a "$" or a backquote (c, the next
// character) and the expansion that it starts, such as $(...), ${...} or
// `...`. It adds all of it to the token of state. inDoubleQuotes tells if c
// is inside double quotes, which state does not always track, for example
// inside an extended glob pattern.
func (t *tokenizer) consumeDollarOrBackquote(state *tokenParseState, c rune, inDoubleQuotes bool) error {
	if c != '$' {
		return t.consumeBackquote(state, c)
	}

	// Consume the "$", so that the tokenizer can peek past it.
	if err := t.consumeChar(); err != nil {
		return err
	}
	if err := t.skipLineContinuations(); err != nil {
		return err
	}

	// Peek past it to see what follows.
	afterDollar, ok, err := t.peekChar()
	if err != nil {
		return err
	}
	switch {
	case ok && afterDollar == '(':
		// Add the "$" that was consumed, and consume and add the "(".
		state.appendChar('$')
		if err := t.appendNextChar(state); err != nil {
			return err
		}

		// Check if this can be an arithmetic expansion, one that starts
		// with "$((".
		if err := t.skipLineContinuations(); err != nil {
			return err
		}
		expansion := expCommandSubstitution
		paren, err := t.peekIs('(')
		if err != nil {
			return err
		}
		if paren {
			// Consume and add the second "(".
			if err := t.appendNextChar(state); err != nil {
				return err
			}
			expansion = expArithmeticExpansion
		}
		return t.consumeNestedExpansion(state, expansion)

	case ok && afterDollar == '[':
		state.appendChar('$')
		if err := t.appendNextChar(state); err != nil {
			return err
		}
		return t.consumeNestedExpansion(state, expLegacyArithmeticExpansion)

	case ok && afterDollar == '{':
		state.appendChar('$')
		if err := t.appendNextChar(state); err != nil {
			return err
		}
		// bash 5.3 reads "${" and a blank, a new line or "|" as the start
		// of ${ command; } or ${| command; }. brush reads a parameter
		// expansion.
		next, ok, err := t.peekChar()
		if err != nil {
			return err
		}
		if ok && isFunctionSubstitutionChar(next) {
			if next == '|' {
				if err := t.appendNextChar(state); err != nil {
					return err
				}
			}
			return t.consumeNestedExpansion(state, expFunctionSubstitution)
		}
		t.paramInDoubleQuotes = inDoubleQuotes
		return t.consumeNestedExpansion(state, expParameterExpansion)

	case ok && afterDollar == '$':
		// "$$" is a parameter of its own. What follows it starts nothing.
		if err := t.consumeChar(); err != nil {
			return err
		}
		state.appendStr("$$")

	case ok && afterDollar == '\'' && !inDoubleQuotes:
		// $'...' is an ANSI C quote, but only outside double quotes.
		state.appendChar('$')
		state.quoteMode = quoteAnsiC{pos: t.crossState.cursor}
		if err := t.appendNextChar(state); err != nil {
			return err
		}

	default:
		// This is another character, or the end of the input. Either way,
		// add the "$" that was consumed.
		state.appendChar('$')
	}
	return nil
}

// isFunctionSubstitutionChar returns true if c, after "${", starts the
// ${ command; } or ${| command; } of bash 5.3.
func isFunctionSubstitutionChar(c rune) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '|'
}

// consumeProcessSubstitution consumes a process substitution in a word,
// from its "<" or ">" (c, the next character) and "(" to the ")" that closes
// it, and adds it to the token of state. The command is read as the command
// of $(command) is. brush has no such step (see readToken).
func (t *tokenizer) consumeProcessSubstitution(state *tokenParseState, c rune) error {
	if err := t.consumeChar(); err != nil {
		return err
	}
	state.appendChar(c)
	if err := t.appendNextChar(state); err != nil {
		return err
	}
	return t.consumeNestedExpansion(state, expCommandSubstitution)
}

// appendNextChar consumes the next character, which the caller peeked, and
// adds it to the token of state.
func (t *tokenizer) appendNextChar(state *tokenParseState) error {
	c, _, err := t.nextChar()
	if err != nil {
		return err
	}
	state.appendChar(c)
	return nil
}

// consumeBackquote consumes the backquote c, which is the next character,
// and the command up to the backquote that closes it. It adds all of it to
// the token of state.
func (t *tokenizer) consumeBackquote(state *tokenParseState, c rune) error {
	backquotePos := t.crossState.cursor
	if err := t.consumeChar(); err != nil {
		return err
	}

	// Add the opening backquote to the token.
	state.appendChar(c)

	// Read on until a backquote that is not escaped.
	escapingEnabled := false
	for done := false; !done; {
		// As in bash, the tokenizer removes line continuations everywhere,
		// even in quotes in the command, but not right after a backslash
		// that escapes.
		if !escapingEnabled {
			if err := t.skipLineContinuations(); err != nil {
				return err
			}
		}

		cib, ok, err := t.nextChar()
		if err != nil {
			return err
		}
		if !ok {
			return ErrUnterminatedBackquote{Pos: backquotePos}
		}

		// Add it to the token in all cases.
		state.appendChar(cib)

		if !escapingEnabled && cib == '\\' {
			escapingEnabled = true
		} else {
			// Look for a backquote that is not escaped, which ends the
			// command.
			if !escapingEnabled && cib == '`' {
				done = true
			}
			escapingEnabled = false
		}
	}
	return nil
}

// removeHereEndTag ends the body of the first pending here-document if the
// token in progress ends with its end tag. It sets result, and returns true,
// when it does. endsWithNewline tells if the token ends with the new line
// after the tag.
func (t *tokenizer) removeHereEndTag(state *tokenParseState, result **tokenizeResult, endsWithNewline bool) (bool, error) {
	// Stop if there is not even a start tag.
	if len(t.crossState.frame.currentHereTags) == 0 {
		return false, nil
	}

	next := t.crossState.frame.currentHereTags[0]
	tagStr := next.tag
	if next.tagWasEscapedOrQuoted {
		tagStr = UnquoteHereTag(next.tag)
	}
	if !endsWithNewline {
		tagStr = strings.TrimSuffix(tagStr, "\n")
	}
	if next.removeTabs && strings.HasPrefix(tagStr, "\t") {
		// bash compares a line with the tag before it removes the tabs
		// of the line, so a tag that starts with tabs matches a line with
		// the same tabs only. brush compares after.
		lead := len(tagStr) - len(strings.TrimLeft(tagStr, "\t"))
		if t.hereTabs != lead {
			return false, nil
		}
		tagStr = tagStr[lead:]
	}

	// At the end of the input, the line of the end tag can lack its new
	// line, as in "cat <<EOF\nbody\nEOF". An empty tag then matches the
	// nothing after the last new line, which is not a line. As in bash, the
	// body of an empty tag ends only at an empty line.
	if tagStr == "" {
		return false, nil
	}

	// The token holds the whole body so far, so the check looks at its
	// end only, and does not copy it.
	if !state.endsWith(tagStr) {
		return false, nil
	}
	without := len(state.tokenSoFar) - len(tagStr)
	// The tag must be at the start of the here-document, or after a new
	// line.
	if without != 0 && state.tokenSoFar[without-1] != '\n' {
		return false, nil
	}

	state.tokenSoFar = state.tokenSoFar[:without]

	// Delimit the end of the body of the here-document.
	r, err := t.delimit(state, reasonHereDocumentBodyEnd)
	if err != nil {
		return false, err
	}
	*result = r
	return true, nil
}

// canStartExtglob returns true if c, before a "(", starts an extended glob
// pattern.
func canStartExtglob(c rune) bool {
	switch c {
	case '@', '!', '?', '+', '*':
		return true
	}
	return false
}

// canStartOperator returns true if c can start an operator.
func canStartOperator(c rune) bool {
	switch c {
	case '&', '(', ')', ';', '\n', '|', '<', '>':
		return true
	}
	return false
}

// isOperator returns true if s is an operator.
func (t *tokenizer) isOperator(s string) bool {
	// The operators that are not POSIX.
	if !t.options.ShMode {
		switch s {
		case "<<<", "&>", "&>>", ";;&", ";&", "|&":
			return true
		}
	}

	switch s {
	case "&", "&&", "(", ")", ";", ";;", "\n", "|", "||", "<", ">", ">|", "<<", ">>", "<&", ">&", "<<-", "<>":
		return true
	}
	return false
}

// appendExpansionToken adds the text of a token from the contents of a
// nested expansion to the text of the expansion, in the token of state. The
// bodies and the end tags of here-documents are the exception. They come out
// before the rest of the line that holds their tags, so the function sets
// them aside in bodies, to follow it.
func appendExpansionToken(state *tokenParseState, bodies *strings.Builder, result tokenizeResult) {
	var text string
	if result.token != nil {
		text = result.token.Str()
	}
	switch result.reason {
	case reasonHereDocumentBodyStart:
		bodies.WriteByte('\n')
	case reasonHereDocumentBodyEnd, reasonHereDocumentEndTag:
		bodies.WriteString(text)
	default:
		state.appendStr(text)
	}
}

// doesCharNewlyAffectQuoting returns true if c changes the escapes or the
// quotes of the token in progress.
func doesCharNewlyAffectQuoting(state *tokenParseState, c rune) bool {
	// Inside an escape, nothing affects the quotes.
	if state.inEscape {
		return false
	}

	switch state.quoteMode.(type) {
	case quoteDouble, quoteAnsiC:
		// Inside double quotes or an ANSI C quote, only some escapes count.
		return c == '\\'
	case quoteSingle:
		// Inside single quotes, nothing affects the quotes.
		return false
	}
	// Outside quotes, look for a quote or a backslash.
	return isQuotingChar(c)
}
