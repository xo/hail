// Package pattern matches the patterns of the shell, and expands a pattern
// into the names of files.
//
// A pattern is the text of a case item, of the right side of == in [[ ]],
// of the pattern in ${x#pattern} and its kin, and of a word that names
// files, such as *.go. In a pattern, "*" matches any text, "?" matches one
// character, and a bracket expression such as [a-z] or [[:digit:]] matches
// one character of a set. A backslash makes the character after it match
// only itself. With [ExtGlob], the forms ?(a|b), *(a|b), +(a|b), @(a|b) and
// !(a|b) match zero or one, zero or more, one or more, exactly one, or none
// of the patterns in the parentheses.
//
// The package ports the patterns of brush-parser and brush-core, in
// pattern.rs and patterns.rs. brush turns a pattern into a regular
// expression. This package does not, as docs/DESIGN.md says: it matches
// a pattern by hand, on bytes, as bash does in the C locale. With [UTF8],
// it matches characters of UTF-8, as bash does in a UTF-8 locale, unless
// the pattern or the text is not valid UTF-8. With [Big5], it matches
// characters of Big5, as bash does in a locale such as zh_TW.big5, and
// [DecodeRune], [AppendRune] and their kin read and write them. A pattern
// never fails to compile. Text that starts no valid form, such as a "[" with no "]",
// matches itself, as in bash.
//
// The matcher keeps the set of the offsets in the text that the pattern so
// far can reach, and takes each part of the pattern in turn. So the time is
// bounded by the length of the pattern times the square of the length of
// the text, and no pattern takes exponential time.
//
// With [PathName] or [Period], Match follows strmatch of bash with
// FNM_PATHNAME or FNM_PERIOD. Those rules depend on the order in which
// bash tries the parts of a pattern, so a port of the steps of bash
// matches such a pattern. It keeps the result of each step once a match
// takes many steps, and so its time is bounded too.
//
// [MatchHistIgnore] matches a line against the patterns of HISTIGNORE, as
// bash does before it adds a line to the history.
//
// The package is a module of its own, which needs only the standard
// library, so that a program other than hail, such as the line editor
// rline, can match the patterns of bash with it (D40). Package glob of hail
// expands a pattern into the names of files.
package pattern
