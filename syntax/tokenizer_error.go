package syntax

// This file ports src/tokenizer.rs of brush-parser.

import (
	"strconv"
	"strings"
	"unicode"
)

// TokenizerError is an error that the tokenizer found. Each kind of error is
// a type of its own. The message of each one is the message of brush, because
// the shell prints it.
type TokenizerError interface {
	error
	// IsIncomplete returns true if more input can possibly correct the
	// error.
	IsIncomplete() bool
	tokenizerError()
}

// ErrUnterminatedEscapeSequence is the error for a backslash at the end of
// the input.
type ErrUnterminatedEscapeSequence struct{}

// Error returns the message of the error.
func (ErrUnterminatedEscapeSequence) Error() string { return "unterminated escape sequence" }

// IsIncomplete returns true.
func (ErrUnterminatedEscapeSequence) IsIncomplete() bool { return true }
func (ErrUnterminatedEscapeSequence) tokenizerError()    {}

// ErrUnterminatedSingleQuote is the error for a single quote that the input
// does not close.
type ErrUnterminatedSingleQuote struct {
	// Pos is the position of the opening quote.
	Pos Position
}

// Error returns the message of the error.
func (e ErrUnterminatedSingleQuote) Error() string {
	return "unterminated single quote at " + e.Pos.String()
}

// IsIncomplete returns true.
func (ErrUnterminatedSingleQuote) IsIncomplete() bool { return true }
func (ErrUnterminatedSingleQuote) tokenizerError()    {}

// ErrUnterminatedAnsiCQuote is the error for an ANSI C quote ($'...') that
// the input does not close.
type ErrUnterminatedAnsiCQuote struct {
	// Pos is the position of the opening quote.
	Pos Position
}

// Error returns the message of the error.
func (e ErrUnterminatedAnsiCQuote) Error() string {
	return "unterminated ANSI C quote at " + e.Pos.String()
}

// IsIncomplete returns true.
func (ErrUnterminatedAnsiCQuote) IsIncomplete() bool { return true }
func (ErrUnterminatedAnsiCQuote) tokenizerError()    {}

// ErrUnterminatedDoubleQuote is the error for a double quote that the input
// does not close.
type ErrUnterminatedDoubleQuote struct {
	// Pos is the position of the opening quote.
	Pos Position
}

// Error returns the message of the error.
func (e ErrUnterminatedDoubleQuote) Error() string {
	return "unterminated double quote at " + e.Pos.String()
}

// IsIncomplete returns true.
func (ErrUnterminatedDoubleQuote) IsIncomplete() bool { return true }
func (ErrUnterminatedDoubleQuote) tokenizerError()    {}

// ErrUnterminatedBackquote is the error for a backquote that the input does
// not close.
type ErrUnterminatedBackquote struct {
	// Pos is the position of the opening backquote.
	Pos Position
}

// Error returns the message of the error.
func (e ErrUnterminatedBackquote) Error() string {
	return "unterminated backquote near " + e.Pos.String()
}

// IsIncomplete returns true.
func (ErrUnterminatedBackquote) IsIncomplete() bool { return true }
func (ErrUnterminatedBackquote) tokenizerError()    {}

// ErrUnterminatedExtendedGlob is the error for an extended glob pattern
// (extglob) that the input does not close.
type ErrUnterminatedExtendedGlob struct {
	// Pos is the position at the end of the input.
	Pos Position
}

// Error returns the message of the error.
func (e ErrUnterminatedExtendedGlob) Error() string {
	return "unterminated extglob near " + e.Pos.String()
}

// IsIncomplete returns true.
func (ErrUnterminatedExtendedGlob) IsIncomplete() bool { return true }
func (ErrUnterminatedExtendedGlob) tokenizerError()    {}

// ErrUnterminatedSubscript is the error for the subscript of an element of
// an array in an assignment, as in "a[1 + 1]=x", that the input does not
// close. brush has no such error, because it reads no such subscript.
type ErrUnterminatedSubscript struct {
	// Pos is the position at the end of the input.
	Pos Position
}

// Error returns the message of the error.
func (e ErrUnterminatedSubscript) Error() string {
	return "unterminated subscript near " + e.Pos.String()
}

// IsIncomplete returns true.
func (ErrUnterminatedSubscript) IsIncomplete() bool { return true }
func (ErrUnterminatedSubscript) tokenizerError()    {}

// ErrUnterminatedArithmeticCommand is the error for a "((" whose text the
// input ends in, before the ")" that balances its second "(", as in "((x".
// bash reports the ")" that it looks for, on the line of the "((". brush
// has no such error.
type ErrUnterminatedArithmeticCommand struct {
	// Pos is the position of the first "(".
	Pos Position
}

// Error returns the message of the error.
func (e ErrUnterminatedArithmeticCommand) Error() string {
	return "unterminated arithmetic command near " + e.Pos.String()
}

// IsIncomplete returns true.
func (ErrUnterminatedArithmeticCommand) IsIncomplete() bool { return true }
func (ErrUnterminatedArithmeticCommand) tokenizerError()    {}

// maxHereDocs is the most here-documents whose bodies can wait at the end
// of a line, HEREDOC_MAX of bash.
const maxHereDocs = 16

// ErrHereDocumentCount is the error for a here-document past the
// maxHereDocs that wait for their bodies. bash then ends the shell. brush
// has no such error.
type ErrHereDocumentCount struct {
	// Pos is the position after the tag of the here-document.
	Pos Position
}

// Error returns the message of the error.
func (e ErrHereDocumentCount) Error() string {
	return "maximum here-document count exceeded near " + e.Pos.String()
}

// IsIncomplete returns false.
func (ErrHereDocumentCount) IsIncomplete() bool { return false }
func (ErrHereDocumentCount) tokenizerError()    {}

// ErrUnterminatedVariable is the error for a parameter expansion (${...})
// that the input does not close.
type ErrUnterminatedVariable struct {
	// Pos is where the contents of the expansion start, after "${". bash
	// names its line. brush does not keep it.
	Pos Position
}

// Error returns the message of the error.
func (ErrUnterminatedVariable) Error() string { return "unterminated variable expression" }

// IsIncomplete returns true.
func (ErrUnterminatedVariable) IsIncomplete() bool { return true }
func (ErrUnterminatedVariable) tokenizerError()    {}

// ErrUnterminatedFunctionSubstitution is the error for a ${ command; } that
// the input does not close. brush does not have it (W42).
type ErrUnterminatedFunctionSubstitution struct{}

// Error returns the message of the error.
func (ErrUnterminatedFunctionSubstitution) Error() string {
	return "unterminated function substitution"
}

// IsIncomplete returns true.
func (ErrUnterminatedFunctionSubstitution) IsIncomplete() bool { return true }
func (ErrUnterminatedFunctionSubstitution) tokenizerError()    {}

// ErrSubstSyntax is a syntax error in the command of a command
// substitution, which bash finds when it reads the script, and not when the
// command runs. The Reader finds it as bash does. brush does not have it.
type ErrSubstSyntax struct {
	// Near is where the token that bash names starts. It is nil when the
	// command ends too soon, and bash then names the closing character.
	Near *Position
	// Closer is the character that closes the command substitution: ")"
	// for $(command), or "}" for ${ command; }.
	Closer rune
}

// Error returns the message of the error.
func (e ErrSubstSyntax) Error() string {
	if e.Near == nil {
		return "syntax error in command substitution at its end"
	}
	return "syntax error in command substitution near " + e.Near.String()
}

// IsIncomplete returns false.
func (ErrSubstSyntax) IsIncomplete() bool { return false }
func (ErrSubstSyntax) tokenizerError()    {}

// ErrUnterminatedCommandSubstitution is the error for a command substitution
// that the input does not close. The tokenizer of brush does not return it.
type ErrUnterminatedCommandSubstitution struct{}

// Error returns the message of the error.
func (ErrUnterminatedCommandSubstitution) Error() string {
	return "unterminated command substitution"
}

// IsIncomplete returns true.
func (ErrUnterminatedCommandSubstitution) IsIncomplete() bool { return true }
func (ErrUnterminatedCommandSubstitution) tokenizerError()    {}

// ErrUnterminatedExpansion is the error for a command substitution or an
// arithmetic expansion that the input does not close.
type ErrUnterminatedExpansion struct{}

// Error returns the message of the error.
func (ErrUnterminatedExpansion) Error() string { return "unterminated expansion" }

// IsIncomplete returns true.
func (ErrUnterminatedExpansion) IsIncomplete() bool { return true }
func (ErrUnterminatedExpansion) tokenizerError()    {}

// ErrFailedDecoding is the error for input that is not UTF-8.
type ErrFailedDecoding struct{}

// Error returns the message of the error.
func (ErrFailedDecoding) Error() string { return "failed to decode UTF-8 characters" }

// IsIncomplete returns false.
func (ErrFailedDecoding) IsIncomplete() bool { return false }
func (ErrFailedDecoding) tokenizerError()    {}

// ErrMissingHereTagForDocumentBody is the error for the body of a
// here-document that has no tag. It shows a fault in the state of the
// tokenizer, not in the input.
type ErrMissingHereTagForDocumentBody struct{}

// Error returns the message of the error.
func (ErrMissingHereTagForDocumentBody) Error() string {
	return "missing here tag for here document body"
}

// IsIncomplete returns false.
func (ErrMissingHereTagForDocumentBody) IsIncomplete() bool { return false }
func (ErrMissingHereTagForDocumentBody) tokenizerError()    {}

// ErrMissingHereTag is the error for an operator (such as a newline, ";" or
// ")") in the place of the tag after a here-document operator (<< or <<-).
type ErrMissingHereTag struct {
	// Found is the operator that the tokenizer found.
	Found string
}

// Error returns the message of the error.
func (e ErrMissingHereTag) Error() string {
	return "missing here-document tag before " + debugQuote(e.Found)
}

// IsIncomplete returns false.
func (ErrMissingHereTag) IsIncomplete() bool { return false }
func (ErrMissingHereTag) tokenizerError()    {}

// ErrMissingHereTagAtEndOfInput is the error for input that ends after a
// here-document operator (<< or <<-) and before its tag, but not right at the
// operator. An example is input that ends with blanks after the operator.
// Input that ends right at the operator gives no error, and the parser
// reports the end. More input can supply the tag.
type ErrMissingHereTagAtEndOfInput struct{}

// Error returns the message of the error.
func (ErrMissingHereTagAtEndOfInput) Error() string {
	return "missing here-document tag at end of input"
}

// IsIncomplete returns true.
func (ErrMissingHereTagAtEndOfInput) IsIncomplete() bool { return true }
func (ErrMissingHereTagAtEndOfInput) tokenizerError()    {}

// ErrUnterminatedHereDocuments is the error for input that ends before the
// end tag of one or more here-documents.
type ErrUnterminatedHereDocuments struct {
	// Tags holds the tags, each in backquotes, separated by ", ".
	Tags string
	// Positions holds the positions of the tags, separated by ", ".
	Positions string
	// BodyLines holds, for each tag, the line of the new line after which
	// its body starts, or 0 when no body started, separated by ", ". bash
	// names that line in its warning. brush has no such field.
	BodyLines string
}

// Error returns the message of the error.
func (e ErrUnterminatedHereDocuments) Error() string {
	return "unterminated here document; tag(s) " + e.Tags + " declared at " + e.Positions
}

// IsIncomplete returns true.
func (ErrUnterminatedHereDocuments) IsIncomplete() bool { return true }
func (ErrUnterminatedHereDocuments) tokenizerError()    {}

// ErrExpansionNestingTooDeep is the error for expansions in brackets
// ($(...), $((...)), $[...] and ${...}) that nest deeper than
// maxExpansionNesting.
type ErrExpansionNestingTooDeep struct{}

// Error returns the message of the error.
func (ErrExpansionNestingTooDeep) Error() string {
	return "expansions nested too deeply (limit: " + strconv.Itoa(maxExpansionNesting) + ")"
}

// IsIncomplete returns false.
func (ErrExpansionNestingTooDeep) IsIncomplete() bool { return false }
func (ErrExpansionNestingTooDeep) tokenizerError()    {}

// ErrRead is the error for a read of the input that failed.
type ErrRead struct {
	// Err is the error of the read.
	Err error
}

// Error returns the message of the error.
func (ErrRead) Error() string { return "failed to read input" }

// Unwrap returns the error of the read.
func (e ErrRead) Unwrap() error { return e.Err }

// IsIncomplete returns false.
func (ErrRead) IsIncomplete() bool { return false }
func (ErrRead) tokenizerError()    {}

// debugQuote returns s in double quotes, with the escapes that the Debug
// format of Rust writes for a string. It writes every control character as
// \u{hex}. Rust also escapes some characters that are not control
// characters, but the operators that the errors quote hold none of them.
func debugQuote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, c := range s {
		switch {
		case c == '\\':
			b.WriteString(`\\`)
		case c == '"':
			b.WriteString(`\"`)
		case c == '\t':
			b.WriteString(`\t`)
		case c == '\r':
			b.WriteString(`\r`)
		case c == '\n':
			b.WriteString(`\n`)
		case c == 0:
			b.WriteString(`\0`)
		case unicode.IsControl(c):
			b.WriteString(`\u{` + strconv.FormatInt(int64(c), 16) + `}`)
		default:
			b.WriteRune(c)
		}
	}
	b.WriteByte('"')
	return b.String()
}
