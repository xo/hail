package syntax

// This file ports src/parser/tests/compound_commands.rs of brush-parser.

import "testing"

// TestParseArithmeticSimple ports the test parse_arithmetic_simple.
func TestParseArithmeticSimple(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "compound_commands__parse_arithmetic_simple", "(( 1 + 2 ))")
}

// TestParseArithmeticIncrement ports the test parse_arithmetic_increment.
func TestParseArithmeticIncrement(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "compound_commands__parse_arithmetic_increment", "(( x++ ))")
}

// TestParseArithmeticComplex ports the test parse_arithmetic_complex.
func TestParseArithmeticComplex(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "compound_commands__parse_arithmetic_complex", "(( x = 5 + 3 * 2 ))")
}

// TestParseArithmeticOpenWithLineContinuations ports the test parse_arithmetic_open_with_line_continuations.
// The tokenizer removes the line continuations, so the parentheses still
// touch.
func TestParseArithmeticOpenWithLineContinuations(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "compound_commands__parse_arithmetic_open_with_line_continuations", `(\
(\
10+3))`)
}

// TestParseArithmeticFor ports the test parse_arithmetic_for.
func TestParseArithmeticFor(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "compound_commands__parse_arithmetic_for", "for (( i = 0; i < 10; i++ )); do echo $i; done")
}

// TestParseArithmeticForEmptyParts ports the test parse_arithmetic_for_empty_parts.
func TestParseArithmeticForEmptyParts(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "compound_commands__parse_arithmetic_for_empty_parts", "for (( ; ; )); do echo loop; done")
}

// TestParseArithmeticForAdjacentSemicolons ports the test parse_arithmetic_for_adjacent_semicolons.
func TestParseArithmeticForAdjacentSemicolons(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "compound_commands__parse_arithmetic_for_adjacent_semicolons", "for ((;;)); do echo loop; done")
}

// TestParseArithmeticForEmptyCondition ports the test parse_arithmetic_for_empty_condition.
func TestParseArithmeticForEmptyCondition(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "compound_commands__parse_arithmetic_for_empty_condition", "for ((i = 0;;i++)); do echo $i; done")
}

// TestParseBraceGroup ports the test parse_brace_group.
func TestParseBraceGroup(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "compound_commands__parse_brace_group", "{ echo hello; }")
}

// TestParseBraceGroupMultiline ports the test parse_brace_group_multiline.
func TestParseBraceGroupMultiline(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "compound_commands__parse_brace_group_multiline", `{
    echo hello
    echo world
}`)
}

// TestParseSubshell ports the test parse_subshell.
func TestParseSubshell(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "compound_commands__parse_subshell", "( echo hello )")
}

// TestParseSubshellMultipleCommands ports the test parse_subshell_multiple_commands.
func TestParseSubshellMultipleCommands(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "compound_commands__parse_subshell_multiple_commands", "( echo hello; echo world )")
}

// TestParseNestedSubshell ports the test parse_nested_subshell.
func TestParseNestedSubshell(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "compound_commands__parse_nested_subshell", "( ( echo nested ) )")
}

// TestParseNestedSubshellSplitOpen ports the test parse_nested_subshell_split_open.
func TestParseNestedSubshellSplitOpen(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "compound_commands__parse_nested_subshell_split_open", "( (sleep 6))")
}

// TestParseNestedSubshellSplitClose ports the test parse_nested_subshell_split_close.
func TestParseNestedSubshellSplitClose(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "compound_commands__parse_nested_subshell_split_close", "((sleep 6) )")
}

// TestParseForIn ports the test parse_for_in.
func TestParseForIn(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "compound_commands__parse_for_in", "for x in a b c; do echo $x; done")
}

// TestParseForInMultiline ports the test parse_for_in_multiline.
func TestParseForInMultiline(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "compound_commands__parse_for_in_multiline", `for x in a b c
do
    echo $x
done`)
}

// TestParseForNoIn ports the test parse_for_no_in.
func TestParseForNoIn(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "compound_commands__parse_for_no_in", "for x; do echo $x; done")
}

// TestParseCaseSimple ports the test parse_case_simple.
func TestParseCaseSimple(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "compound_commands__parse_case_simple", "case x in a) echo a;; esac")
}

// TestParseCaseMultiplePatterns ports the test parse_case_multiple_patterns.
func TestParseCaseMultiplePatterns(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "compound_commands__parse_case_multiple_patterns", `case x in
    a|b) echo ab;;
    c) echo c;;
    *) echo default;;
esac`)
}

// TestParseCaseFallthrough ports the test parse_case_fallthrough.
func TestParseCaseFallthrough(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "compound_commands__parse_case_fallthrough", "case x in a) echo a;& b) echo b;; esac")
}

// TestParseCaseContinue ports the test parse_case_continue.
func TestParseCaseContinue(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "compound_commands__parse_case_continue", "case x in a) echo a;;& b) echo b;; esac")
}

// TestParseIfSimple ports the test parse_if_simple.
func TestParseIfSimple(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "compound_commands__parse_if_simple", "if true; then echo yes; fi")
}

// TestParseIfElse ports the test parse_if_else.
func TestParseIfElse(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "compound_commands__parse_if_else", "if true; then echo yes; else echo no; fi")
}

// TestParseIfElif ports the test parse_if_elif.
func TestParseIfElif(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "compound_commands__parse_if_elif", "if false; then echo one; elif true; then echo two; else echo three; fi")
}

// TestParseIfMultiline ports the test parse_if_multiline.
func TestParseIfMultiline(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "compound_commands__parse_if_multiline", `if true
then
    echo yes
else
    echo no
fi`)
}

// TestParseWhile ports the test parse_while.
func TestParseWhile(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "compound_commands__parse_while", "while true; do echo loop; done")
}

// TestParseUntil ports the test parse_until.
func TestParseUntil(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "compound_commands__parse_until", "until false; do echo loop; done")
}

// TestParseWhileMultiline ports the test parse_while_multiline.
func TestParseWhileMultiline(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "compound_commands__parse_while_multiline", `while true
do
    echo loop
    break
done`)
}

// TestParseArithAndNonArithParens ports the test parse_arith_and_non_arith_parens.
func TestParseArithAndNonArithParens(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "compound_commands__parse_arith_and_non_arith_parens", "( : && ( (( 0 )) || : ) )")
}
