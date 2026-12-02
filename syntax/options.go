package syntax

// This file ports ParserOptions of src/parser/mod.rs of brush-parser.
//
// The field parser_impl of brush is not ported. It picks one of the two
// parsers of brush, and hail has one parser only. The field Aliases is an
// addition of hail (W24).

// ParserOptions holds the options of the parser. The parser of words uses
// them too.
type ParserOptions struct {
	// EnableExtendedGlobbing enables the extended glob patterns (extglob).
	EnableExtendedGlobbing bool
	// PosixMode enables the POSIX mode.
	PosixMode bool
	// ShMode enables the emulation of sh. It turns off the syntax that sh
	// does not have, such as ${!name} and ${name[@]}.
	ShMode bool
	// TildeExpansionAtWordStart expands a tilde at the start of a word.
	TildeExpansionAtWordStart bool
	// TildeExpansionAfterColon expands a tilde that comes after a colon.
	TildeExpansionAfterColon bool
	// Big5 reads the characters of Big5, as bash does in a Big5 locale,
	// and not of UTF-8. brush has no such option.
	Big5 bool

	// Aliases returns the text of the alias name, and whether name is an
	// alias. When it is not nil, the parser of a program expands aliases
	// while it reads, as bash does with shopt expand_aliases on. brush has
	// no such option. It expands an alias when it runs a simple command.
	// The parsers of words, of parts of words and of tokens ignore it.
	Aliases func(name string) (string, bool)
	// NoDollarQuotes reads $'...' and $"..." as a "$" and a quoted string,
	// as bash reads the words in the body of a here-document and in a
	// prompt, which it parses only when it expands them. brush has no such
	// option.
	NoDollarQuotes bool
}

// DefaultParserOptions returns the options that brush uses when the caller
// gives none: extended glob patterns on, the POSIX mode and the sh mode off,
// and the expansion of a tilde at the start of a word only.
func DefaultParserOptions() ParserOptions {
	return ParserOptions{
		EnableExtendedGlobbing:    true,
		PosixMode:                 false,
		ShMode:                    false,
		TildeExpansionAtWordStart: true,
		TildeExpansionAfterColon:  false,
	}
}

// TokenizerOptions returns the options of the tokenizer that the parser
// options give.
func (o ParserOptions) TokenizerOptions() TokenizerOptions {
	return TokenizerOptions{
		EnableExtendedGlobbing: o.EnableExtendedGlobbing,
		PosixMode:              o.PosixMode,
		ShMode:                 o.ShMode,
		Big5:                   o.Big5,
	}
}
