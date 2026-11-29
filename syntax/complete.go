package syntax

// This file ports src/completeness.rs of brush-interactive.
//
// brush answers a yes or a no: whether the shell must read more input
// before it runs the text. hail answers complete, incomplete or invalid, as
// D5 asks. Incomplete is the yes of brush. Complete and invalid are its no.
// The function of brush that takes the lock of the shell is not ported. The
// caller gives the options of the parser instead.

import (
	"strconv"
	"strings"
)

// InputStatus is the answer of CheckInput: whether a text is a whole
// program, the start of one, or wrong.
type InputStatus int

// The answers of CheckInput.
const (
	// InputComplete is a text that parses. The shell can run it.
	InputComplete InputStatus = iota
	// InputIncomplete is a text that stops before the end of a command,
	// such as "if true" or a quote that is not closed. The shell reads
	// more input, and shows PS2.
	InputIncomplete
	// InputInvalid is a text with a syntax error that more input cannot
	// correct, such as "echo ;;". The shell reports the error.
	InputInvalid
)

// String returns the name of the status.
func (s InputStatus) String() string {
	switch s {
	case InputComplete:
		return "complete"
	case InputIncomplete:
		return "incomplete"
	case InputInvalid:
		return "invalid"
	}
	return "InputStatus(" + strconv.Itoa(int(s)) + ")"
}

// CheckInput tells whether input, the text that the shell has read so far,
// is complete, incomplete or invalid. It ports needs_more_input_locked.
//
// The text is incomplete when the tokenizer stops in a token, such as in a
// quote or a here-document that is not closed, or when the parser stops at
// the end of the text in a command. The text is also incomplete when it
// parses but ends with a backslash and a new line. The tokenizer drops such
// a line continuation at the end of the text. A syntax error at a token is
// invalid, because more text after the token cannot correct it.
func CheckInput(input string, options ParserOptions) InputStatus {
	_, err := NewParser(strings.NewReader(input), options).ParseProgram()
	switch err := err.(type) {
	case nil:
		if endsWithLineContinuation(input, options) {
			return InputIncomplete
		}
		return InputComplete
	case ErrTokenizing:
		if err.Inner.IsIncomplete() {
			return InputIncomplete
		}
		return InputInvalid
	case ErrParsingAtEndOfInput:
		return InputIncomplete
	}
	return InputInvalid
}

// endsWithLineContinuation returns true if input ends with a backslash and
// a new line that continue the line. It parses the text again without the
// new line. Only a backslash that escapes the new line leaves that text
// incomplete, such as with an escape at its end, or with the body of a
// here-document that does not end.
func endsWithLineContinuation(input string, options ParserOptions) bool {
	truncated, ok := strings.CutSuffix(input, "\n")
	if !ok || !strings.HasSuffix(truncated, "\\") {
		return false
	}
	_, err := NewParser(strings.NewReader(truncated), options).ParseProgram()
	e, ok := err.(ErrTokenizing)
	return ok && e.Inner.IsIncomplete()
}
