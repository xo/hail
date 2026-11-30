package expand

// The errors of expansion. Each Error method returns the text that bash
// prints after its prefix, such as "bash: line 1: ".
//
// An [*UnsetError] and a [*ParameterError] end a shell that is not
// interactive, as in bash. In the POSIX mode, a [*BadSubstitutionError]
// and an [*ArithExpansionError] do too, outside a redirection. Each other
// error abandons the command that runs, and the shell goes on with the
// next one.

// UnsetError is the error of a parameter that is not set, when set -u is on.
type UnsetError struct {
	// Name is the name of the parameter, such as "x" or "a[1]".
	Name string
}

// Error returns the text that bash prints, such as "x: unbound variable".
func (e *UnsetError) Error() string {
	return e.Name + ": unbound variable"
}

// ParameterError is the error of ${x:?message} and ${x?message}.
type ParameterError struct {
	// Name is the name of the parameter.
	Name string
	// Message is the expanded message.
	Message string
	// HasMessage is true when the expression has a message, as in
	// ${x:?message}, even when it expands to "". Without one, the error
	// has the message of bash.
	HasMessage bool
	// Null is true for ${x:?}, which also fails on an empty value.
	Null bool
}

// Error returns the text that bash prints, such as "x: parameter null or
// not set".
func (e *ParameterError) Error() string {
	switch {
	case e.HasMessage:
		return e.Name + ": " + e.Message
	case e.Null:
		return e.Name + ": parameter null or not set"
	}
	return e.Name + ": parameter not set"
}

// BadSubstitutionError is the error of a word that does not parse.
type BadSubstitutionError struct {
	// Text is the text of the word.
	Text string
}

// Error returns the text that bash prints, such as "${x!}: bad
// substitution".
func (e *BadSubstitutionError) Error() string {
	return e.Text + ": bad substitution"
}

// UnclosedSubstError is the error of a text with a $( that no ")" closes,
// in a text that bash reads only when it expands it: the body of a
// here-document, or the word of ${x+word} in double quotes, where a single
// quote is text. bash then parses the command after the $(, and reports
// the syntax error that its parser finds there. The shell does so too, and
// reports a bad substitution of Text when the parser finds none.
type UnclosedSubstError struct {
	// Text is the text that holds the $(.
	Text string
	// Command is the rest of Text after the $(.
	Command string
}

// Error returns the text of the bad substitution.
func (e *UnclosedSubstError) Error() string {
	return e.Text + ": bad substitution"
}

// UnsupportedError is the error of an expansion that hail does not give
// yet, or that the [Config] of the expansion does not give, such as a
// command substitution without [Config.Subst].
type UnsupportedError struct {
	// Text is the text of the expansion in the word.
	Text string
	// What names the kind of expansion, such as "command substitution".
	What string
}

// Error returns the text that the shell prints after its prefix.
func (e *UnsupportedError) Error() string {
	return e.Text + ": hail does not support " + e.What + " yet"
}

// ArithNameError is an error of the arithmetic of the offset or the length
// in ${x:offset:length}. bash names the parameter before the message of the
// arithmetic, as in "x: 1+: arithmetic syntax error".
type ArithNameError struct {
	// Name is the parameter, as written: x, a[1], a[@], 1 or @.
	Name string
	// Err is the error of the arithmetic.
	Err error
}

// Error returns the name and the message of the arithmetic.
func (e *ArithNameError) Error() string {
	return e.Name + ": " + e.Err.Error()
}

// Unwrap returns the error of the arithmetic.
func (e *ArithNameError) Unwrap() error {
	return e.Err
}

// ArithExpansionError is an error of the arithmetic of $((expression)) or
// $[expression]. In the POSIX mode, it ends a shell that is not
// interactive, as a [*BadSubstitutionError] does.
type ArithExpansionError struct {
	// Err is the error of the arithmetic.
	Err error
}

// Error returns the message of the arithmetic.
func (e *ArithExpansionError) Error() string {
	return e.Err.Error()
}

// Unwrap returns the error of the arithmetic.
func (e *ArithExpansionError) Unwrap() error {
	return e.Err
}

// MessageError is an error whose text is all of its message, such as
// "$1: cannot assign in this way" or "a b: invalid variable name".
type MessageError struct {
	// Msg is the message.
	Msg string
}

// Error returns the message.
func (e *MessageError) Error() string {
	return e.Msg
}

// NoMatchError is the error of a pattern that matches no file, when shopt
// failglob is on.
type NoMatchError struct {
	// Pattern is the text of the field.
	Pattern string
}

// Error returns the text that bash prints, such as "no match: *.c".
func (e *NoMatchError) Error() string {
	return "no match: " + e.Pattern
}
