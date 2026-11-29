package syntax

// This file ports src/parser/tests/mod.rs of brush-parser.
//
// The tests of brush compare the parser on the crate peg with the parser on
// the crate winnow. The port has the first one only, so the parts of the
// harness that pick a parser, and the test
// test_parser_configs_includes_peg, are not ported.

import (
	"strings"
	"testing"
)

// parseResult writes the input and the program as the snapshots of the
// parser tests of brush-parser hold them: ParseResult { input, result }.
// When redact is true, it writes each loc as "[location]", as the macro
// assert_snapshot_redacted! of brush does.
func parseResult(input string, p *Program, redact bool) string {
	r := &ron{redactLoc: redact}
	r.strct("ParseResult",
		field{"input", func() { r.str(input) }},
		field{"result", func() { p.ron(r) }},
	)
	return r.String()
}

// parseForTest parses input with the default options. It ports
// test_with_snapshot and parse_with_config.
func parseForTest(t *testing.T, input string) *Program {
	t.Helper()
	program, err := NewParser(strings.NewReader(input), DefaultParserOptions()).ParseProgram()
	if err != nil {
		t.Fatalf("parsing %q: %v", input, err)
	}
	return program
}

// checkParseSnapshot parses input, and compares the program with the
// snapshot brush_parser__parser__tests__<name>, with each location
// redacted.
func checkParseSnapshot(t *testing.T, name, input string) {
	t.Helper()
	program := parseForTest(t, input)
	matchSnapshot(t, "brush_parser__parser__tests__"+name, parseResult(input, program, true))
}

// TestParseWithConfigBasic ports the test test_parse_with_config_basic.
func TestParseWithConfigBasic(t *testing.T) {
	t.Parallel()
	parseForTest(t, "echo hello")
}

// TestParseProgram compares a program with the snapshot parse_program, which
// keeps every location. The test of brush-parser that wrote the snapshot is
// gone, but the snapshot is still in its tree.
func TestParseProgram(t *testing.T) {
	t.Parallel()
	input := "\n\n#!/usr/bin/env bash\n\nfor f in A B C; do\n\n    # sdfsdf\n    echo \"${f@L}\" >&2\n\n   done\n\n"
	program := parseForTest(t, input)
	matchSnapshot(t, "brush_parser__parser__tests__parse_program", parseResult(input, program, false))
}

// TestParseErrors tests the error of a script that does not parse: the text
// of the error, and its type.
func TestParseErrors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		input string
		want  string
	}{
		{"for f done\n", "syntax error at line 1 col 7"},
		{"(echo hi)(echo there)\n", "syntax error at line 1 col 10"},
		{"if true; then\n", "syntax error at end of input"},
		{"echo 'a", "unterminated single quote at 1,6 (detected near line 1 col 8)"},
		{"echo ;;", "syntax error at line 1 col 6"},
	}
	for _, tt := range tests {
		_, err := NewParser(strings.NewReader(tt.input), DefaultParserOptions()).ParseProgram()
		if err == nil {
			t.Errorf("%q: no error, want %q", tt.input, tt.want)
			continue
		}
		if _, ok := err.(ParseError); !ok {
			t.Errorf("%q: the error %T is not a ParseError", tt.input, err)
		}
		if got := err.Error(); got != tt.want {
			t.Errorf("%q: error %q, want %q", tt.input, got, tt.want)
		}
	}
}

// TestParseFunctionParensAndBody tests the parse of the body of a function
// after its name.
func TestParseFunctionParensAndBody(t *testing.T) {
	t.Parallel()
	body, err := NewParser(strings.NewReader("() { echo hi; } >&2"), DefaultParserOptions()).ParseFunctionParensAndBody()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := body.String(), "{ \n    echo hi\n}>& 2"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	_, err = NewParser(strings.NewReader("f() { :; }"), DefaultParserOptions()).ParseFunctionParensAndBody()
	if got, want := errorText(err), "syntax error at line 1 col 1"; got != want {
		t.Errorf("got the error %q, want %q", got, want)
	}
}

// errorText returns the text of err, or "<nil>".
func errorText(err error) string {
	if err == nil {
		return "<nil>"
	}
	return err.Error()
}

// TestParseShMode tests that the options of sh turn off the syntax that sh
// does not have. The expected text is what brush-parser gives.
func TestParseShMode(t *testing.T) {
	t.Parallel()
	options := DefaultParserOptions()
	options.ShMode = true
	tests := []struct {
		input string
		want  string
	}{
		{"[[ -f x ]]", "[[ -f x ]]"},
		{"((x))", "( ( x ) )"},
		{"a |& b", "syntax error at line 1 col 4"},
		{"time a", "time a"},
	}
	for _, tt := range tests {
		program, err := NewParser(strings.NewReader(tt.input), options).ParseProgram()
		got := errorText(err)
		if err == nil {
			got = program.String()
		}
		if got != tt.want {
			t.Errorf("%q: got %q, want %q", tt.input, got, tt.want)
		}
	}
}

// TestProgramString tests the text that String prints for the programs of
// some snapshots. The expected text is what brush-parser prints, fault for
// fault.
func TestProgramString(t *testing.T) {
	t.Parallel()
	tests := []struct {
		input string
		want  string
	}{
		{"time -p echo hello", "time -p echo hello"},
		{"command 3<<EOF\ncontent for fd 3\nEOF\n", "command 3<<EOF\ncontent for fd 3\nEOF\n"},
		{"arr=([0]=a [1]=b [2]=c)", "arr=([0]=a [1]=b [2]=c)"},
		{
			"case x in\n    a|b) echo ab;;\n    c) echo c;;\n    *) echo default;;\nesac",
			"case x in \n    a | b)\n        echo ab\n    ;;\n    c)\n        echo c\n    ;;\n    *)\n        echo default\n    ;;\nesac",
		},
		{
			"if false; then echo one; elif true; then echo two; else echo three; fi",
			"if false; then\n    echo one;\nelif true; then\n    echo two;\nelse\n    echo three;\nfi",
		},
		{"while true; do echo loop; done", "while true; do\n    echo loop;\ndone"},
		{"foo() { echo 1; } 2>&1 | cat", "foo () \n{ \n    echo 1\n}2>& 1 |cat"},
	}
	for _, tt := range tests {
		if got := parseForTest(t, tt.input).String(); got != tt.want {
			t.Errorf("%q: String() =\n%q\nwant\n%q", tt.input, got, tt.want)
		}
	}
}
