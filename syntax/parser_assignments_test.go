package syntax

// This file ports src/parser/tests/assignments.rs of brush-parser.

import "testing"

// TestParseAssignmentSimple ports the test parse_assignment_simple.
func TestParseAssignmentSimple(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "assignments__parse_assignment_simple", "x=value")
}

// TestParseAssignmentEmpty ports the test parse_assignment_empty.
func TestParseAssignmentEmpty(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "assignments__parse_assignment_empty", "x=")
}

// TestParseAssignmentQuoted ports the test parse_assignment_quoted.
func TestParseAssignmentQuoted(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "assignments__parse_assignment_quoted", "x=\"hello world\"")
}

// TestParseAssignmentSingleQuoted ports the test parse_assignment_single_quoted.
func TestParseAssignmentSingleQuoted(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "assignments__parse_assignment_single_quoted", "x='hello world'")
}

// TestParseAssignmentWithExpansion ports the test parse_assignment_with_expansion.
func TestParseAssignmentWithExpansion(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "assignments__parse_assignment_with_expansion", "x=$HOME/bin")
}

// TestParseAssignmentWithCommandSubstitution ports the test parse_assignment_with_command_substitution.
func TestParseAssignmentWithCommandSubstitution(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "assignments__parse_assignment_with_command_substitution", "x=$(pwd)")
}

// TestParseAssignmentAppend ports the test parse_assignment_append.
func TestParseAssignmentAppend(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "assignments__parse_assignment_append", "x+=more")
}

// TestParseAssignmentAppendQuoted ports the test parse_assignment_append_quoted.
func TestParseAssignmentAppendQuoted(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "assignments__parse_assignment_append_quoted", "x+=\" more text\"")
}

// TestParseAssignmentArray ports the test parse_assignment_array.
func TestParseAssignmentArray(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "assignments__parse_assignment_array", "arr=(a b c)")
}

// TestParseAssignmentArrayEmpty ports the test parse_assignment_array_empty.
func TestParseAssignmentArrayEmpty(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "assignments__parse_assignment_array_empty", "arr=()")
}

// TestParseAssignmentArrayWithIndices ports the test parse_assignment_array_with_indices.
func TestParseAssignmentArrayWithIndices(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "assignments__parse_assignment_array_with_indices", "arr=([0]=a [1]=b [2]=c)")
}

// TestParseAssignmentArrayMixed ports the test parse_assignment_array_mixed.
func TestParseAssignmentArrayMixed(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "assignments__parse_assignment_array_mixed", "arr=(a [5]=b c)")
}

// TestParseAssignmentArrayQuotedElements ports the test parse_assignment_array_quoted_elements.
func TestParseAssignmentArrayQuotedElements(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "assignments__parse_assignment_array_quoted_elements", "arr=(\"hello world\" \"foo bar\")")
}

// TestParseAssignmentArrayElement ports the test parse_assignment_array_element.
func TestParseAssignmentArrayElement(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "assignments__parse_assignment_array_element", "arr[0]=value")
}

// TestParseAssignmentArrayElementExpression ports the test parse_assignment_array_element_expression.
func TestParseAssignmentArrayElementExpression(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "assignments__parse_assignment_array_element_expression", "arr[i+1]=value")
}

// TestParseMultipleAssignments ports the test parse_multiple_assignments.
func TestParseMultipleAssignments(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "assignments__parse_multiple_assignments", "x=1 y=2 z=3")
}

// TestParseAssignmentWithCommand ports the test parse_assignment_with_command.
func TestParseAssignmentWithCommand(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "assignments__parse_assignment_with_command", "VAR=value command arg1 arg2")
}

// TestParseMultipleAssignmentsWithCommand ports the test parse_multiple_assignments_with_command.
func TestParseMultipleAssignmentsWithCommand(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "assignments__parse_multiple_assignments_with_command", "A=1 B=2 command")
}

// TestParseExportAssignment ports the test parse_export_assignment.
func TestParseExportAssignment(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "assignments__parse_export_assignment", "export VAR=value")
}

// TestParseLocalAssignment ports the test parse_local_assignment.
func TestParseLocalAssignment(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "assignments__parse_local_assignment", "local x=5")
}

// TestParseDeclareAssignment ports the test parse_declare_assignment.
func TestParseDeclareAssignment(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "assignments__parse_declare_assignment", "declare -i x=5")
}
