// Package expand expands the words of a command: it turns the text of a word
// into the fields that the command gets.
//
// Expansion reads the parts of each word with [syntax.ParseWord] when it
// expands the word, as D26 says, and not when the parser reads the script.
// So a fault in a word is found when the command runs, as bash finds it.
//
// # The order of the steps
//
// [Fields] takes the steps in the order of bash. Brace expansion comes
// first, on the text of the word. Then tilde expansion, parameter expansion
// and arithmetic expansion run on each word that it gives. The result is
// split into fields on the characters of IFS, each field with a pattern
// goes through filename expansion, and quotes are removed. The value of an
// assignment, a here-string and the word of a case command take the same
// steps without brace expansion, field splitting and filename expansion.
//
// The result of an expansion is a list of chunks. A chunk remembers whether
// its text came from a quote, which keeps it from field splitting and from
// filename expansion, and whether it came from an unquoted expansion, which
// field splitting splits. A break between two chunks separates two fields,
// as between the parameters of "$@".
//
// # Parameter expansion
//
// Each form of ${...} works: defaults and alternatives, assignment, the
// error of ${x:?}, length, substrings, the removal of a prefix or a suffix,
// replacement, case changes, the transformations of ${x@op}, indirection,
// the names of variables and the keys of arrays, and ${x~} and ${x~~},
// which bash has and does not document. A ${...} that bash cannot read is a
// [syntax.WordPieceBadSubstitution], and expansion reports a bad
// substitution when it reaches it, as bash does.
//
// Patterns are those of package pattern, and arithmetic is that of package
// arith. The shell gives the variables through [Env], and an array through
// [Var].
//
// # Command substitution
//
// The shell runs the command of a command substitution through
// [Config.Subst], and expansion takes the output that it returns. Output
// outside double quotes is split into fields, as the value of a parameter
// is. Process substitution is not a part of a word in the tree, so the
// shell gives it without this package.
//
// # What this package does not do
//
// ${x@P} expands only the escapes of a
// prompt that need no terminal and no clock, until W10 expands prompts. ~N
// reads the directory stack of an Env that is a [DirStack]. Length and
// patterns work on bytes, as in the C locale.
package expand
