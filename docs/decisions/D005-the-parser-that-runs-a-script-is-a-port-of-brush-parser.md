# D5. The parser that runs a script is a port of brush-parser

Status: Decided. Amended by D26.

The parser that runs a script is a recursive descent parser written by hand in
Go, ported from brush-parser. transit parses text in the editor to color it
and to find the context for completion. transit runs nothing.

Gemini, DeepSeek and Astra each proposed this on 2026-11-28. A tree-sitter
grammar builds a tree for any text, and cannot stop where bash stops. bash
expands an alias while it reads, reads a here-document after the line that
names it, and reads a pattern by the value of `extglob` at that moment. A
parser that runs a script must do each of these.

A word in the AST is a list of parts, each with its span in the source and
its raw text. D26 changed this on 2026-11-28: a word holds its text, and
expansion reads its parts. Expansion returns fields that remember which bytes
came from a quote. The inside of an arithmetic expansion is parsed when it
runs.

The parser answers complete, incomplete or wrong for the text that it has.
The REPL shows `PS2` only for incomplete text.

[DESIGN.md](../DESIGN.md) holds the reasons, and what each model said.

The maintainer confirmed this decision on 2026-11-28.
