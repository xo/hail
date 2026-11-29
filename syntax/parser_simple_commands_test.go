package syntax

// This file ports src/parser/tests/simple_commands.rs of brush-parser.

import "testing"

// TestParseEchoHello ports the test parse_echo_hello.
func TestParseEchoHello(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "simple_commands__parse_echo_hello", "echo hello")
}

// TestParseLs ports the test parse_ls.
func TestParseLs(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "simple_commands__parse_ls", "ls")
}

// TestParseColon ports the test parse_colon.
func TestParseColon(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "simple_commands__parse_colon", ":")
}

// TestParseTrue ports the test parse_true.
func TestParseTrue(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "simple_commands__parse_true", "true")
}

// TestParseEchoHelloWorld ports the test parse_echo_hello_world.
func TestParseEchoHelloWorld(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "simple_commands__parse_echo_hello_world", "echo hello world")
}

// TestParseLsLaHome ports the test parse_ls_la_home.
func TestParseLsLaHome(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "simple_commands__parse_ls_la_home", "ls -la /home")
}

// TestParseCommandWithQuotedArgs ports the test parse_command_with_quoted_args.
func TestParseCommandWithQuotedArgs(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "simple_commands__parse_command_with_quoted_args", "echo \"hello world\"")
}

// TestParseCommandWithSingleQuotes ports the test parse_command_with_single_quotes.
func TestParseCommandWithSingleQuotes(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "simple_commands__parse_command_with_single_quotes", "echo 'hello world'")
}

// TestParseCommandWithBackslashEscape ports the test parse_command_with_backslash_escape.
func TestParseCommandWithBackslashEscape(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "simple_commands__parse_command_with_backslash_escape", "echo hello\\ world")
}

// TestParseCommandWithVariable ports the test parse_command_with_variable.
func TestParseCommandWithVariable(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "simple_commands__parse_command_with_variable", "echo $HOME")
}

// TestParseCommandWithCommandSubstitution ports the test parse_command_with_command_substitution.
func TestParseCommandWithCommandSubstitution(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "simple_commands__parse_command_with_command_substitution", "echo $(whoami)")
}

// TestParseCommandWithBacktickSubstitution ports the test parse_command_with_backtick_substitution.
func TestParseCommandWithBacktickSubstitution(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "simple_commands__parse_command_with_backtick_substitution", "echo `whoami`")
}
