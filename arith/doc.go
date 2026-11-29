// Package arith evaluates the arithmetic of the shell: $((...)), $[...],
// ((...)), the arithmetic for loop, let, the index of an array, the offset
// and the length of ${x:offset:length}, and the value of a variable with
// the integer attribute.
//
// Arithmetic works on 64-bit integers that wrap on overflow, as in bash.
// A number is decimal, octal after a "0", hexadecimal after "0x", or in
// any base from 2 to 64 as base#digits. A variable that holds text is
// evaluated in turn as an expression, so x='1+2' gives $((x*2)) the value
// 6. A variable that is not set, or that is empty, is 0.
//
// # Why the package evaluates as it parses
//
// The package ports src/arithmetic.rs of brush-parser and of brush-core.
// brush parses an expression into a tree and then evaluates the tree.
// This package evaluates the expression while it reads it, as bash does.
// So the errors come in the order that bash finds them, such as a division
// by zero before a fault in the syntax after it, and each error names the
// token where bash stops, in the "(error token is ...)" part of the message
// that bash prints. The operators && and || and ?: read the part that they
// skip without evaluating it, as bash does, so $((0 && 1/0)) is 0. The
// tree types of package syntax, such as syntax.ArithmeticExpr, are not
// used.
package arith
