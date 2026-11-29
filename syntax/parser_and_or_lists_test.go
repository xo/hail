package syntax

// This file ports src/parser/tests/and_or_lists.rs of brush-parser.

import "testing"

// TestParseSimpleAnd ports the test parse_simple_and.
func TestParseSimpleAnd(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "and_or_lists__parse_simple_and", "true && echo yes")
}

// TestParseSimpleOr ports the test parse_simple_or.
func TestParseSimpleOr(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "and_or_lists__parse_simple_or", "false || echo no")
}

// TestParseChainedAnd ports the test parse_chained_and.
func TestParseChainedAnd(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "and_or_lists__parse_chained_and", "cmd1 && cmd2 && cmd3")
}

// TestParseChainedOr ports the test parse_chained_or.
func TestParseChainedOr(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "and_or_lists__parse_chained_or", "cmd1 || cmd2 || cmd3")
}

// TestParseMixedAndOr ports the test parse_mixed_and_or.
func TestParseMixedAndOr(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "and_or_lists__parse_mixed_and_or", "cmd1 && cmd2 || cmd3")
}

// TestParseAndOrWithPipes ports the test parse_and_or_with_pipes.
func TestParseAndOrWithPipes(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "and_or_lists__parse_and_or_with_pipes", "cmd1 | cmd2 && cmd3 | cmd4")
}

// TestParseAndOrInSequence ports the test parse_and_or_in_sequence.
func TestParseAndOrInSequence(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "and_or_lists__parse_and_or_in_sequence", "cmd1 && cmd2; cmd3 || cmd4")
}
