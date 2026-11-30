package syntax

// This file ports src/word.rs of brush-parser.
//
// It holds the pieces of a word, the tilde expressions, the brace
// expressions and the functions that parse a word. The types of a parameter
// expansion are in word_param.go, and the grammar is in word_grammar.go and
// word_grammar_param.go.
//
// brush keeps the last 64 results of parse in a cache. The port does not.

import (
	"errors"
	"strconv"
	"strings"
)

// WordPieceWithSource is a piece of a word, and where it is in the text that
// was parsed.
type WordPieceWithSource struct {
	// Piece is the piece.
	Piece WordPiece
	// StartIndex is the offset in bytes of the start of the piece.
	StartIndex int
	// EndIndex is the offset in bytes of the end of the piece. The piece does
	// not include the byte at this offset.
	EndIndex int
}

// WordPiece is a piece of a word. Each kind of piece is a type of its own,
// whose name starts with WordPiece.
type WordPiece interface {
	wordPiece()
}

// WordPieceText is text with no quotes and no escapes.
type WordPieceText struct {
	// Text is the text.
	Text string
}

// WordPieceSingleQuotedText is text in single quotes. Text does not include
// the quotes.
type WordPieceSingleQuotedText struct {
	// Text is the text between the quotes.
	Text string
}

// WordPieceAnsiCQuotedText is text in ANSI-C quotes, as in $'a\tb'. Text
// does not include the quotes, and its escapes are not expanded.
type WordPieceAnsiCQuotedText struct {
	// Text is the text between the quotes.
	Text string
}

// WordPieceDoubleQuotedSequence is the sequence of pieces in a pair of
// double quotes.
type WordPieceDoubleQuotedSequence struct {
	// Pieces holds the pieces between the quotes.
	Pieces []WordPieceWithSource
}

// WordPieceGettextDoubleQuotedSequence is the sequence of pieces in a pair
// of double quotes that starts with a dollar sign, as in $"text". The shell
// can translate the text.
type WordPieceGettextDoubleQuotedSequence struct {
	// Pieces holds the pieces between the quotes.
	Pieces []WordPieceWithSource
}

// WordPieceTildeExpansion is a tilde expansion, such as ~ or ~user.
type WordPieceTildeExpansion struct {
	// Expr is the tilde expression.
	Expr TildeExpr
}

// WordPieceParameterExpansion is a parameter expansion, such as $x or
// ${x:-y}.
type WordPieceParameterExpansion struct {
	// Expr is the parameter expression.
	Expr ParameterExpr
}

// WordPieceCommandSubstitution is a command substitution, $(command).
type WordPieceCommandSubstitution struct {
	// Command is the text of the command.
	Command string
}

// WordPieceBackquotedCommandSubstitution is a command substitution in
// backquotes, `command`.
type WordPieceBackquotedCommandSubstitution struct {
	// Command is the text of the command. A backslash before "$", "`" or
	// "\" is removed.
	Command string
}

// WordPieceFunctionSubstitution is the command substitution of bash 5.3
// that runs its command in the shell itself: ${ command; }, which expands
// to the output of the command, or ${| command; }, which expands to the
// value of REPLY after it. brush-parser has no such piece, and the port
// departs from it here (W42).
type WordPieceFunctionSubstitution struct {
	// Command is the text of the command, without "${", the "|" of
	// ${| command; } and the "}" that ends it.
	Command string
	// Value is true for ${| command; }.
	Value bool
}

// WordPieceEscapeSequence is a backslash and the character that it escapes.
type WordPieceEscapeSequence struct {
	// Text is the backslash and the character.
	Text string
}

// WordPieceArithmeticExpression is an arithmetic expansion, $((expr)) or
// $[expr].
type WordPieceArithmeticExpression struct {
	// Expr is the expression.
	Expr UnexpandedArithmeticExpr
}

// WordPieceBadSubstitution is a ${...} that bash cannot read, such as
// ${x!} or ${a b}. Text is all of it, from "${" to the "}" that closes it.
// bash reports a bad substitution when it expands such a word, and not
// when it reads it. brush-parser has no such piece. It reads the text as
// text, and the port departs from it here (W29).
type WordPieceBadSubstitution struct {
	// Text is the text of the expansion, with "${" and "}".
	Text string
}

// WordPieceProcessSubstitution is a process substitution inside a word,
// such as the <(command) of x=<(command) or of a<(command)b. bash reads it
// as part of the word, and expands it to the name of a file, such as
// /dev/fd/63. A process substitution that is a whole word is a
// [CommandPrefixOrSuffixItemProcessSubstitution], as in brush. brush-parser
// has no such piece. It splits the word there, and the port departs from it
// here.
type WordPieceProcessSubstitution struct {
	// Kind is the direction: <(command) or >(command).
	Kind ProcessSubstitutionKind
	// Command is the text of the command, without "<(" and ")".
	Command string
}

func (*WordPieceText) wordPiece()                          {}
func (*WordPieceProcessSubstitution) wordPiece()           {}
func (*WordPieceSingleQuotedText) wordPiece()              {}
func (*WordPieceAnsiCQuotedText) wordPiece()               {}
func (*WordPieceDoubleQuotedSequence) wordPiece()          {}
func (*WordPieceGettextDoubleQuotedSequence) wordPiece()   {}
func (*WordPieceTildeExpansion) wordPiece()                {}
func (*WordPieceParameterExpansion) wordPiece()            {}
func (*WordPieceCommandSubstitution) wordPiece()           {}
func (*WordPieceBackquotedCommandSubstitution) wordPiece() {}
func (*WordPieceFunctionSubstitution) wordPiece()          {}
func (*WordPieceEscapeSequence) wordPiece()                {}
func (*WordPieceArithmeticExpression) wordPiece()          {}
func (*WordPieceBadSubstitution) wordPiece()               {}

// TildeExpr is a tilde expression, such as ~ or ~user. Each kind of
// expression is a type of its own, whose name starts with TildeExpr.
type TildeExpr interface {
	tildeExpr()
}

// TildeExprHome is ~, the home directory of the user.
type TildeExprHome struct{}

// TildeExprUserHome is ~user, the home directory of the user named User.
type TildeExprUserHome struct {
	// User is the name of the user.
	User string
}

// TildeExprWorkingDir is ~+, the working directory.
type TildeExprWorkingDir struct{}

// TildeExprOldWorkingDir is ~-, the previous working directory.
type TildeExprOldWorkingDir struct{}

// TildeExprNthDirFromTopOfDirStack is ~+N or ~N, the directory N of the
// directory stack, counted from the top. The top of the stack holds the
// working directory.
type TildeExprNthDirFromTopOfDirStack struct {
	// N is the index in the directory stack. 0 is the top of the stack.
	N int
	// PlusUsed tells whether the expression has the "+".
	PlusUsed bool
}

// TildeExprNthDirFromBottomOfDirStack is ~-N, the directory N of the
// directory stack, counted from the bottom.
type TildeExprNthDirFromBottomOfDirStack struct {
	// N is the index in the directory stack. 0 is the bottom of the stack.
	N int
}

func (*TildeExprHome) tildeExpr()                       {}
func (*TildeExprUserHome) tildeExpr()                   {}
func (*TildeExprWorkingDir) tildeExpr()                 {}
func (*TildeExprOldWorkingDir) tildeExpr()              {}
func (*TildeExprNthDirFromTopOfDirStack) tildeExpr()    {}
func (*TildeExprNthDirFromBottomOfDirStack) tildeExpr() {}

// BraceExpressionOrText is a part of a word for brace expansion: a brace
// expression, or other text. The types are BraceExpressionOrTextExpr and
// BraceExpressionOrTextText.
type BraceExpressionOrText interface {
	braceExpressionOrText()
}

// BraceExpressionOrTextExpr is a brace expression.
type BraceExpressionOrTextExpr struct {
	// Expr is the brace expression.
	Expr BraceExpression
}

// BraceExpressionOrTextText is text that is not a brace expression.
type BraceExpressionOrTextText struct {
	// Text is the text.
	Text string
}

func (*BraceExpressionOrTextExpr) braceExpressionOrText() {}
func (*BraceExpressionOrTextText) braceExpressionOrText() {}

// BraceExpression is a brace expression, such as {a,b} or {1..3}. It holds
// the members of the expression.
type BraceExpression = []BraceExpressionMember

// BraceExpressionMember is a member of a brace expression. The types are
// BraceExpressionMemberNumberSequence, BraceExpressionMemberCharSequence and
// BraceExpressionMemberChild.
type BraceExpressionMember interface {
	braceExpressionMember()
}

// BraceExpressionMemberNumberSequence is a sequence of numbers, such as
// {1..9..2}. It includes the two ends.
type BraceExpressionMemberNumberSequence struct {
	// Start is the first number.
	Start int64
	// End is the last number.
	End int64
	// Increment is the step from one number to the next.
	Increment int64
	// ZeroPaddedWidth is the width to pad each number to with zeros. It is
	// set when one of the two ends starts with a zero. It is nil when the
	// numbers are not padded.
	ZeroPaddedWidth *int
}

// BraceExpressionMemberCharSequence is a sequence of characters, such as
// {a..e}. It includes the two ends.
type BraceExpressionMemberCharSequence struct {
	// Start is the first character.
	Start rune
	// End is the last character.
	End rune
	// Increment is the step from one character to the next.
	Increment int64
}

// BraceExpressionMemberChild is a member of a list, such as the a of
// {a,b}. It can hold text and nested brace expressions.
type BraceExpressionMemberChild struct {
	// Children holds the text and the expressions of the member.
	Children []BraceExpressionOrText
}

func (*BraceExpressionMemberNumberSequence) braceExpressionMember() {}
func (*BraceExpressionMemberCharSequence) braceExpressionMember()   {}
func (*BraceExpressionMemberChild) braceExpressionMember()          {}

// ParseWord parses a word into its pieces. The error is an ErrParseWord.
func ParseWord(word string, options ParserOptions) ([]WordPieceWithSource, error) {
	pieces, loc := runWordRule(word, options, (*wordParser).unexpandedWord)
	if loc != nil {
		return nil, ErrParseWord{Text: word, Location: *loc}
	}
	return pieces, nil
}

// ParseHeredoc parses the body of a here-document. A double quote and a
// single quote are text in it. It is ParseDoubleQuotedText with the kind
// DoubleQuotedTextHereDoc. The error is an ErrParseWord.
func ParseHeredoc(word string, options ParserOptions) ([]WordPieceWithSource, error) {
	return ParseDoubleQuotedText(word, DoubleQuotedTextHereDoc, options)
}

// CommandSubstitutionCloses reports whether text, the text after the "$("
// of a command substitution, holds the ")" that closes it. It finds the
// ")" as the parser of a word finds it, and does not check the syntax of
// the command.
func CommandSubstitutionCloses(text string, options ParserOptions) bool {
	_, err := commandSubstitutionBody(text, options.TokenizerOptions())
	return err == nil
}

// DoubleQuotedTextKind is a kind of text that is read as if it were in
// double quotes, but that has no quotes around it. See
// ParseDoubleQuotedText.
//
// In each kind, only "$", "`" and "\" are special, and "'" is text. The
// kinds differ in what else a backslash escapes, in whether a '"' is text,
// and in whether $'...' and $"..." are quotes.
type DoubleQuotedTextKind int

// The kinds of double-quoted text.
const (
	// DoubleQuotedTextHereDoc is the body of a here-document. A backslash
	// escapes only "$", "`" and "\". A '"', $'...' and $"..." are text.
	DoubleQuotedTextHereDoc DoubleQuotedTextKind = iota
	// DoubleQuotedTextPrompt is a prompt string, such as PS1. It is read as
	// the body of a here-document, but \" stands for '"', and a backslash
	// before a new line removes both.
	DoubleQuotedTextPrompt
	// DoubleQuotedTextWordInHereDocOrPrompt is the word of a parameter
	// expansion, such as the word of ${param:-word}, in the body of a
	// here-document or in a prompt. It is read as a prompt, but its own '"'
	// characters are removed, \} stands for "}", and between a pair of its
	// quotes a backslash escapes any character.
	DoubleQuotedTextWordInHereDocOrPrompt
	// DoubleQuotedTextWordInDoubleQuotes is the word of such a parameter
	// expansion in double quotes, as in "${param:-word}". It is read as
	// DoubleQuotedTextWordInHereDocOrPrompt, but outside the quotes of the
	// word, $'...' is text in ANSI-C quotes and $"..." is a double-quoted
	// string to translate.
	DoubleQuotedTextWordInDoubleQuotes
)

// String returns the name of the kind in brush.
func (k DoubleQuotedTextKind) String() string {
	switch k {
	case DoubleQuotedTextHereDoc:
		return "HereDoc"
	case DoubleQuotedTextPrompt:
		return "Prompt"
	case DoubleQuotedTextWordInHereDocOrPrompt:
		return "WordInHereDocOrPrompt"
	case DoubleQuotedTextWordInDoubleQuotes:
		return "WordInDoubleQuotes"
	}
	return "DoubleQuotedTextKind(" + strconv.Itoa(int(k)) + ")"
}

// doubleQuotedTextRules holds the rules that the grammar applies to a kind
// of double-quoted text. See DoubleQuotedTextKind.
type doubleQuotedTextRules struct {
	// escapedQuotes tells whether \" stands for '"'.
	escapedQuotes bool
	// lineContinuations tells whether a backslash before a new line removes
	// both.
	lineContinuations bool
	// quotesRemoved tells whether a '"' that is not escaped is removed and
	// is not text, whether \} stands for "}", and whether a backslash
	// between a pair of quotes escapes any character.
	quotesRemoved bool
	// dollarQuotes tells whether, outside a pair of quotes, $'...' is text in
	// ANSI-C quotes and $"..." is a double-quoted string to translate.
	dollarQuotes bool
}

// rules returns the rules of the kind. A kind that is not known has the
// rules of DoubleQuotedTextHereDoc.
func (k DoubleQuotedTextKind) rules() doubleQuotedTextRules {
	switch k {
	case DoubleQuotedTextPrompt:
		return doubleQuotedTextRules{escapedQuotes: true, lineContinuations: true}
	case DoubleQuotedTextWordInHereDocOrPrompt:
		return doubleQuotedTextRules{escapedQuotes: true, lineContinuations: true, quotesRemoved: true}
	case DoubleQuotedTextWordInDoubleQuotes:
		return doubleQuotedTextRules{escapedQuotes: true, lineContinuations: true, quotesRemoved: true, dollarQuotes: true}
	}
	return doubleQuotedTextRules{}
}

// ParseDoubleQuotedText parses text that is read as if it were in double
// quotes, but that does not include the quotes. The text is the body of a
// here-document, a prompt, or the word of a parameter expansion in one of
// these or in double quotes. The kind tells how the backslashes and the
// quotes of the text are read.
//
// The pieces are of the kinds that ParseWord finds between a pair of double
// quotes. The error is an ErrParseWord.
func ParseDoubleQuotedText(text string, kind DoubleQuotedTextKind, options ParserOptions) ([]WordPieceWithSource, error) {
	rules := kind.rules()
	pieces, loc := runWordRule(text, options, func(p *wordParser, pos int) ([]WordPieceWithSource, int, bool) {
		p.text, p.textKind = true, kind
		return p.unexpandedDoubleQuotedText(pos, rules)
	})
	if loc != nil {
		return nil, ErrParseWord{Text: text, Location: *loc}
	}
	return pieces, nil
}

// Quote returns text with a backslash before each character that is special
// in text of the kind. ParseDoubleQuotedText reads the result, as text of
// the kind, as the text given.
func (k DoubleQuotedTextKind) Quote(text string) string {
	rules := k.rules()
	var b strings.Builder
	b.Grow(len(text))
	for _, c := range text {
		if c == '$' || c == '`' || c == '\\' || (c == '"' && rules.escapedQuotes) {
			b.WriteByte('\\')
		}
		b.WriteRune(c)
	}
	return b.String()
}

// ParseParameter parses word as a parameter, such as x, x[1] or @. The error
// is an ErrParseParameter.
func ParseParameter(word string, options ParserOptions) (Parameter, error) {
	param, loc := runWordRule(word, options, (*wordParser).parameter)
	if loc != nil {
		return nil, ErrParseParameter{Text: word, Location: *loc}
	}
	return param, nil
}

// ParseBraceExpansions parses word for brace expansion. It returns nil when
// the word has no part that the grammar of brace expansion reads, which is
// the None of brush. The error is an ErrParseBraceExpansion.
func ParseBraceExpansions(word string, options ParserOptions) ([]BraceExpressionOrText, error) {
	pieces, loc := runWordRule(word, options, (*wordParser).braceExpansions)
	if loc != nil {
		return nil, ErrParseBraceExpansion{Text: word, Location: *loc}
	}
	return pieces, nil
}

// ParseScalarAssignment parses word as an assignment of a scalar, such as
// x=1 or a[2]+=b. A value in parentheses is read as text. The location of
// the assignment is the zero Span. The error is an ErrParseWord.
func ParseScalarAssignment(word string, options ParserOptions) (Assignment, error) {
	assignment, loc := runWordRule(word, options, (*wordParser).nameEqualsScalarValue)
	if loc != nil {
		return Assignment{}, ErrParseWord{Text: word, Location: *loc}
	}
	return assignment, nil
}

// plainNameEquals reads word as the rule name_equals does, when word is a
// plain name and "=" or "+=", such as "flags+=". It returns false for any
// other word, which the rule then reads.
func plainNameEquals(word string) (nameEqualsResult, bool) {
	name, ok := strings.CutSuffix(word, "=")
	if !ok {
		return nameEqualsResult{}, false
	}
	name, appended := strings.CutSuffix(name, "+")
	if !isVarName(name) {
		return nameEqualsResult{}, false
	}
	return nameEqualsResult{name: &AssignmentNameVariableName{Name: name}, appended: appended}, true
}

// parseScalarAssignment parses word as ParseScalarAssignment does, for a
// caller that needs to know only whether it is an assignment.
func parseScalarAssignment(word string, options ParserOptions) (Assignment, bool) {
	return matchWordRule(word, options, (*wordParser).nameEqualsScalarValue)
}

// The errors of parseArrayAssignment and parseArrayElements. They port the
// static strings that brush returns.
var (
	errNotArrayAssignmentWord = errors.New("not array assignment word")
	errInvalidArrayElement    = errors.New("invalid array element in literal")
)

// parseCompoundAssignmentElements parses value as the value of an assignment
// of an array, with its parentheses, such as "(a [2]=b)". It returns false
// when value is not a value of that form.
//
// It reads text that is a value of an array only after it is expanded. It
// ports parse_compound_assignment_value of src/word.rs, which has the name
// of a function of src/parser/mod.rs. Here that one is
// parseCompoundAssignmentValue.
func parseCompoundAssignmentElements(value string, options ParserOptions) ([]AssignmentArrayElement, bool) {
	elements, ok := parseCompoundAssignmentValue(value, options)
	if !ok {
		return nil, false
	}
	parsed, err := parseArrayElements(elements, options)
	if err != nil {
		return nil, false
	}
	return parsed, true
}

// parseArrayAssignment parses word, which is a name and "=" or "+=", and
// the words of the elements of an array, as an assignment of an array. The
// location of the assignment is the zero Span.
func parseArrayAssignment(word string, elements []string, options ParserOptions) (Assignment, error) {
	ne, ok := arrayNameEquals(word, options)
	if !ok {
		return Assignment{}, errNotArrayAssignmentWord
	}
	parsed, err := parseArrayElements(elements, options)
	if err != nil {
		return Assignment{}, err
	}
	return Assignment{
		Name:   ne.name,
		Value:  &AssignmentValueArray{Elements: parsed},
		Append: ne.appended,
	}, nil
}

// arrayNameEquals parses word, the word before the "(" of the value of an
// assignment of an array, as a name and "=" or "+=", such as a= or a[1]+=.
func arrayNameEquals(word string, options ParserOptions) (nameEqualsResult, bool) {
	if ne, ok := plainNameEquals(word); ok {
		return ne, true
	}
	return matchWordRule(word, options, (*wordParser).nameEquals)
}

// isArrayNameEquals reports whether word ends with "=" and is a name and
// "=" or "+=" (arrayNameEquals).
func isArrayNameEquals(word string, options ParserOptions) bool {
	if !strings.HasSuffix(word, "=") {
		return false
	}
	_, ok := arrayNameEquals(word, options)
	return ok
}

// parseSequenceBound parses one end of a sequence of numbers in braces, such
// as -007, or its increment. It returns false when the number does not fit
// in an int64, so that the rule of the sequence fails and does not panic on
// text such as {99999999999999999999..1}.
//
// The sign is parsed with the digits, so that the smallest int64 parses,
// though its digits alone are one more than the largest int64.
func parseSequenceBound(text string) (int64, bool) {
	n, err := strconv.ParseInt(text, 10, 64)
	return n, err == nil
}

// zeroPaddedWidth returns the width to pad the numbers of a sequence in
// braces to with zeros. It returns false when the numbers are not padded.
//
// An end that starts with a zero asks for padding. The width is then the
// length of the longer end, as it was written, with its sign. A lone 0 does
// not start with a zero, and a zero after a "+" does not ask for padding.
func zeroPaddedWidth(start, end string) (int, bool) {
	hasLeadingZero := func(bound string) bool {
		digits := strings.TrimPrefix(bound, "-")
		return len(digits) > 1 && digits[0] == '0'
	}
	if hasLeadingZero(start) || hasLeadingZero(end) {
		return max(len(start), len(end)), true
	}
	return 0, false
}

// parseArrayElements parses the text of each element of an array, such as
// "a" or "[2]=b", into a key and a value.
func parseArrayElements(elements []string, options ParserOptions) ([]AssignmentArrayElement, error) {
	parsed := make([]AssignmentArrayElement, 0, len(elements))
	for _, element := range elements {
		// An element that does not start with "[" has no key, and is all
		// value, as the second alternative of literal_array_element reads
		// it.
		el, ok := arrayElementText{value: element}, element != ""
		if strings.HasPrefix(element, "[") {
			el, ok = matchWordRule(element, options, (*wordParser).literalArrayElement)
		}
		if !ok {
			return nil, errInvalidArrayElement
		}
		var key *Word
		if el.hasKey {
			k := NewWord(el.key)
			key = &k
		}
		parsed = append(parsed, AssignmentArrayElement{Key: key, Value: NewWord(el.value), Append: el.appended})
	}
	return parsed, nil
}
