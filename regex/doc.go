// Package regex compiles and matches the regular expressions of POSIX,
// basic (BRE) and extended (ERE), with the extensions of GNU and with back
// references, as regcomp and regexec of glibc read them (W93). A match is
// the leftmost one, and of those the longest, as POSIX asks. A fault gives
// the message of glibc, such as "Unmatched ( or \(".
//
// The package regexp of Go has no back references. An expression without
// them, and without the word assertions of [Word], matches through the
// package regexp, which runs in linear time. Any other expression matches
// through a matcher of this package. Without a back reference, it tries each
// instruction at each place of the text once.
//
// Outside a locale of UTF-8, each byte is one character, as in the C
// locale of glibc. In a locale of UTF-8, a character is a character of
// UTF-8.
//
// A back reference can make a search take time that doubles with each
// character. The matcher avoids most of that: it looks first for the texts
// that each match holds, it leaves the places from which the rest of the
// expression cannot match, and it keeps the states that failed. Some
// searches stay slow, so each one has a limit of steps, which
// [Regexp.Limit] and [Options] change. A search that passes its limit gives
// the error [ErrLimit], and never the answer that there is no match. The
// limit counts work, and not time, so a search ends the same way on every
// computer. A search takes about 600 MB of memory at most, and most
// searches take less than 10 MB.
//
// The package is a module of its own, as the package pattern is (D86), so
// that other programs can use it without the rest of hail. It is under the
// MIT license, as all of hail is. It ports no code of glibc.
package regex
