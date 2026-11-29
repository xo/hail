package syntax

// This file ports src/completeness.rs of brush-interactive.
//
// The tests of brush ask whether the shell needs more input. Here a text
// that needs more input is InputIncomplete. The tests of brush do not tell
// a complete text from an invalid one. TestCheckInput tells them apart.

import "testing"

// needsMoreInput returns true if CheckInput finds input incomplete, with the
// default options. It ports needs_more_input_locked.
func needsMoreInput(input string) bool {
	return CheckInput(input, DefaultParserOptions()) == InputIncomplete
}

// checkNeedsMoreInput fails the test when needsMoreInput does not give want
// for each input.
func checkNeedsMoreInput(t *testing.T, want bool, inputs ...string) {
	t.Helper()
	for _, input := range inputs {
		if got := needsMoreInput(input); got != want {
			t.Errorf("needsMoreInput(%q) = %v, want %v", input, got, want)
		}
	}
}

// TestTreatsTrailingLineContinuationAsIncomplete ports the test
// treats_trailing_line_continuation_as_incomplete.
func TestTreatsTrailingLineContinuationAsIncomplete(t *testing.T) {
	t.Parallel()
	checkNeedsMoreInput(t, true,
		"echo a\\\n",
		"printf '%s' \\\n",
		"echo \"quoted\" \\\n",
		// A backslash at the very end, with no new line yet.
		"echo a\\",
	)
}

// TestTreatsInputEndingBeforeHereTagAsIncomplete ports the test
// treats_input_ending_before_here_tag_as_incomplete.
func TestTreatsInputEndingBeforeHereTagAsIncomplete(t *testing.T) {
	t.Parallel()
	checkNeedsMoreInput(t, true,
		// A line continuation right after the operator: the tag comes on
		// the next line.
		"cat << \\\n",
		// Input that ends right at the operator is incomplete too. The
		// parser reports it.
		"cat <<",
		"cat <<\\\n",
		// A line continuation after what is the end tag of a here-document
		// joins the next line to it, so the body has not ended.
		"cat <<E\nabc\nE\\\n",
	)
	// A new line where the tag goes is an error, not a reason to wait.
	checkNeedsMoreInput(t, false, "cat <<\n")
}

// TestTreatsHereDocWithEmptyTagAsIncompleteUntilEmptyLine ports the test
// treats_here_doc_with_empty_tag_as_incomplete_until_empty_line.
func TestTreatsHereDocWithEmptyTagAsIncompleteUntilEmptyLine(t *testing.T) {
	t.Parallel()
	// As in bash, the body of a here-document with an empty tag ends at the
	// first empty line, which the shell has not read yet. The input is not
	// complete, with an empty body, at the new line after the tag.
	checkNeedsMoreInput(t, true,
		"cat <<''\n",
		"cat <<\"\"\n",
		"cat <<''\nbody\n",
	)
	checkNeedsMoreInput(t, false,
		"cat <<''\n\n",
		"cat <<''\nbody\n\n",
	)
}

// TestTreatsCompleteProgramsAsComplete ports the test
// treats_complete_programs_as_complete.
func TestTreatsCompleteProgramsAsComplete(t *testing.T) {
	t.Parallel()
	checkNeedsMoreInput(t, false,
		"echo a\n",
		"",
		// An escaped backslash is a backslash, not an escape of the new
		// line.
		"echo a\\\\\n",
		// The tokenizer already joined a continuation that is not at the
		// end.
		"echo a\\\nb\n",
		// A backslash before a space escapes the space, not the new line.
		"echo a\\ \n",
		"echo a\\\t\n",
	)
}

// TestIgnoresBackslashesThatDoNotEscape ports the test
// ignores_backslashes_that_do_not_escape.
func TestIgnoresBackslashesThatDoNotEscape(t *testing.T) {
	t.Parallel()
	checkNeedsMoreInput(t, false,
		// A backslash is literal inside single quotes.
		"echo 'a\\'\n",
		// A comment ends at the new line, whatever is before it.
		"echo hi # trailing\\\n",
		"# whole-line comment\\\n",
	)
}

// TestHonorsQuotingContext ports the test honors_quoting_context.
func TestHonorsQuotingContext(t *testing.T) {
	t.Parallel()
	checkNeedsMoreInput(t, true,
		// A # inside quotes does not start a comment, so these are line
		// continuations.
		"echo \"# not a comment\" \\\n",
		"echo '# not a comment' \\\n",
		// A # inside a word does not start a comment either.
		"echo a#b \\\n",
	)
}

// TestTreatsBadSyntaxAsCompleteEvenWithATrailingContinuation ports the test
// treats_bad_syntax_as_complete_even_with_a_trailing_continuation.
func TestTreatsBadSyntaxAsCompleteEvenWithATrailingContinuation(t *testing.T) {
	t.Parallel()
	// More input cannot correct a bad token, so the shell does not wait for
	// it.
	checkNeedsMoreInput(t, false,
		"echo ;;\n",
		"echo ;; \\\n",
	)
}

// TestTreatsUnfinishedConstructsAsIncomplete ports the test
// treats_unfinished_constructs_as_incomplete.
func TestTreatsUnfinishedConstructsAsIncomplete(t *testing.T) {
	t.Parallel()
	checkNeedsMoreInput(t, true,
		"if true\n",
		"f() {\n",
		"cat <<EOF\n",
		"echo 'unterminated\n",
		"true &&\n",
	)
}

// TestCheckInput tests the three answers of CheckInput, and their names.
func TestCheckInput(t *testing.T) {
	t.Parallel()
	tests := []struct {
		input string
		want  InputStatus
	}{
		{"echo a\n", InputComplete},
		{"", InputComplete},
		{"if true\n", InputIncomplete},
		{"echo a\\\n", InputIncomplete},
		{"echo ;;\n", InputInvalid},
		{"cat <<\n", InputInvalid},
		{"fi\n", InputInvalid},
	}
	for _, tt := range tests {
		if got := CheckInput(tt.input, DefaultParserOptions()); got != tt.want {
			t.Errorf("CheckInput(%q) = %v, want %v", tt.input, got, tt.want)
		}
	}
	names := map[InputStatus]string{
		InputComplete:   "complete",
		InputIncomplete: "incomplete",
		InputInvalid:    "invalid",
		InputStatus(9):  "InputStatus(9)",
	}
	for s, want := range names {
		if got := s.String(); got != want {
			t.Errorf("String() = %q, want %q", got, want)
		}
	}
}
