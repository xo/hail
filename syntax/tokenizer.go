package syntax

// This file ports src/tokenizer.rs of brush-parser.

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// Token is a token of a shell script: an OperatorToken or a WordToken.
type Token interface {
	// Str returns the text of the token.
	Str() string
	// Location returns the span of the token in the script.
	Location() Span
	token()
}

// OperatorToken is an operator, such as "&&", "<<" or a new line.
type OperatorToken struct {
	// Text is the text of the operator.
	Text string
	// Span is the span of the operator in the script.
	Span Span
}

// Str returns the text of the operator.
func (t OperatorToken) Str() string { return t.Text }

// Location returns the span of the operator in the script.
func (t OperatorToken) Location() Span { return t.Span }

func (OperatorToken) token() {}

// WordToken is a word. Its text keeps the quotes and the expansions of the
// script.
type WordToken struct {
	// Text is the text of the word.
	Text string
	// Span is the span of the word in the script.
	Span Span
}

// Str returns the text of the word.
func (t WordToken) Str() string { return t.Text }

// Location returns the span of the word in the script.
func (t WordToken) Location() Span { return t.Span }

func (WordToken) token() {}

// TokenizerOptions holds the options of the tokenizer.
type TokenizerOptions struct {
	// EnableExtendedGlobbing enables the extended glob patterns (extglob).
	EnableExtendedGlobbing bool
	// PosixMode enables the POSIX mode.
	PosixMode bool
	// ShMode enables the emulation of sh.
	ShMode bool
	// Big5 reads the characters of Big5, as bash does in a Big5 locale,
	// and not of UTF-8. The trail byte of a character of Big5 is never
	// special. brush has no such option.
	Big5 bool
}

// DefaultTokenizerOptions returns the options that brush uses when the caller
// gives none: extended glob patterns on, and the POSIX mode and the sh mode
// off.
func DefaultTokenizerOptions() TokenizerOptions {
	return TokenizerOptions{
		EnableExtendedGlobbing: true,
		PosixMode:              false,
		ShMode:                 false,
	}
}

// tokenEndReason is the reason that a token ended.
type tokenEndReason int

// The reasons that a token ends.
const (
	// reasonEndOfInput is the end of the input.
	reasonEndOfInput tokenEndReason = iota
	// reasonUnescapedNewLine is a new line that is not escaped.
	reasonUnescapedNewLine
	// reasonExpansionClosingChar is the closing character of the nested
	// expansion that the tokenizer reads. The character is the next one, and
	// is not consumed. A result with this reason never holds a token, so
	// that the work on here-documents cannot hold one back.
	reasonExpansionClosingChar
	// reasonNonNewLineBlank is a blank that is not a new line.
	reasonNonNewLineBlank
	// reasonHereDocumentBodyStart is the start of the body of a
	// here-document.
	reasonHereDocumentBodyStart
	// reasonHereDocumentBodyEnd is the end of the body of a here-document.
	reasonHereDocumentBodyEnd
	// reasonHereDocumentEndTag is the end tag of a here-document.
	reasonHereDocumentEndTag
	// reasonOperatorStart is the start of an operator.
	reasonOperatorStart
	// reasonOperatorEnd is the end of an operator.
	reasonOperatorEnd
	// reasonOther is any other reason.
	reasonOther
)

// String returns the name of the reason in brush.
func (r tokenEndReason) String() string {
	switch r {
	case reasonEndOfInput:
		return "EndOfInput"
	case reasonUnescapedNewLine:
		return "UnescapedNewLine"
	case reasonExpansionClosingChar:
		return "ExpansionClosingChar"
	case reasonNonNewLineBlank:
		return "NonNewLineBlank"
	case reasonHereDocumentBodyStart:
		return "HereDocumentBodyStart"
	case reasonHereDocumentBodyEnd:
		return "HereDocumentBodyEnd"
	case reasonHereDocumentEndTag:
		return "HereDocumentEndTag"
	case reasonOperatorStart:
		return "OperatorStart"
	case reasonOperatorEnd:
		return "OperatorEnd"
	case reasonOther:
		return "Other"
	}
	return "tokenEndReason(" + strconv.Itoa(int(r)) + ")"
}

// tokenizeResult is the result of one call of nextToken.
type tokenizeResult struct {
	// reason is the reason that the token ended.
	reason tokenEndReason
	// token is the token that the call read, or nil.
	token Token
}

// maxExpansionNesting is the maximum depth of nested expansions (see
// nestedExpansion) that the tokenizer reads, so that input with deep nesting
// cannot overflow the stack. Real scripts rarely nest more than a few levels.
// Of about 2,900 scripts that brush surveyed, which include bash-completion
// and ble.sh, none nested more than 4.
//
// The limit holds for the recursion of the tokenizer only. Words keep their
// nesting, so later passes over them, such as their expansion, recurse as
// deeply.
const maxExpansionNesting = 32

// TokenizeStr breaks the shell script input into tokens, with the default
// options. The error is a TokenizerError.
func TokenizeStr(input string) ([]Token, error) {
	return TokenizeStrWithOptions(input, DefaultTokenizerOptions())
}

// TokenizeStrWithOptions breaks the shell script input into tokens, with the
// options. The error is a TokenizerError.
//
// brush keeps the last 64 results of this function in a cache. The port does
// not, so this function and UncachedTokenizeStr do the same thing.
func TokenizeStrWithOptions(input string, options TokenizerOptions) ([]Token, error) {
	return UncachedTokenizeStr(input, options)
}

// UncachedTokenizeStr breaks the shell script input into tokens, with the
// options, and keeps no cache. The error is a TokenizerError.
func UncachedTokenizeStr(input string, options TokenizerOptions) ([]Token, error) {
	t := newTokenizer(strings.NewReader(input), options)
	var tokens []Token
	for {
		result, err := t.nextToken()
		if err != nil {
			return nil, err
		}
		switch {
		case result.token != nil:
			tokens = append(tokens, result.token)
		case result.reason == reasonEndOfInput:
			return tokens, nil
		}
	}
}

// commandSubstitutionBody returns the text of a command from input, the text
// after the "$(" that opens a command substitution. The text ends before the
// ")" that closes the substitution. The function tokenizes the command to
// find that ")", so it skips quotes, nested expansions and the bodies of
// here-documents as the tokenizer does for a full script.
//
// The function returns an error if it cannot find the closing ")". This
// occurs when the input ends first (ErrUnterminatedExpansion), or when the
// tokenizer finds an error first, such as a quote or a here-document that
// the input does not close. The function does not check the syntax of the
// command. The parser parses the command when the shell runs it.
func commandSubstitutionBody(input string, options TokenizerOptions) (string, error) {
	return expansionBody(input, options, expCommandSubstitution)
}

// legacyArithmeticExpansionBody returns the arithmetic expression from input,
// the text after "$[", up to its closing "]". The tokenizer counts nested
// brackets without recursion, and skips brackets in quotes and in nested
// expansions. The shell checks the syntax of the expression when it
// evaluates it.
func legacyArithmeticExpansionBody(input string, options TokenizerOptions) (string, error) {
	return expansionBody(input, options, expLegacyArithmeticExpansion)
}

// expansionBody returns the text of input before the closing character of
// the expansion.
func expansionBody(input string, options TokenizerOptions, expansion nestedExpansion) (string, error) {
	t := newTokenizer(strings.NewReader(input), options)
	t.readBodiesLeftPending = false

	// Consume the tokens through the closing character of the expansion. The
	// text that state collects is not needed. It is a normalized form, not a
	// slice of input.
	state := newTokenParseState(t.crossState.cursor)
	if err := t.consumeNestedExpansion(state, expansion); err != nil {
		return "", err
	}

	// The cursor is after the closing character, which is a single byte.
	// brush slices input with a check, so that a cursor that does not agree
	// with input gives an error and not a panic.
	bodyLen := max(t.crossState.cursor.Offset-1, 0)
	if bodyLen > len(input) || (bodyLen < len(input) && !utf8.RuneStart(input[bodyLen])) {
		return "", expansion.unterminatedError(t.crossState.cursor)
	}
	return input[:bodyLen], nil
}

// UnquoteStr returns s with its quotes removed, as the quote removal of the
// shell does.
//
// It removes the quote characters that open or close a quote, and each
// backslash that escapes the character after it. As in the shell, a
// backslash in single quotes is literal. In double quotes, a backslash
// escapes only "$", "`", "\"", "\\" and a new line. The function keeps an
// escaped new line, which the line continuation of the shell removes. It
// expands nothing, and it does not treat $'...' and $"..." in a special way.
func UnquoteStr(s string) string {
	var result strings.Builder
	result.Grow(len(s))
	// quote is the quote (' or ") that the next character is in, or 0. Every
	// character that the function treats in a special way is one byte, so it
	// reads s byte by byte, and copies the other bytes as they are.
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\\' && quote == 0:
			if i+1 < len(s) {
				i++
				result.WriteByte(s[i])
			}
		case c == '\\' && quote == '"':
			if i+1 >= len(s) || strings.IndexByte("$`\"\\\n", s[i+1]) < 0 {
				result.WriteByte(c)
			}
			if i+1 < len(s) {
				i++
				result.WriteByte(s[i])
			}
		case quote != 0 && c == quote:
			quote = 0
		case (c == '\'' || c == '"') && quote == 0:
			quote = c
		default:
			result.WriteByte(c)
		}
	}
	return result.String()
}

// UnquoteHereTag returns the end tag of a here-document whose tag is
// quoted, which is the line that ends its body. It removes the quotes as UnquoteStr does, and also reads $'...'
// and $"..." as bash 5.3 does. The text of $'...' is the text between the
// quotes with its escapes expanded, as ANSIC gives it. $"..." is "..."
// without the "$". So the tag $'EOF' ends at the line EOF.
//
// brush reads the tag with UnquoteStr alone, so the tag $'EOF' ends only at
// the line $EOF. The port departs from brush here (W29).
func UnquoteHereTag(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		switch {
		case s[i] == '\\':
			if i+1 < len(s) {
				b.WriteByte(s[i+1])
			}
			i += 2
		case s[i] == '$' && i+1 < len(s) && s[i+1] == '\'':
			// The ANSI-C quote ends at the first ' that no backslash
			// escapes.
			j := i + 2
			for j < len(s) && s[j] != '\'' {
				if s[j] == '\\' {
					j++
				}
				j++
			}
			b.WriteString(ANSIC(s[i+2 : min(j, len(s))]))
			i = j + 1
		case s[i] == '$' && i+1 < len(s) && s[i+1] == '"':
			i++
		case s[i] == '\'' || s[i] == '"':
			// Find the closing quote, and remove the quotes as UnquoteStr
			// does.
			j := i + 1
			for j < len(s) && s[j] != s[i] {
				if s[i] == '"' && s[j] == '\\' {
					j++
				}
				j++
			}
			j = min(j+1, len(s))
			b.WriteString(UnquoteStr(s[i:j]))
			i = j
		default:
			b.WriteByte(s[i])
			i++
		}
	}
	return b.String()
}

// isBlank returns true if c is a space or a tab.
func isBlank(c rune) bool {
	return c == ' ' || c == '\t'
}

// isQuotingChar returns true if c is a backslash, a single quote or a double
// quote.
func isQuotingChar(c rune) bool {
	return c == '\\' || c == '\'' || c == '"'
}
