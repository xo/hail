package syntax

// This file ports src/test_command.rs of brush-parser.
//
// test_command.rs has no tests. The expected text of each case below is what
// brush-parser prints for the expression, or the text of its error.

import "testing"

// TestParseTestCommand parses the arguments of test, and compares the text
// of the expression, or of the error, with what brush-parser gives.
func TestParseTestCommand(t *testing.T) {
	t.Parallel()
	tests := []struct {
		args []string
		want string
	}{
		{[]string{}, ""},
		{[]string{"x"}, "x"},
		{[]string{""}, ""},
		{[]string{"!", "x"}, "! x"},
		{[]string{"-f", "a"}, "-f a"},
		{[]string{"-z", ""}, "-z "},
		{[]string{"a", "=", "b"}, "== a b"},
		{[]string{"a", "-a", "b"}, "a -a b"},
		{[]string{"a", "-o", "b"}, "a -o b"},
		{[]string{"!", "-n", "x"}, "! -n x"},
		{[]string{"(", "x", ")"}, "x"},
		{[]string{"!", "a", "!=", "b"}, "! != a b"},
		{[]string{"a", "-eq", "1", "-a", "b", "-lt", "2"}, "-eq a 1 -a -lt b 2"},
		{[]string{"!", "(", "a", ")"}, "! a"},
		{[]string{"(", "a", "-o", "b", ")", "-a", "c"}, "( a -o b ) -a c"},
		{[]string{"-a"}, "-a"},
		{[]string{"!"}, "!"},
		{[]string{"(", "x"}, "ERROR: error at 2: expected one of [\"!=\"], [\")\"], [\"-a\"], [\"-ef\"], [\"-eq\"], [\"-ge\"], [\"-gt\"], [\"-le\"], [\"-lt\"], [\"-ne\"], [\"-nt\"], [\"-o\"], [\"-ot\"], [\"<\"], [\"=\"], [\"==\"], [\">\"]"},
		{[]string{"a", "b"}, "ERROR: error at 1: expected one of EOF, [\"!=\"], [\"-a\"], [\"-ef\"], [\"-eq\"], [\"-ge\"], [\"-gt\"], [\"-le\"], [\"-lt\"], [\"-ne\"], [\"-nt\"], [\"-o\"], [\"-ot\"], [\"<\"], [\"=\"], [\"==\"], [\">\"]"},
		{[]string{"a", "b", "c"}, "ERROR: error at 1: expected one of EOF, [\"!=\"], [\"-a\"], [\"-ef\"], [\"-eq\"], [\"-ge\"], [\"-gt\"], [\"-le\"], [\"-lt\"], [\"-ne\"], [\"-nt\"], [\"-o\"], [\"-ot\"], [\"<\"], [\"=\"], [\"==\"], [\">\"]"},
		{[]string{"!", "(", "x", "y"}, "ERROR: error at 3: expected one of [\"!=\"], [\")\"], [\"-a\"], [\"-ef\"], [\"-eq\"], [\"-ge\"], [\"-gt\"], [\"-le\"], [\"-lt\"], [\"-ne\"], [\"-nt\"], [\"-o\"], [\"-ot\"], [\"<\"], [\"=\"], [\"==\"], [\">\"]"},
		{[]string{"-f", "-a"}, "-f -a"},
		{[]string{"x", "-gt"}, "ERROR: error at 2: expected [right]"},
		{[]string{"(", "(", "a", ")", ")"}, "( ( a ) )"},
		{[]string{"a", "-a", "b", "-o", "c", "-a", "d"}, "a -a b -o c -a d"},
		{[]string{"!", "!", "!", "x", "y"}, "ERROR: error at 4: expected one of EOF, [\"!=\"], [\"-a\"], [\"-ef\"], [\"-eq\"], [\"-ge\"], [\"-gt\"], [\"-le\"], [\"-lt\"], [\"-ne\"], [\"-nt\"], [\"-o\"], [\"-ot\"], [\"<\"], [\"=\"], [\"==\"], [\">\"]"},
	}
	for _, tt := range tests {
		e, err := ParseTestCommand(tt.args)
		var got string
		if err != nil {
			if _, ok := err.(TestCommandParseError); !ok {
				t.Errorf("%q: the error %T is not a TestCommandParseError", tt.args, err)
			}
			got = "ERROR: " + err.Error()
		} else {
			got = e.String()
		}
		if got != tt.want {
			t.Errorf("%q:\n got %q\nwant %q", tt.args, got, tt.want)
		}
	}
}
