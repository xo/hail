// Package regex compiles and matches the regular expressions of POSIX,
// basic (BRE) and extended (ERE), with the extensions of GNU and with back
// references, as regcomp and regexec of glibc read them (W93). A match is
// the leftmost one, and of those the longest, as POSIX asks. A fault gives
// the message of glibc, such as "Unmatched ( or \(".
//
// The package regexp of Go has no back references. An expression without
// them, and without the word assertions of [Word], matches through the
// package regexp, which runs in linear time. Any other expression matches
// through a backtracking matcher of this package.
//
// Outside a locale of UTF-8, each byte is one character, as in the C
// locale of glibc. In a locale of UTF-8, a character is a character of
// UTF-8.
//
// A back reference can make a search take time that doubles with each
// character. [Regexp.Search] gives an error when it passes a limit of
// steps. The other searches stop at a limit too, and give no error.
//
// The package is a module of its own, as the package pattern is (D86), so
// that other programs can use it without the rest of hail. It is under the
// MIT license, as all of hail is. It ports no code of glibc.
package regex
