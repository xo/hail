package syntax

// This file ports src/parser/mod.rs of brush-parser.
//
// brush has two parsers: one on the crate peg, over tokens, and one on the
// crate winnow, over text. The port has the first one only, so the type
// ParserImpl and the field parser_impl of ParserOptions are not ported. The
// builder of Parser, which the crate bon makes, is not ported either.
// ParserOptions and DefaultParserOptions do what it does. SourceInfo is not
// ported, because no part of the parser uses it.

import (
	"io"
	"slices"
	"strings"
)

// Parser parses a shell program that it reads from a reader.
type Parser struct {
	reader  io.Reader
	options ParserOptions
	// text is the input that tokenize read.
	text string
}

// NewParser returns a parser that reads the program from r, with the
// options.
func NewParser(r io.Reader, options ParserOptions) *Parser {
	return &Parser{reader: r, options: options}
}

// ParseProgram reads the whole input, and parses it into the tree of a
// shell program. The error is a ParseError.
func (p *Parser) ParseProgram() (*Program, error) {
	tokens, err := p.tokenize()
	if err != nil {
		return nil, err
	}
	return parseTokensText(tokens, p.options, p.text)
}

// ParseFunctionParensAndBody reads the whole input, and parses it as the
// body of a function definition after the name, such as "() { echo hi; }".
// The input starts with "()". The error is a ParseError.
func (p *Parser) ParseFunctionParensAndBody() (*FunctionBody, error) {
	tokens, err := p.tokenize()
	if err != nil {
		return nil, err
	}
	tp := newTokenParser(tokens, p.options)
	body, end, ok := tp.functionParensAndBody(0)
	if err := tp.result(end, ok); err != nil {
		return nil, err
	}
	return &body, nil
}

// tokenize reads the whole input and breaks it into tokens. The error is an
// ErrTokenizing.
func (p *Parser) tokenize() ([]Token, error) {
	t := newTokenizer(p.reader, p.options.TokenizerOptions())
	t.recording = true
	defer func() { p.text = string(t.recorded) }()
	if p.options.Aliases != nil {
		t.alias = newAliasExpander(p.options.Aliases, p.options.PosixMode)
		t.alias.big5 = p.options.Big5
	}
	var tokens []Token
	for {
		result, err := t.nextToken()
		if err != nil {
			// Every error of the tokenizer is a TokenizerError. The check
			// keeps an error of another type from causing a panic.
			inner, ok := err.(TokenizerError)
			if !ok {
				inner = ErrRead{Err: err}
			}
			pos := t.currentLocation()
			return nil, ErrTokenizing{Inner: inner, Position: &pos}
		}
		if result.token != nil {
			tokens = append(tokens, result.token)
		}
		if result.reason == reasonEndOfInput {
			return tokens, nil
		}
	}
}

// ParseTokens parses a sequence of tokens into the tree of a shell program.
// The error is a ParseError.
func ParseTokens(tokens []Token, options ParserOptions) (*Program, error) {
	return parseTokensText(tokens, options, "")
}

// parseTokensText is ParseTokens, with text, the input that the offsets of
// the tokens count, or "" when it is not known. With the text, a process
// substitution that starts a word with more text after it is one word, as
// in bash (see procSubstWord).
func parseTokensText(tokens []Token, options ParserOptions, text string) (*Program, error) {
	tp := newTokenParser(tokens, options)
	tp.text = text
	program, end, ok := tp.program(0)
	if err := tp.result(end, ok); err != nil {
		if len(tp.arrayRejects) > 0 {
			// bash stops at the first "(" of an array after a name that
			// takes none (see cmdSuffix).
			return nil, ErrParsingNear{Position: tp.tokens[slices.Min(tp.arrayRejects)].Location().Start}
		}
		if near, ok := err.(ErrParsingNear); ok && slices.Contains(tp.arrayBreaks, tp.maxErrPos) {
			return nil, ErrParsingInArray{Near: near}
		}
		return nil, err
	}
	return &program, nil
}

// parseCompoundAssignmentValue tokenizes input and parses it as the value of
// an assignment of an array, with its parentheses, such as "(a [2]=b)". It
// returns the text of each element. It returns false when input is not a
// value of that form, or when the tokens do not all belong to the value.
//
// It reads text that is the value of an array only after it is expanded.
func parseCompoundAssignmentValue(input string, options ParserOptions) ([]string, bool) {
	options.Aliases = nil
	tokens, err := NewParser(strings.NewReader(input), options).tokenize()
	if err != nil {
		return nil, false
	}
	tp := newTokenParser(tokens, options)
	elements, end, ok := tp.compoundAssignmentValue(0)
	if tp.result(end, ok) != nil {
		return nil, false
	}
	return elements, true
}

// result returns the error of a parse that started at the first token, and
// ended at the token index end, or nil when the parse matched all of the
// tokens. ok is false when the rule did not match. It ports the function
// that the crate peg makes for a public rule, and parse_result_to_error.
//
// A rule that matches without reaching the last token is a failure at the
// token where it stopped, as the crate peg reports it. The crate peg parses
// a second time after a failure, to collect what it expected at the
// position of the failure. brush reports only the position, so the port
// parses once.
func (p *tokenParser) result(end int, ok bool) error {
	if ok {
		if end >= len(p.tokens) {
			return nil
		}
		p.fail(end)
	}
	err := convertPegParseError(p.maxErrPos, p.tokens)
	if atEnd, ok := err.(ErrParsingAtEndOfInput); ok && p.arrayOpen != nil {
		atEnd.Array = p.arrayOpen
		return atEnd
	}
	if _, near := err.(ErrParsingNear); near && p.arithForErr != nil {
		arithFor := *p.arithForErr
		arithFor.Brush = err
		return arithFor
	}
	if p.condErr != nil && !p.condErr.AtEnd {
		// In [[ ]], bash reads "]]" as the end of the command always. An
		// error before it needs no more input.
		cond := *p.condErr
		cond.Brush = err
		return cond
	}
	return err
}
