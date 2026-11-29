package compat

import (
	"strconv"
	"testing"
)

// TestReadable checks the port of make_expectrl_output_readable against
// the tests of brush-test-harness and of strip-ansi-escapes, and against the
// states of the parser of vte.
func TestReadable(t *testing.T) {
	t.Parallel()
	tests := []struct {
		in, want string
	}{
		// From util.rs of brush-test-harness.
		{"PS1='test\\$ '\n", "PS1='test\\$ '\n"},
		{"\x1b[31mred\x1b[0m", "red"},
		// From strip-ansi-escapes.
		{"\x1b[m\x1b[m\x1b[32m\x1b[1m    Finished\x1b[m dev [unoptimized + debuginfo] target(s) in 0.0 secs",
			"    Finished dev [unoptimized + debuginfo] target(s) in 0.0 secs"},
		{"foo\nbar\n", "foo\nbar\n"},
		// Of the control characters, only a line feed stays.
		{"a\r\nb\tc\bd\x07e", "a\nbcde"},
		// DEL is printed, as vte prints it in the ground state.
		{"a\x7fb", "a\x7fb"},
		// A C1 control character, written in UTF-8, is executed.
		{"a\u0085b", "ab"},
		// Sequences of the terminal: bracketed paste, a title ended by BEL
		// and by ST, a DCS string, and an SOS string.
		{"\x1b[?2004htest$ \x1b[?2004l", "test$ "},
		{"\x1b]0;title\x07after", "after"},
		{"\x1b]0;title\x1b\\after", "after"},
		{"\x1bPq#0;1\x1b\\after", "after"},
		{"\x1bXsos\x1b\\after", "after"},
		// A line feed inside a CSI sequence is executed. The sequence then
		// ends at the next final byte.
		{"\x1b[\nxy", "\ny"},
		// CAN ends a sequence.
		{"\x1b[12\x18z", "z"},
		// After ESC, bytes from 0x80 are skipped.
		{"\x1bé!xy", "y"},
		// Each bad sequence of UTF-8 is one U+FFFD, as in Rust.
		{"a\xffb", "a�b"},
		{"\xff\xfe", "��"},
		{"\xe2\x82X", "�X"},
		{"end\xe2\x82", "end�"},
		// The byte 0x9c, inside U+1F71C, ends a DCS string. The rest of
		// that character is a lone C1 byte in the ground state, which is
		// executed.
		{"\x1bPq\U0001F71Cz", "z"},
	}
	for _, tt := range tests {
		if got := string(Readable([]byte(tt.in))); got != tt.want {
			t.Errorf("Readable(%s) = %s, want %s", strconv.Quote(tt.in), strconv.Quote(got), strconv.Quote(tt.want))
		}
	}
}
