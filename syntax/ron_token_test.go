package syntax

// This file ports src/tokenizer.rs of brush-parser.

// tokenizerResult is the value that the snapshot tests of the tokenizer of
// brush-parser hold: the input, and the tokens of the input.
type tokenizerResult struct {
	input  string
	result []Token
}

// ron writes the result as a TokenizerResult of brush-parser.
func (tr tokenizerResult) ron(r *ron) {
	r.strct("TokenizerResult",
		field{"input", func() { r.str(tr.input) }},
		field{"result", func() {
			r.seq(len(tr.result), func(i int) {
				// Each kind of token has a method ron.
				tr.result[i].(interface{ ron(r *ron) }).ron(r)
			})
		}},
	)
}

// ron writes the token as Operator(text, span).
func (t OperatorToken) ron(r *ron) {
	r.tuple("Operator", func() { r.str(t.Text) }, func() { r.span(t.Span) })
}

// ron writes the token as Word(text, span).
func (t WordToken) ron(r *ron) {
	r.tuple("Word", func() { r.str(t.Text) }, func() { r.span(t.Span) })
}
