package interp

// This file follows src/regex.rs of brush-core: the regular expressions of
// =~ in [[ ]].
//
// bash compiles the right side of =~ with regcomp of the C library, as an
// extended regular expression (ERE) of POSIX. hail compiles it with the
// package regex (W93), which matches leftmost longest, takes back
// references, and reports the faults of the GNU C library with its
// messages.

import (
	"github.com/xo/hail/regex"
)

// compileRegex compiles the extended regular expression re. With nocase,
// a letter matches in either case, as shopt nocasematch asks. A "." matches
// a new line, and "^" and "$" match only at the ends of the text, as in
// regcomp without REG_NEWLINE. With utf8, the expression and the text are
// UTF-8, and a class such as [:alpha:] also holds the letters that are not
// ASCII, as in a UTF-8 locale.
func compileRegex(re string, nocase, utf8 bool) (*regex.Regexp, error) {
	flags := regex.Extended
	if nocase {
		flags |= regex.ICase
	}
	if utf8 {
		flags |= regex.UTF8
	}
	return regex.Compile(re, flags)
}
