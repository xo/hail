package syntax

// This file ports src/parser/tests/complex.rs of brush-parser.

import "testing"

// TestParseShebangAndProgram ports the test parse_shebang_and_program.
func TestParseShebangAndProgram(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "complex__parse_shebang_and_program", `#!/usr/bin/env bash

for f in A B C; do

    # sdfsdf
    echo "${f@L}" >&2

   done
`)
}

// TestParseCaseWithNewlines ports the test parse_case_with_newlines.
func TestParseCaseWithNewlines(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "complex__parse_case_with_newlines", `case x in
x)
    echo y;;
esac`)
}

// TestParseCaseNoSemicolon ports the test parse_case_no_semicolon.
func TestParseCaseNoSemicolon(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "complex__parse_case_no_semicolon", `case x in
x)
    echo y
esac`)
}

// TestParseNestedIfWhile ports the test parse_nested_if_while.
func TestParseNestedIfWhile(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "complex__parse_nested_if_while", `if true; then
    while read line; do
        echo "$line"
    done < file.txt
fi`)
}

// TestParseFunctionWithIf ports the test parse_function_with_if.
func TestParseFunctionWithIf(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "complex__parse_function_with_if", `myfunc() {
    if [[ -z "$1" ]]; then
        echo "No argument"
        return 1
    fi
    echo "Got: $1"
}`)
}

// TestParsePipelineWithRedirections ports the test parse_pipeline_with_redirections.
func TestParsePipelineWithRedirections(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "complex__parse_pipeline_with_redirections", "cat < input.txt | grep pattern | tee output.txt > /dev/null 2>&1")
}

// TestParseCommandSubstitutionNested ports the test parse_command_substitution_nested.
func TestParseCommandSubstitutionNested(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "complex__parse_command_substitution_nested", "echo \"$(echo $(pwd))\"")
}

// TestParseForWithCommandSubstitution ports the test parse_for_with_command_substitution.
func TestParseForWithCommandSubstitution(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "complex__parse_for_with_command_substitution", "for f in $(ls *.txt); do cat \"$f\"; done")
}

// TestParseArithmeticInCondition ports the test parse_arithmetic_in_condition.
func TestParseArithmeticInCondition(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "complex__parse_arithmetic_in_condition", "if (( x > 5 )); then echo big; else echo small; fi")
}

// TestParseBraceExpansionContext ports the test parse_brace_expansion_context.
func TestParseBraceExpansionContext(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "complex__parse_brace_expansion_context", "echo {a,b,c}")
}

// TestParseParameterExpansionComplex ports the test parse_parameter_expansion_complex.
func TestParseParameterExpansionComplex(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "complex__parse_parameter_expansion_complex", "echo \"${var:-default}\" \"${var:+alt}\" \"${var:=assign}\"")
}

// TestParseSubshellWithAssignments ports the test parse_subshell_with_assignments.
func TestParseSubshellWithAssignments(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "complex__parse_subshell_with_assignments", "( x=1; y=2; echo $((x + y)) )")
}

// TestParseCoprocess ports the test parse_coprocess.
func TestParseCoprocess(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "complex__parse_coprocess", "coproc cat")
}

// TestParseMultipleHereDocs ports the test parse_multiple_here_docs.
func TestParseMultipleHereDocs(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "complex__parse_multiple_here_docs", `cmd <<EOF1 <<EOF2
first
EOF1
second
EOF2
`)
}

// TestParseBackgroundedCommands ports the test parse_backgrounded_commands.
func TestParseBackgroundedCommands(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "complex__parse_backgrounded_commands", "cmd1 & cmd2 & cmd3")
}

// TestParseMixedSequences ports the test parse_mixed_sequences.
func TestParseMixedSequences(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "complex__parse_mixed_sequences", "cmd1; cmd2 && cmd3 || cmd4; cmd5")
}

// TestParseComplexArrayOperations ports the test parse_complex_array_operations.
func TestParseComplexArrayOperations(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "complex__parse_complex_array_operations", "arr=($(seq 1 10)); echo \"${arr[@]}\"; echo \"${#arr[@]}\"")
}

// TestParseGlobPatterns ports the test parse_glob_patterns.
func TestParseGlobPatterns(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "complex__parse_glob_patterns", "ls *.txt **/foo.* file?.txt")
}

// TestParseExtglobPatterns ports the test parse_extglob_patterns.
func TestParseExtglobPatterns(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "complex__parse_extglob_patterns", "ls !(*.txt) +(foo|bar) ?(a|b)")
}

// TestParseTildeExpansion ports the test parse_tilde_expansion.
func TestParseTildeExpansion(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "complex__parse_tilde_expansion", "cd ~/projects; ls ~user/home")
}
