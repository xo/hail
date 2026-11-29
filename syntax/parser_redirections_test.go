package syntax

// This file ports src/parser/tests/redirections.rs of brush-parser.

import "testing"

// TestParseRedirectOutput ports the test parse_redirect_output.
func TestParseRedirectOutput(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "redirections__parse_redirect_output", "echo hello > file.txt")
}

// TestParseRedirectInput ports the test parse_redirect_input.
func TestParseRedirectInput(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "redirections__parse_redirect_input", "cat < input.txt")
}

// TestParseRedirectAppend ports the test parse_redirect_append.
func TestParseRedirectAppend(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "redirections__parse_redirect_append", "echo hello >> file.txt")
}

// TestParseRedirectClobber ports the test parse_redirect_clobber.
func TestParseRedirectClobber(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "redirections__parse_redirect_clobber", "echo hello >| file.txt")
}

// TestParseRedirectReadWrite ports the test parse_redirect_read_write.
func TestParseRedirectReadWrite(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "redirections__parse_redirect_read_write", "cat <> file.txt")
}

// TestParseRedirectStderrToStdout ports the test parse_redirect_stderr_to_stdout.
func TestParseRedirectStderrToStdout(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "redirections__parse_redirect_stderr_to_stdout", "command 2>&1")
}

// TestParseRedirectStdoutToStderr ports the test parse_redirect_stdout_to_stderr.
func TestParseRedirectStdoutToStderr(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "redirections__parse_redirect_stdout_to_stderr", "command 1>&2")
}

// TestParseRedirectFdClose ports the test parse_redirect_fd_close.
func TestParseRedirectFdClose(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "redirections__parse_redirect_fd_close", "command 2>&-")
}

// TestParseRedirectStdinDup ports the test parse_redirect_stdin_dup.
func TestParseRedirectStdinDup(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "redirections__parse_redirect_stdin_dup", "command <&3")
}

// TestParseRedirectOutputAndError ports the test parse_redirect_output_and_error.
func TestParseRedirectOutputAndError(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "redirections__parse_redirect_output_and_error", "command &> file.txt")
}

// TestParseRedirectOutputAndErrorAppend ports the test parse_redirect_output_and_error_append.
func TestParseRedirectOutputAndErrorAppend(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "redirections__parse_redirect_output_and_error_append", "command &>> file.txt")
}

// TestParseRedirectMultiple ports the test parse_redirect_multiple.
func TestParseRedirectMultiple(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "redirections__parse_redirect_multiple", "command < input.txt > output.txt 2>&1")
}

// TestParseProcessSubstitutionRead ports the test parse_process_substitution_read.
func TestParseProcessSubstitutionRead(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "redirections__parse_process_substitution_read", "diff <(sort file1) <(sort file2)")
}

// TestParseProcessSubstitutionWrite ports the test parse_process_substitution_write.
func TestParseProcessSubstitutionWrite(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "redirections__parse_process_substitution_write", "tee >(grep error > errors.txt)")
}

// TestParseHereString ports the test parse_here_string.
func TestParseHereString(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "redirections__parse_here_string", "cat <<< 'hello world'")
}

// TestParseHereStringWithVariable ports the test parse_here_string_with_variable.
func TestParseHereStringWithVariable(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "redirections__parse_here_string_with_variable", "cat <<< $variable")
}

// TestParseIoNumberOutOfRangeDoesNotPanic ports the test parse_io_number_out_of_range_does_not_panic.
// The rule io_number of brush once caused a panic for a run of digits too
// large for an IoFd. Now the rule does not match, and the parser reads the
// digits as a word.
func TestParseIoNumberOutOfRangeDoesNotPanic(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "redirections__parse_io_number_out_of_range_does_not_panic", "echo 99999999999999999999>&1")
}

// TestParseIoNumberInRangeStillRecognized ports the test parse_io_number_in_range_still_recognized.
func TestParseIoNumberInRangeStillRecognized(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "redirections__parse_io_number_in_range_still_recognized", "echo 2>&1")
}
