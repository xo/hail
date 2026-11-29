package syntax

// This file ports src/parser/tests/functions.rs of brush-parser.

import "testing"

// TestParseFunctionBasic ports the test parse_function_basic.
func TestParseFunctionBasic(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "functions__parse_function_basic", "foo() { echo hello; }")
}

// TestParseFunctionKeyword ports the test parse_function_keyword.
func TestParseFunctionKeyword(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "functions__parse_function_keyword", "function foo { echo hello; }")
}

// TestParseFunctionKeywordWithParens ports the test parse_function_keyword_with_parens.
func TestParseFunctionKeywordWithParens(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "functions__parse_function_keyword_with_parens", "function foo() { echo hello; }")
}

// TestParseFunctionWithRedirect ports the test parse_function_with_redirect.
func TestParseFunctionWithRedirect(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "functions__parse_function_with_redirect", "foo() { echo 1; } 2>&1 | cat")
}

// TestParseFunctionWithStderrRedirect ports the test parse_function_with_stderr_redirect.
func TestParseFunctionWithStderrRedirect(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "functions__parse_function_with_stderr_redirect", "foo() { echo 1; } |& cat")
}

// TestParseFunctionMultiline ports the test parse_function_multiline.
func TestParseFunctionMultiline(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "functions__parse_function_multiline", `foo() {
    echo hello
    echo world
}`)
}

// TestParseFunctionWithSubshellBody ports the test parse_function_with_subshell_body.
func TestParseFunctionWithSubshellBody(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "functions__parse_function_with_subshell_body", "foo() ( echo subshell )")
}

// TestParseFunctionWithLocalVars ports the test parse_function_with_local_vars.
func TestParseFunctionWithLocalVars(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "functions__parse_function_with_local_vars", `foo() {
    local x=1
    echo $x
}`)
}

// TestParseFunctionWithExtendedTestBody ports the test parse_function_with_extended_test_body.
// bash accepts [[ ]], a compound command, as the body of a function with no
// braces. bin/eapi.sh of Gentoo Portage has such a function:
//
//	___eapi_has_pkg_pretend() [[ ${1-${EAPI-0}} != [0-3] ]]
func TestParseFunctionWithExtendedTestBody(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "functions__parse_function_with_extended_test_body", "foo() [[ -n $1 ]]")
}

// TestParseFunctionWithExtendedTestBodyAndRedirect ports the test parse_function_with_extended_test_body_and_redirect.
func TestParseFunctionWithExtendedTestBodyAndRedirect(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "functions__parse_function_with_extended_test_body_and_redirect", "foo() [[ -n $1 ]] 2>&1")
}
