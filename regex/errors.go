package regex

// Error is an expression that does not compile, with the message of glibc.
type Error struct {
	// Msg is the message, such as "Unmatched ( or \(".
	Msg string
}

// Error returns the message.
func (e *Error) Error() string {
	return e.Msg
}

// The errors of regcomp, with the messages of glibc.
var (
	errInvalid         = &Error{Msg: "Invalid regular expression"}
	errBadRpt          = &Error{Msg: "Invalid preceding regular expression"}
	errBadBR           = &Error{Msg: `Invalid content of \{\}`}
	errEBrace          = &Error{Msg: `Unmatched \{`}
	errEParen          = &Error{Msg: `Unmatched ( or \(`}
	errUnmatchedRparen = &Error{Msg: `Unmatched ) or \)`}
	errEEscape         = &Error{Msg: "Trailing backslash"}
	errESubreg         = &Error{Msg: "Invalid back reference"}
	errECtype          = &Error{Msg: "Invalid character class name"}
	errECollate        = &Error{Msg: "Invalid collation character"}
	errEBrack          = &Error{Msg: "Unmatched [, [^, [:, [., or [="}
	errERange          = &Error{Msg: "Invalid range end"}
	errESize           = &Error{Msg: "Regular expression too big"}
	errESpace          = &Error{Msg: "Memory exhausted"}
)
