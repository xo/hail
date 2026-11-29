// Package syntax reads the text of a bash script into an abstract syntax
// tree. The tree is the input of the interpreter of hail.
//
// The package is a port of the crate brush-parser of brush, at the release
// that docs/PORT.md pins. brush is under the MIT license, and LICENSE.brush
// holds its notice. Each file names the file of brush-parser that it ports.
//
// The package holds the tokenizer, the parser, the tree, the parser of the
// parts of a word, and the parser of the expressions of test. It answers
// whether a text is complete, incomplete or wrong, so that the prompt can ask
// for more input with PS2 (D5).
//
// The package departs from brush in a few places, as docs/PORT.md says.
// [Reader] reads a program one complete command at a time, as bash does,
// where brush-parser reads the whole program first (W28). With
// [ParserOptions.Aliases], the tokenizer expands an alias while it reads,
// as bash does, where brush expands one when it runs a simple command
// (W24). The parser keeps the result of one rule of arithmetic for each
// token, so that a run of "(" does not take exponential time (W25). The
// parser of words reads ${!}, ${x~} and ${x~~} as bash does, reads a ${...}
// that matches no form as a [WordPieceBadSubstitution], reads [k]+=v in the
// value of an array as an element that adds. The tokenizer ends a
// here-document whose tag is written as $'...' or $"..." at the tag that
// bash uses (W29).
package syntax
