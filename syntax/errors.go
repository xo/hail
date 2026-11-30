package syntax

// This file ports src/error.rs of brush-parser.
//
// BindingParseError belongs to the line editor and is not ported here. The
// part of the crate miette that prints an error with the text around it is
// not ported either.

import (
	"strconv"
	"strings"
)

// ParseErrorLocation is where a parser of the PEG grammars failed, and what
// it expected to find there. It ports the type of brush-parser that wraps
// the error of the crate peg, ParseError<LineCol>.
type ParseErrorLocation struct {
	// Position is the farthest position where a rule of the grammar failed.
	// Offset counts bytes. Line and Column start from 1, and Column counts
	// characters.
	Position Position
	// Expected holds the text of each thing that the grammar expected at the
	// position, sorted, with no duplicates. Each item is written as the
	// grammar of brush writes it, such as "\"}\"" for a literal or "EOF" for
	// the end of the input.
	Expected []string
}

// Error returns the text that the crate peg prints for the error, such as
// "error at 1:4: expected one of \"(\", EOF".
func (e ParseErrorLocation) Error() string {
	return pegErrorText(strconv.Itoa(e.Position.Line)+":"+strconv.Itoa(e.Position.Column), e.Expected)
}

// pegErrorText returns the text that the crate peg prints for an error at
// the location loc, where the grammar expected one of the items of expected.
// The items are sorted, with no duplicates.
func pegErrorText(loc string, expected []string) string {
	var b strings.Builder
	b.WriteString("error at ")
	b.WriteString(loc)
	b.WriteString(": expected ")
	switch len(expected) {
	case 0:
		b.WriteString("<unreported>")
	case 1:
		b.WriteString(expected[0])
	default:
		b.WriteString("one of ")
		b.WriteString(strings.Join(expected, ", "))
	}
	return b.String()
}

// WordParseError is an error of the parser of words. Each kind of error is a
// type of its own: ErrParseArithmeticExpression, ErrParsePattern,
// ErrParsePrompt, ErrParseParameter, ErrParseBraceExpansion and
// ErrParseWord.
//
// The text of an error does not hold its location, as in brush. The field
// Location of each type holds it.
type WordParseError interface {
	error
	wordParseError()
}

// ErrParseArithmeticExpression is the error of an arithmetic expression that
// does not parse.
type ErrParseArithmeticExpression struct {
	// Location is where the parse failed.
	Location ParseErrorLocation
}

// Error returns the text of the error.
func (ErrParseArithmeticExpression) Error() string {
	return "failed to parse arithmetic expression"
}

func (ErrParseArithmeticExpression) wordParseError() {}

// ErrParsePattern is the error of a shell pattern that does not parse.
type ErrParsePattern struct {
	// Location is where the parse failed.
	Location ParseErrorLocation
}

// Error returns the text of the error.
func (ErrParsePattern) Error() string { return "failed to parse pattern" }

func (ErrParsePattern) wordParseError() {}

// ErrParsePrompt is the error of a prompt string that does not parse.
type ErrParsePrompt struct {
	// Location is where the parse failed.
	Location ParseErrorLocation
}

// Error returns the text of the error.
func (ErrParsePrompt) Error() string { return "failed to parse prompt string" }

func (ErrParsePrompt) wordParseError() {}

// ErrParseParameter is the error of a parameter that does not parse.
type ErrParseParameter struct {
	// Text is the text that did not parse.
	Text string
	// Location is where the parse failed.
	Location ParseErrorLocation
}

// Error returns the text of the error, which quotes the parameter.
func (e ErrParseParameter) Error() string {
	return "failed to parse parameter '" + e.Text + "'"
}

func (ErrParseParameter) wordParseError() {}

// ErrParseBraceExpansion is the error of a word that does not parse for
// brace expansion.
type ErrParseBraceExpansion struct {
	// Text is the word that did not parse.
	Text string
	// Location is where the parse failed.
	Location ParseErrorLocation
}

// Error returns the text of the error, which quotes the word.
func (e ErrParseBraceExpansion) Error() string {
	return "failed to parse for brace expansion: '" + e.Text + "'"
}

func (ErrParseBraceExpansion) wordParseError() {}

// ErrParseWord is the error of a word that does not parse.
type ErrParseWord struct {
	// Text is the word that did not parse.
	Text string
	// Location is where the parse failed.
	Location ParseErrorLocation
}

// Error returns the text of the error, which quotes the word.
func (e ErrParseWord) Error() string {
	return "failed to parse word '" + e.Text + "'"
}

func (ErrParseWord) wordParseError() {}

// ParseError is an error of the parser of programs. Each kind of error is a
// type of its own: ErrParsingNear, ErrParsingAtEndOfInput and ErrTokenizing.
type ParseError interface {
	error
	parseError()
}

// ErrParsingNear is a syntax error near a token.
type ErrParsingNear struct {
	// Position is the start of the token where the parser failed.
	Position Position
}

// Error returns the text of the error, with the line and the column of the
// token.
func (e ErrParsingNear) Error() string {
	return "syntax error at line " + strconv.Itoa(e.Position.Line) + " col " + strconv.Itoa(e.Position.Column)
}

func (ErrParsingNear) parseError() {}

// ErrParsingInArray is a syntax error in the value of an assignment of an
// array, such as the "&" of a=(x & y). brush-parser reports it as an
// ErrParsingNear, and the port departs from it here. bash reports it as it
// reads the value, and then drops the rest of the line and goes on with the
// next line, with the status 1. Reader goes on in the same way after it.
type ErrParsingInArray struct {
	// Near is the error at the token that cannot be in the value.
	Near ErrParsingNear
}

// Error returns the text of the error near the token.
func (e ErrParsingInArray) Error() string { return e.Near.Error() }

// Unwrap returns the error near the token.
func (e ErrParsingInArray) Unwrap() error { return e.Near }

func (ErrParsingInArray) parseError() {}

// ErrArithForExpressions is a syntax error in the header of an arithmetic
// for loop that does not hold three expressions, as in for ((i=0; i<3)).
// brush-parser reports it as an ErrParsingNear, and the port departs from
// it here. bash reports how many expressions it found, and the header.
type ErrArithForExpressions struct {
	// Count is the number of expressions, which is not 3.
	Count int
	// Text is the text between "((" and "))".
	Text string
	// Position is the start of the word for.
	Position Position
	// Brush is the error that brush-parser gives for the same input.
	Brush ParseError
}

// Error returns the text of the error that brush-parser gives, so that the
// errors of the two parsers read the same. Message returns the message of
// bash.
func (e ErrArithForExpressions) Error() string {
	if e.Brush != nil {
		return e.Brush.Error()
	}
	return e.Message()
}

// Message returns the message of bash.
func (e ErrArithForExpressions) Message() string {
	if e.Count < 3 {
		return "syntax error: arithmetic expression required"
	}
	return "syntax error: `;' unexpected"
}

func (ErrArithForExpressions) parseError() {}

// ErrParsingAtEndOfInput is a syntax error at the end of the input. The
// input stops before the end of a command, so more input can complete it.
type ErrParsingAtEndOfInput struct {
	// Array is the position of the "(" of the value of an assignment of an
	// array that the input does not close, as in a=(1 2, or nil. bash reads
	// the value as it reads the word, and reports the ")" that it looks
	// for. brush has no such field.
	Array *Position
	// Opener is the innermost compound command that the input does not
	// close, such as an if or a "{", when the shell knows it, or nil. bash
	// names it. brush has no such field.
	Opener *Opener
}

// Opener is the word that opens a compound command, such as if or "{", and
// its line.
type Opener struct {
	Word string
	Line int
}

// Error returns the text of the error.
func (ErrParsingAtEndOfInput) Error() string { return "syntax error at end of input" }

func (ErrParsingAtEndOfInput) parseError() {}

// ErrTokenizing is an error of the tokenizer, found while the parser read
// the input.
type ErrTokenizing struct {
	// Inner is the error of the tokenizer.
	Inner TokenizerError
	// Position is the position of the tokenizer when it failed. It is nil
	// when the position is not known.
	Position *Position
}

// Error returns the text of the inner error, and the position, such as
// "unterminated expansion (detected near line 2 col 4)".
func (e ErrTokenizing) Error() string {
	near := "<unknown position>"
	if e.Position != nil {
		near = "line " + strconv.Itoa(e.Position.Line) + " col " + strconv.Itoa(e.Position.Column)
	}
	return e.Inner.Error() + " (detected near " + near + ")"
}

// Unwrap returns the error of the tokenizer.
func (e ErrTokenizing) Unwrap() error { return e.Inner }

func (ErrTokenizing) parseError() {}

// TestCommandParseError is an error of the parser of the arguments of the
// command test, which is not the extended test of [[ ]]. It ports the type of
// brush-parser that wraps the error of the crate peg, ParseError<usize>.
type TestCommandParseError struct {
	// Index is the index of the farthest argument where a rule of the
	// grammar failed. It is the number of arguments when the parser failed
	// after the last one.
	Index int
	// Expected holds the text of each thing that the grammar expected at the
	// index, sorted, with no duplicates, such as "[\"-a\"]" or "EOF".
	Expected []string
}

// Error returns the text that the crate peg prints for the error, such as
// "error at 2: expected [\")\"]".
func (e TestCommandParseError) Error() string {
	return pegErrorText(strconv.Itoa(e.Index), e.Expected)
}

// convertPegParseError returns the error of the parser for a failure at the
// token index pos. A failure at a token is near the start of the token. A
// failure after the last token is at the end of the input.
func convertPegParseError(pos int, tokens []Token) ParseError {
	if pos < len(tokens) {
		return ErrParsingNear{Position: tokens[pos].Location().Start}
	}
	return ErrParsingAtEndOfInput{}
}
