package syntax

// This file ports src/parser/tests/extended_test.rs of brush-parser.

import "testing"

// TestParseExtendedTestFileExists ports the test parse_extended_test_file_exists.
func TestParseExtendedTestFileExists(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "extended_test__parse_extended_test_file_exists", "[[ -f file ]]")
}

// TestParseExtendedTestDirectory ports the test parse_extended_test_directory.
func TestParseExtendedTestDirectory(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "extended_test__parse_extended_test_directory", "[[ -d /path/to/dir ]]")
}

// TestParseExtendedTestReadable ports the test parse_extended_test_readable.
func TestParseExtendedTestReadable(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "extended_test__parse_extended_test_readable", "[[ -r file ]]")
}

// TestParseExtendedTestWritable ports the test parse_extended_test_writable.
func TestParseExtendedTestWritable(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "extended_test__parse_extended_test_writable", "[[ -w file ]]")
}

// TestParseExtendedTestExecutable ports the test parse_extended_test_executable.
func TestParseExtendedTestExecutable(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "extended_test__parse_extended_test_executable", "[[ -x file ]]")
}

// TestParseExtendedTestStringZeroLength ports the test parse_extended_test_string_zero_length.
func TestParseExtendedTestStringZeroLength(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "extended_test__parse_extended_test_string_zero_length", "[[ -z \"$var\" ]]")
}

// TestParseExtendedTestStringNonZero ports the test parse_extended_test_string_non_zero.
func TestParseExtendedTestStringNonZero(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "extended_test__parse_extended_test_string_non_zero", "[[ -n \"$var\" ]]")
}

// TestParseExtendedTestStringEqual ports the test parse_extended_test_string_equal.
func TestParseExtendedTestStringEqual(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "extended_test__parse_extended_test_string_equal", "[[ \"$a\" == \"$b\" ]]")
}

// TestParseExtendedTestStringNotEqual ports the test parse_extended_test_string_not_equal.
func TestParseExtendedTestStringNotEqual(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "extended_test__parse_extended_test_string_not_equal", "[[ \"$a\" != \"$b\" ]]")
}

// TestParseExtendedTestStringPattern ports the test parse_extended_test_string_pattern.
func TestParseExtendedTestStringPattern(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "extended_test__parse_extended_test_string_pattern", "[[ \"$str\" == *pattern* ]]")
}

// TestParseExtendedTestRegex ports the test parse_extended_test_regex.
func TestParseExtendedTestRegex(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "extended_test__parse_extended_test_regex", "[[ \"$str\" =~ ^[0-9]+$ ]]")
}

// TestParseExtendedTestRegexWithSpaces ports the test parse_extended_test_regex_with_spaces.
func TestParseExtendedTestRegexWithSpaces(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "extended_test__parse_extended_test_regex_with_spaces", "[[ \"x\" =~ (a| *) ]]")
}

// TestParseExtendedTestAnd ports the test parse_extended_test_and.
func TestParseExtendedTestAnd(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "extended_test__parse_extended_test_and", "[[ -f file && -r file ]]")
}

// TestParseExtendedTestOr ports the test parse_extended_test_or.
func TestParseExtendedTestOr(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "extended_test__parse_extended_test_or", "[[ -f file || -d file ]]")
}

// TestParseExtendedTestNot ports the test parse_extended_test_not.
func TestParseExtendedTestNot(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "extended_test__parse_extended_test_not", "[[ ! -f file ]]")
}

// TestParseExtendedTestParenthesized ports the test parse_extended_test_parenthesized.
func TestParseExtendedTestParenthesized(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "extended_test__parse_extended_test_parenthesized", "[[ ( -f file ) ]]")
}

// TestParseExtendedTestComplex ports the test parse_extended_test_complex.
func TestParseExtendedTestComplex(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "extended_test__parse_extended_test_complex", "[[ ( -f file && -r file ) || -d file ]]")
}

// TestParseExtendedTestLessThan ports the test parse_extended_test_less_than.
func TestParseExtendedTestLessThan(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "extended_test__parse_extended_test_less_than", "[[ \"$a\" < \"$b\" ]]")
}

// TestParseExtendedTestGreaterThan ports the test parse_extended_test_greater_than.
func TestParseExtendedTestGreaterThan(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "extended_test__parse_extended_test_greater_than", "[[ \"$a\" > \"$b\" ]]")
}

// TestParseExtendedTestArithEqual ports the test parse_extended_test_arith_equal.
func TestParseExtendedTestArithEqual(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "extended_test__parse_extended_test_arith_equal", "[[ 5 -eq 5 ]]")
}

// TestParseExtendedTestArithNotEqual ports the test parse_extended_test_arith_not_equal.
func TestParseExtendedTestArithNotEqual(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "extended_test__parse_extended_test_arith_not_equal", "[[ 5 -ne 3 ]]")
}

// TestParseExtendedTestArithLessThan ports the test parse_extended_test_arith_less_than.
func TestParseExtendedTestArithLessThan(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "extended_test__parse_extended_test_arith_less_than", "[[ 3 -lt 5 ]]")
}

// TestParseExtendedTestArithGreaterThan ports the test parse_extended_test_arith_greater_than.
func TestParseExtendedTestArithGreaterThan(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "extended_test__parse_extended_test_arith_greater_than", "[[ 5 -gt 3 ]]")
}
