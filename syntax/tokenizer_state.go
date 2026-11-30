package syntax

// This file ports src/tokenizer.rs of brush-parser.

import (
	"strings"
	"unicode/utf8"
)

// quoteMode is the kind of quote that the token in progress is in.
type quoteMode interface {
	isQuoteMode()
}

// quoteNone is the mode outside quotes.
type quoteNone struct{}

// quoteAnsiC is the mode inside an ANSI C quote ($'...'). pos is the
// position of its opening quote.
type quoteAnsiC struct{ pos Position }

// quoteSingle is the mode inside single quotes. pos is the position of the
// opening quote.
type quoteSingle struct{ pos Position }

// quoteDouble is the mode inside double quotes. pos is the position of the
// opening quote.
type quoteDouble struct{ pos Position }

func (quoteNone) isQuoteMode()   {}
func (quoteAnsiC) isQuoteMode()  {}
func (quoteSingle) isQuoteMode() {}
func (quoteDouble) isQuoteMode() {}

// hereState is the state of the work on here-documents.
type hereState interface {
	isHereState()
}

// hereNone is the state when the tokenizer has no here-documents to read.
type hereNone struct{}

// hereNextTokenIsHereTag is the state after a here-document operator, before
// the operator is delimited. The next token is the tag.
type hereNextTokenIsHereTag struct {
	removeTabs bool
}

// hereCurrentTokenIsHereTag is the state after the tokenizer read the
// operator. The token in progress is the tag, when it ends.
type hereCurrentTokenIsHereTag struct {
	removeTabs          bool
	operatorTokenResult tokenizeResult
}

// hereNextLineIsHereDoc is the state where the next line is the body of a
// here-document.
type hereNextLineIsHereDoc struct{}

// hereInHereDocs is the state inside the lines that hold the bodies of one
// or more here-documents that follow each other.
type hereInHereDocs struct{}

func (hereNone) isHereState()                  {}
func (hereNextTokenIsHereTag) isHereState()    {}
func (hereCurrentTokenIsHereTag) isHereState() {}
func (hereNextLineIsHereDoc) isHereState()     {}
func (hereInHereDocs) isHereState()            {}

// awaitingTag returns true if the tokenizer read a here-document operator,
// but not yet its tag.
func awaitingTag(h hereState) bool {
	switch h.(type) {
	case hereNextTokenIsHereTag, hereCurrentTokenIsHereTag:
		return true
	}
	return false
}

// isHereNone returns true if h is hereNone.
func isHereNone(h hereState) bool {
	_, ok := h.(hereNone)
	return ok
}

// isInHereDocs returns true if h is hereInHereDocs.
func isInHereDocs(h hereState) bool {
	_, ok := h.(hereInHereDocs)
	return ok
}

// hereTag is the tag of a here-document whose body the tokenizer has not
// read yet.
type hereTag struct {
	tag                   string
	tagWasEscapedOrQuoted bool
	removeTabs            bool
	position              Position
	// bodyLine is the line of the new line after which the body starts,
	// or 0 before it. brush has no such field.
	bodyLine           int
	tokens             []tokenizeResult
	pendingTokensAfter []tokenizeResult
}

// crossTokenParseState is the state that the tokenizer keeps from one token
// to the next.
type crossTokenParseState struct {
	// cursor is the position in the input. Errors report it.
	cursor Position
	// queuedTokens holds tokens that the tokenizer read already. The
	// tokenizer returns them before it reads more input.
	queuedTokens []tokenizeResult
	// frame is the state of the expansion that the tokenizer reads. See
	// expansionFrame.
	frame expansionFrame
}

// nestedExpansion is an expansion in brackets. The tokenizer reads its
// contents with recursion, in an expansionFrame of their own, while it
// consumes the expansion as part of a word.
type nestedExpansion int

// The kinds of nested expansions.
const (
	// expCommandSubstitution is $(...).
	expCommandSubstitution nestedExpansion = iota
	// expArithmeticExpansion is $((...)).
	expArithmeticExpansion
	// expLegacyArithmeticExpansion is $[...].
	expLegacyArithmeticExpansion
	// expParameterExpansion is ${...}.
	expParameterExpansion
	// expFunctionSubstitution is the ${ command; } or ${| command; } of
	// bash 5.3, which runs the command in the shell itself. brush does not
	// have it.
	expFunctionSubstitution
)

// String returns the name of the expansion in brush.
func (e nestedExpansion) String() string {
	switch e {
	case expCommandSubstitution:
		return "CommandSubstitution"
	case expArithmeticExpansion:
		return "ArithmeticExpansion"
	case expLegacyArithmeticExpansion:
		return "LegacyArithmeticExpansion"
	case expParameterExpansion:
		return "ParameterExpansion"
	case expFunctionSubstitution:
		return "FunctionSubstitution"
	}
	return "nestedExpansion(?)"
}

// closingChar returns the character that closes the expansion.
func (e nestedExpansion) closingChar() rune {
	switch e {
	case expLegacyArithmeticExpansion:
		return ']'
	case expParameterExpansion, expFunctionSubstitution:
		return '}'
	}
	return ')'
}

// isArithmetic returns true if the contents of the expansion are
// arithmetic, where "<<" is a shift.
func (e nestedExpansion) isArithmetic() bool {
	return e == expArithmeticExpansion || e == expLegacyArithmeticExpansion
}

// openingChar returns the character that pairs with the closing character
// in the contents of the expansion: the "(" of "$( (a) )", or the "[" of
// "$[ a[1] ]". ok is false for ${...}, because bash does not pair braces
// there. It is false for ${ command; } too, where the "{" and the "}" that
// pair are reserved words (see expansionFrame.noteToken).
func (e nestedExpansion) openingChar() (c rune, ok bool) {
	switch e {
	case expCommandSubstitution, expArithmeticExpansion:
		return '(', true
	case expLegacyArithmeticExpansion:
		return '[', true
	}
	return 0, false
}

// closersAfterOpening returns the number of closing characters that end the
// expansion, from the point after its opening. It is two for "$((", whose
// opening leaves two parentheses open, and one for the others.
func (e nestedExpansion) closersAfterOpening() int {
	if e == expArithmeticExpansion {
		return 2
	}
	return 1
}

// unterminatedError returns the error for input that ends before the
// expansion closes. start is where its contents start.
func (e nestedExpansion) unterminatedError(start Position) error {
	switch e {
	case expParameterExpansion:
		return ErrUnterminatedVariable{Pos: start}
	case expFunctionSubstitution:
		return ErrUnterminatedFunctionSubstitution{}
	}
	return ErrUnterminatedExpansion{}
}

// expansionFrame is the state of the tokenizer for one frame of the stack of
// nested expansions. The bottom frame is the top level of the input, outside
// all expansions. When the tokenizer consumes a nested expansion, it pushes a
// new frame for the contents, and pops it at the end of the expansion. Bash
// saves and restores the state of its parser around a command substitution
// in the same way. The stack is the recursion: each call that consumes a
// nested expansion holds the frame that encloses it.
type expansionFrame struct {
	// expansion is the expansion whose contents the frame holds, when
	// hasExpansion is true. The bottom frame has none.
	expansion    nestedExpansion
	hasExpansion bool
	// depth is the number of frames that enclose this one. See
	// maxExpansionNesting.
	depth int
	// start is where the contents of the expansion start.
	start Position
	// hereState is the state of the work on here-documents.
	hereState hereState
	// currentHereTags is the queue of the tags whose bodies the tokenizer
	// has not found yet.
	currentHereTags []hereTag
	// closersNeeded is the number of closing characters (see
	// nestedExpansion.closingChar) that the expansion needs before it ends.
	// The contents can also hold the closing character, paired with an
	// opening character of their own (see nestedExpansion.openingChar). Each
	// opening character adds one.
	closersNeeded int
	// arithmeticCommandParens is the number of parentheses of the ((...))
	// command that are still open, or zero outside such a command. Inside
	// one, "<<" is a shift and not a here-document operator. In the contents
	// of an arithmetic expansion, "<<" is always a shift. See
	// nestedExpansion.isArithmetic.
	arithmeticCommandParens int

	// The fields below are additions of hail. brush has none of them.

	// cases holds the state of each case command that is open in the
	// contents of a command substitution, the innermost last. The ")" that
	// ends a pattern, and the "(" that can start one, close and open
	// nothing, as in bash, which parses the contents of $(...) as a
	// command. brush counts them, and ends $(case a in a) ...) at the ")"
	// of the pattern.
	cases []caseState
	// commandWord is true when the next word of the contents can be a
	// reserved word, such as case or esac.
	commandWord bool
	// aliases is true for the contents of a command substitution whose
	// aliases the tokenizer expands, in the POSIX mode.
	aliases bool
	// inDoubleQuotes is true for the contents of a ${...} in double
	// quotes. In the POSIX mode, a "'" there is text, unless it follows an
	// operator that takes a pattern (see posixQuoteIsText).
	inDoubleQuotes bool
}

// posixQuoteIsText returns true if a "'" after text, the contents of a
// ${...} in double quotes so far, is text in the POSIX mode, as in
// "${x+'a}". bash reads it as a quote after an operator that takes a
// pattern, such as the "#" of "${x#'a'}", as parse_matched_pair does with
// dolbrace_state. brush reads every "'" there as a quote.
func posixQuoteIsText(text []byte) bool {
	const ops = "#%^,~:-=?+/"
	afterOp := false
	for i, c := range text {
		switch {
		case afterOp:
			if strings.IndexByte(ops, c) < 0 {
				return true
			}
		case i > 0 && strings.IndexByte("%#/^,", c) >= 0:
			return false
		case strings.IndexByte(ops, c) >= 0:
			afterOp = true
		}
	}
	return true
}

// caseState is where the tokenizer is in a case command that is open in the
// contents of a command substitution.
type caseState int

// The states of a case command.
const (
	// caseWord waits for the word after case.
	caseWord caseState = iota
	// caseIn waits for the in after the word.
	caseIn
	// casePatternStart waits for the first word of a pattern, or for esac.
	casePatternStart
	// casePattern is in a pattern, after its first word.
	casePattern
	// caseBody is in the commands of an item, after the ")" of its pattern.
	caseBody
)

// inCasePattern returns true if the next ")" ends the pattern of a case
// command (see expansionFrame.cases).
func (f *expansionFrame) inCasePattern() bool {
	n := len(f.cases)
	return n > 0 && (f.cases[n-1] == casePatternStart || f.cases[n-1] == casePattern)
}

// noteToken notes a token of the contents of a command substitution, with
// its text as written, to follow the case commands in them (see
// expansionFrame.cases). It is a rough form of the parser of bash, which
// knows the reserved words only where a command can start.
func (f *expansionFrame) noteToken(tok Token) {
	text := strings.TrimLeft(tok.Str(), " \t")
	if text == "" {
		return
	}
	n := len(f.cases)
	top := caseBody
	if n > 0 {
		top = f.cases[n-1]
	}
	if _, op := tok.(OperatorToken); op {
		switch {
		case n > 0 && top == casePatternStart && text == "(":
			// The "(" that can start a pattern opens nothing. The word
			// after it is a pattern, even esac, as in bash.
			f.cases[n-1] = casePattern
			return
		case n > 0 && (top == caseWord || top == caseIn || top == casePatternStart) && text == "\n":
			// New lines can come before in and before a pattern.
			return
		case n > 0 && (top == casePatternStart || top == casePattern) && text == ")":
			f.cases[n-1] = caseBody
			f.commandWord = true
			return
		case n > 0 && top == casePattern && text == "|":
			// The word after "|" is a pattern, even esac, as in bash.
			return
		case n > 0 && top == caseBody && (text == ";;" || text == ";&" || text == ";;&"):
			f.cases[n-1] = casePatternStart
			return
		}
		switch text {
		case "\n", ";", "&", "&&", "||", "|", "|&", "(", ")", ";;", ";&", ";;&":
			f.commandWord = true
		default:
			// A redirection. Its target comes next.
			f.commandWord = false
		}
		return
	}
	switch {
	case n > 0 && top == caseWord:
		f.cases[n-1] = caseIn
		f.commandWord = false
		return
	case n > 0 && top == caseIn:
		if text == "in" {
			f.cases[n-1] = casePatternStart
		}
		return
	case n > 0 && top == casePatternStart && text == "esac":
		f.cases = f.cases[:n-1]
		f.commandWord = true
		return
	case n > 0 && (top == casePatternStart || top == casePattern):
		f.cases[n-1] = casePattern
		return
	}
	if f.commandWord {
		switch text {
		case "case":
			f.cases = append(f.cases, caseWord)
			f.commandWord = false
			return
		case "esac":
			if n > 0 {
				f.cases = f.cases[:n-1]
			}
			return
		case "{", "}":
			// In ${ command; }, a group command needs its own "}" before
			// the one that ends the expansion.
			if f.hasExpansion && f.expansion == expFunctionSubstitution {
				if text == "{" {
					f.closersNeeded++
				} else {
					f.closersNeeded--
				}
			}
			return
		case "if", "then", "else", "elif", "fi", "while", "until", "do", "done", "!", "time":
			return
		}
	}
	f.commandWord = false
}

// newExpansionFrame returns the bottom frame, which is the default frame of
// brush.
func newExpansionFrame() expansionFrame {
	return expansionFrame{hereState: hereNone{}}
}

// noteUnquotedChar notes that c was read without quotes from the contents of
// the frame, and not from an expansion nested in them. It counts the closing
// characters that the expansion needs: an opening character adds one, and a
// closing character that does not end the expansion takes one away.
func (f *expansionFrame) noteUnquotedChar(c rune) {
	if !f.hasExpansion || f.expansion == expFunctionSubstitution {
		return
	}
	if c == '(' && f.inCasePattern() || c == ')' && f.inCasePattern() {
		// The "(" that can start a pattern of a case, and the ")" that ends
		// one, open and close nothing (see expansionFrame.cases).
		return
	}
	if opening, ok := f.expansion.openingChar(); ok && opening == c {
		f.closersNeeded++
	} else if f.expansion.closingChar() == c {
		// The tokenizer takes a closing character that ends the expansion
		// before it reads it as contents, so that character never gets here.
		f.closersNeeded--
	}
}

// tokenParseState is the state of the token in progress.
type tokenParseState struct {
	startPosition Position
	// tokenSoFar holds the text of the token in progress. pop copies it
	// out, and the next token reuses the array.
	tokenSoFar      []byte
	tokenIsOperator bool
	inEscape        bool
	quoteMode       quoteMode
}

// newTokenParseState returns the state of a token that starts at start.
func newTokenParseState(start Position) *tokenParseState {
	return &tokenParseState{startPosition: start, quoteMode: quoteNone{}}
}

// takeState returns the state of a token that starts at start, from the
// states that nextToken gave back, or a new one. nextToken calls itself
// for a nested expansion, so each call takes a state of its own.
func (t *tokenizer) takeState(start Position) *tokenParseState {
	n := len(t.freeStates)
	if n == 0 {
		return newTokenParseState(start)
	}
	s := t.freeStates[n-1]
	t.freeStates = t.freeStates[:n-1]
	*s = tokenParseState{startPosition: start, quoteMode: quoteNone{}, tokenSoFar: s.tokenSoFar[:0]}
	return s
}

// giveState gives back a state that takeState returned, for the next
// token. Nothing must keep a pointer to it.
func (t *tokenizer) giveState(s *tokenParseState) {
	t.freeStates = append(t.freeStates, s)
}

// pop returns the token in progress, which ends at end, and starts a new
// token at end.
func (s *tokenParseState) pop(end Position) Token {
	loc := Span{Start: s.startPosition, End: end}
	text := string(s.tokenSoFar)
	s.tokenSoFar = s.tokenSoFar[:0]

	var tok Token
	if s.tokenIsOperator {
		tok = OperatorToken{Text: text, Span: loc}
	} else {
		tok = WordToken{Text: text, Span: loc}
	}

	s.tokenIsOperator = false
	s.startPosition = end
	s.inEscape = false
	s.quoteMode = quoteNone{}
	return tok
}

// startedToken returns true if the token in progress holds text.
func (s *tokenParseState) startedToken() bool {
	return len(s.tokenSoFar) != 0
}

// onlyBlanksSoFar returns true if the token in progress holds only blanks.
//
// This occurs only inside a nested expansion, where the tokenizer keeps
// blanks in the token so that it can give back the text of the expansion as
// written. Such blanks are not a word, so a "#" after them still starts a
// comment.
func (s *tokenParseState) onlyBlanksSoFar() bool {
	if !s.startedToken() {
		return false
	}
	for _, c := range string(s.tokenSoFar) {
		if !isBlank(c) {
			return false
		}
	}
	return true
}

// appendChar adds c to the token in progress.
func (s *tokenParseState) appendChar(c rune) {
	s.tokenSoFar = utf8.AppendRune(s.tokenSoFar, c)
}

// appendStr adds str to the token in progress.
func (s *tokenParseState) appendStr(str string) {
	s.tokenSoFar = append(s.tokenSoFar, str...)
}

// unquoted returns true if the next character is not escaped and not in
// quotes.
func (s *tokenParseState) unquoted() bool {
	_, none := s.quoteMode.(quoteNone)
	return !s.inEscape && none
}

// currentToken returns the text of the token in progress.
func (s *tokenParseState) currentToken() string {
	return string(s.tokenSoFar)
}

// endsWith returns true if the token in progress ends with suffix. It does
// not copy the token, which can hold the whole body of a here-document.
func (s *tokenParseState) endsWith(suffix string) bool {
	n := len(s.tokenSoFar)
	return n >= len(suffix) && string(s.tokenSoFar[n-len(suffix):]) == suffix
}

// isSpecificOperator returns true if the token in progress is the operator
// op.
func (s *tokenParseState) isSpecificOperator(op string) bool {
	return s.tokenIsOperator && s.currentToken() == op
}

// inOperator returns true if the token in progress is an operator.
func (s *tokenParseState) inOperator() bool {
	return s.tokenIsOperator
}

// isNewline returns true if the token in progress is a new line.
func (s *tokenParseState) isNewline() bool {
	return s.currentToken() == "\n"
}

// delimitCurrentToken ends the token in progress, for the reason. It returns
// nil when the token goes into the work on here-documents, and the caller
// must read on.
func (s *tokenParseState) delimitCurrentToken(reason tokenEndReason, cross *crossTokenParseState) (*tokenizeResult, error) {
	// An empty token gives no token, except for the body of a here-document.
	if !s.startedToken() && reason != reasonHereDocumentBodyEnd {
		return &tokenizeResult{reason: reason}, nil
	}

	current := cross.frame.hereState
	cross.frame.hereState = hereNone{}
	switch here := current.(type) {
	case hereNextTokenIsHereTag:
		// Do not give the operator as a token yet. The tokenizer must
		// first collect all that it needs for all the here-documents with
		// tags on this line.
		operatorTokenResult := tokenizeResult{
			reason: reason,
			token:  s.pop(cross.cursor),
		}
		cross.frame.hereState = hereCurrentTokenIsHereTag{
			removeTabs:          here.removeTabs,
			operatorTokenResult: operatorTokenResult,
		}
		return nil, nil

	case hereCurrentTokenIsHereTag:
		// A here tag must be a word. An operator in its place (such as a new
		// line, ";" or ")") means that the tag is missing.
		if s.tokenIsOperator {
			return nil, ErrMissingHereTag{Found: s.currentToken()}
		}

		// Inside a nested expansion, where blanks are kept, the blanks
		// between the operator and the tag can be a token of their own,
		// such as the first of the two blanks in "$(cat <<  EOF)". They are
		// not the tag. Skip them and wait for the tag.
		if s.onlyBlanksSoFar() {
			s.pop(cross.cursor)
			cross.frame.hereState = here
			return nil, nil
		}

		cross.frame.hereState = hereNextLineIsHereDoc{}

		// Add the new line to the tag, so that the check against it is
		// simpler. Kept blanks can lead the token, as in "$(cat << EOF)".
		// Strip only those, because all else, even a carriage return, is
		// part of the tag.
		tag := strings.TrimLeft(s.currentToken(), " \t") + "\n"
		tagWasEscapedOrQuoted := strings.ContainsAny(tag, "\\'\"")

		tagTokenResult := tokenizeResult{
			reason: reason,
			token:  s.pop(cross.cursor),
		}

		if len(cross.frame.currentHereTags) >= maxHereDocs {
			return nil, ErrHereDocumentCount{Pos: cross.cursor}
		}
		cross.frame.currentHereTags = append(cross.frame.currentHereTags, hereTag{
			tag:                   tag,
			tagWasEscapedOrQuoted: tagWasEscapedOrQuoted,
			removeTabs:            here.removeTabs,
			position:              cross.cursor,
			tokens:                []tokenizeResult{here.operatorTokenResult, tagTokenResult},
		})
		return nil, nil

	case hereNextLineIsHereDoc:
		if s.isNewline() {
			cross.frame.hereState = hereInHereDocs{}
			for i := range cross.frame.currentHereTags {
				if cross.frame.currentHereTags[i].bodyLine == 0 {
					cross.frame.currentHereTags[i].bodyLine = max(cross.cursor.Line-1, 1)
				}
			}
		} else {
			cross.frame.hereState = hereNextLineIsHereDoc{}
		}

		tags := cross.frame.currentHereTags
		if len(tags) == 0 {
			return nil, ErrMissingHereTagForDocumentBody{}
		}
		last := &tags[len(tags)-1]
		last.pendingTokensAfter = append(last.pendingTokensAfter, tokenizeResult{
			reason: reason,
			token:  s.pop(cross.cursor),
		})
		return nil, nil

	case hereInHereDocs:
		// The current here-document ended.
		completed := cross.frame.currentHereTags[0]
		cross.frame.currentHereTags = cross.frame.currentHereTags[1:]

		// First queue the redirection operator and the start tag.
		cross.queuedTokens = append(cross.queuedTokens, completed.tokens...)

		// Leave a hint that a here-document starts.
		cross.queuedTokens = append(cross.queuedTokens, tokenizeResult{
			reason: reasonHereDocumentBodyStart,
		})

		// Then queue the body that just ended.
		cross.queuedTokens = append(cross.queuedTokens, tokenizeResult{
			reason: reason,
			token:  s.pop(cross.cursor),
		})

		// Then queue the end tag.
		endTag := completed.tag
		if completed.tagWasEscapedOrQuoted {
			endTag = UnquoteHereTag(completed.tag)
		}
		s.appendStr(strings.TrimRight(endTag, "\n"))
		cross.queuedTokens = append(cross.queuedTokens, tokenizeResult{
			reason: reasonHereDocumentEndTag,
			token:  s.pop(cross.cursor),
		})

		// Now queue the tokens between the completed here tag and the next
		// here tag, or the new line after it if it was the last.
		cross.queuedTokens = append(cross.queuedTokens, completed.pendingTokensAfter...)

		if len(cross.frame.currentHereTags) == 0 {
			cross.frame.hereState = hereNone{}
		} else {
			cross.frame.hereState = hereInHereDocs{}
		}
		return nil, nil
	}

	return &tokenizeResult{reason: reason, token: s.pop(cross.cursor)}, nil
}
