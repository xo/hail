package syntax

// This file ports src/word.rs of brush-parser.

import (
	"errors"
	"math"
	"strings"
	"testing"
)

// wordSnapshotPrefix is the start of the names of the snapshots of the
// tests of the parser of words.
const wordSnapshotPrefix = "brush_parser__word__tests__"

// mustParseWord parses word with the default options, and fails the test on
// an error.
func mustParseWord(t *testing.T, word string) []WordPieceWithSource {
	t.Helper()
	pieces, err := ParseWord(word, DefaultParserOptions())
	if err != nil {
		t.Fatalf("parsing %q: %v", word, err)
	}
	return pieces
}

// matchWordSnapshot parses word and compares the result with the snapshot
// name, as test_parse and assert_ron_snapshot do in brush.
func matchWordSnapshot(t *testing.T, name, word string) {
	t.Helper()
	r := &ron{}
	parseTestResults{input: word, result: mustParseWord(t, word)}.ron(r)
	matchSnapshot(t, wordSnapshotPrefix+name, r.String())
}

// ronOf returns what the method ron of v writes.
func ronOf(v ronWriter) string {
	r := &ron{}
	v.ron(r)
	return r.String()
}

// wordPiecesRON returns the pieces as a RON sequence, so that two lists of
// pieces can be compared with no reflection.
func wordPiecesRON(pieces []WordPiece) string {
	r := &ron{}
	r.seq(len(pieces), func(i int) { r.node(pieces[i]) })
	return r.String()
}

// pieceValues returns the piece of each item.
func pieceValues(pieces []WordPieceWithSource) []WordPiece {
	values := make([]WordPiece, len(pieces))
	for i, p := range pieces {
		values[i] = p.Piece
	}
	return values
}

// quotedText parses text as double-quoted text of the kind, and returns the
// pieces.
func quotedText(t *testing.T, text string, kind DoubleQuotedTextKind) []WordPiece {
	t.Helper()
	pieces, err := ParseDoubleQuotedText(text, kind, DefaultParserOptions())
	if err != nil {
		t.Fatalf("parsing %q as %v: %v", text, kind, err)
	}
	return pieceValues(pieces)
}

// textPiece returns a WordPieceText.
func textPiece(s string) WordPiece { return &WordPieceText{Text: s} }

// escapePiece returns a WordPieceEscapeSequence.
func escapePiece(s string) WordPiece { return &WordPieceEscapeSequence{Text: s} }

// matchPieces fails the test when got and want differ.
func matchPieces(t *testing.T, input string, got []WordPiece, want ...WordPiece) {
	t.Helper()
	if g, w := wordPiecesRON(got), wordPiecesRON(want); g != w {
		t.Errorf("for %q:\n got: %s\nwant: %s", input, g, w)
	}
}

// onlyArithmeticExpression returns the expression of pieces when pieces
// hold one arithmetic expansion, and false when they do not.
func onlyArithmeticExpression(pieces []WordPieceWithSource) (string, bool) {
	if len(pieces) != 1 {
		return "", false
	}
	e, ok := pieces[0].Piece.(*WordPieceArithmeticExpression)
	if !ok {
		return "", false
	}
	return e.Expr.Value, true
}

func TestParseAnsiCQuotedText(t *testing.T) {
	t.Parallel()
	matchWordSnapshot(t, "parse_ansi_c_quoted_text", `$'hi\nthere\t'`)
}

func TestParseAnsiCQuotedEscapeSeq(t *testing.T) {
	t.Parallel()
	matchWordSnapshot(t, "parse_ansi_c_quoted_escape_seq", `$'\\'`)
}

func TestParseTildeWithOutOfRangeDirStackIndex(t *testing.T) {
	t.Parallel()
	// The index in the directory stack was unwrapped, so a run of digits too
	// large for the index made the parser panic. It falls through to the
	// name of a user, as in bash. ~N and ~-N fall through to the name of a
	// user. ~+N cannot, because "+" cannot be in the name of a user, so it
	// is text.
	for _, tt := range []struct {
		word string
		user bool
	}{
		{"~99999999999999999999", true},
		{"~-99999999999999999999", true},
		{"~+99999999999999999999", false},
	} {
		pieces := mustParseWord(t, tt.word)
		if len(pieces) != 1 {
			t.Errorf("for %q: got %d pieces, want 1", tt.word, len(pieces))
			continue
		}
		if tt.user {
			te, ok := pieces[0].Piece.(*WordPieceTildeExpansion)
			if !ok {
				t.Errorf("for %q: got %s, want a tilde expansion", tt.word, ronOf(pieces[0]))
				continue
			}
			if _, ok := te.Expr.(*TildeExprUserHome); !ok {
				t.Errorf("for %q: got %s, want UserHome", tt.word, ronOf(pieces[0]))
			}
		} else if _, ok := pieces[0].Piece.(*WordPieceText); !ok {
			t.Errorf("for %q: got %s, want Text", tt.word, ronOf(pieces[0]))
		}
	}
}

func TestParseTildeWithInRangeDirStackIndex(t *testing.T) {
	t.Parallel()
	pieces := mustParseWord(t, "~+2")
	if len(pieces) != 1 {
		t.Fatalf("got %d pieces, want 1", len(pieces))
	}
	te, ok := pieces[0].Piece.(*WordPieceTildeExpansion)
	if !ok {
		t.Fatalf("got %s, want a tilde expansion", ronOf(pieces[0]))
	}
	if e, ok := te.Expr.(*TildeExprNthDirFromTopOfDirStack); !ok || e.N != 2 {
		t.Errorf("got %s, want NthDirFromTopOfDirStack with n 2", ronOf(pieces[0]))
	}
}

func TestParseTildeAfterColon(t *testing.T) {
	t.Parallel()
	options := DefaultParserOptions()
	options.TildeExpansionAfterColon = true
	pieces, err := ParseWord("a:~", options)
	if err != nil {
		t.Fatal(err)
	}
	// The pieces are Text("a:") and TildeExpansion(Home).
	if len(pieces) != 2 {
		t.Fatalf("got %d pieces, want 2", len(pieces))
	}
	if _, ok := pieces[0].Piece.(*WordPieceText); !ok {
		t.Errorf("got %s, want Text", ronOf(pieces[0]))
	}
	if _, ok := pieces[1].Piece.(*WordPieceTildeExpansion); !ok {
		t.Errorf("got %s, want TildeExpansion", ronOf(pieces[1]))
	}
}

func TestParseDoubleQuotedText(t *testing.T) {
	t.Parallel()
	matchWordSnapshot(t, "parse_double_quoted_text", `"a ${b} c"`)
}

func TestParseGettextDoubleQuotedText(t *testing.T) {
	t.Parallel()
	matchWordSnapshot(t, "parse_gettext_double_quoted_text", `$"a ${b} c"`)
}

func TestParseCommandSubstitution(t *testing.T) {
	t.Parallel()
	if _, loc := runWordRule("$(echo hi)", DefaultParserOptions(), (*wordParser).commandSubstitution); loc != nil {
		t.Fatal(loc)
	}
	matchWordSnapshot(t, "parse_command_substitution", "$(echo hi)")
}

func TestParseCommandSubstitutionWithEmbeddedQuotes(t *testing.T) {
	t.Parallel()
	if _, loc := runWordRule(`$(echo "hi")`, DefaultParserOptions(), (*wordParser).commandSubstitution); loc != nil {
		t.Fatal(loc)
	}
	matchWordSnapshot(t, "parse_command_substitution_with_embedded_quotes", `$(echo "hi")`)
}

func TestParseCommandSubstitutionWithMultibyteChars(t *testing.T) {
	t.Parallel()
	matchWordSnapshot(t, "parse_command_substitution_with_multibyte_chars", "é$(echo “ü”)ñ")
}

func TestParseCommandSubstitutionWithEmbeddedExtglob(t *testing.T) {
	t.Parallel()
	matchWordSnapshot(t, "parse_command_substitution_with_embedded_extglob", "$(echo !(x))")
}

func TestParseCommandSubWithUnbalancedSingleQuote(t *testing.T) {
	t.Parallel()
	matchWordSnapshot(t, "parse_command_sub_with_unbalanced_single_quote", "\"$(cat <<'EOF'\nit's here\nEOF\n)\"")
}

func TestParseCommandSubWithUnbalancedBacktick(t *testing.T) {
	t.Parallel()
	matchWordSnapshot(t, "parse_command_sub_with_unbalanced_backtick", "\"$(cat <<'EOF'\na ` b\nEOF\n)\"")
}

func TestParseCommandSubWithBalancedDoubleQuotes(t *testing.T) {
	t.Parallel()
	matchWordSnapshot(t, "parse_command_sub_with_balanced_double_quotes", "\"$(cat <<'EOF'\n\"hello\"\nEOF\n)\"")
}

func TestParseCommandSubWithBalancedSingleQuotes(t *testing.T) {
	t.Parallel()
	matchWordSnapshot(t, "parse_command_sub_with_balanced_single_quotes", "\"$(cat <<'EOF'\n'hello'\nEOF\n)\"")
}

func TestParseCommandSubWithBalancedBackticks(t *testing.T) {
	t.Parallel()
	matchWordSnapshot(t, "parse_command_sub_with_balanced_backticks", "\"$(cat <<'EOF'\n`hello`\nEOF\n)\"")
}

func TestParseBackquotedCommand(t *testing.T) {
	t.Parallel()
	matchWordSnapshot(t, "parse_backquoted_command", "`echo hi`")
}

func TestParseBackquotedCommandInDoubleQuotes(t *testing.T) {
	t.Parallel()
	matchWordSnapshot(t, "parse_backquoted_command_in_double_quotes", "\"`echo hi`\"")
}

func TestParseBackquotedCommandEscapes(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ input, want string }{
		{"`printf \\\\2`", `printf \2`},
		{"`printf \\\\\\\\2`", `printf \\2`},
		{"`echo \\$x \\` \\\" \\a`", "echo $x ` \\\" \\a"},
		// A backslash left at the end of the command is escaped, to keep it
		// as text.
		{"`printf \\\\`", `printf \\`},
		{"`printf \\\\\\\\`", `printf \\`},
		{"`printf \\\\\\\\\\\\`", `printf \\\\`},
	} {
		pieces := mustParseWord(t, tt.input)
		if len(pieces) != 1 {
			t.Errorf("parsing %q: got %d pieces, want 1", tt.input, len(pieces))
			continue
		}
		c, ok := pieces[0].Piece.(*WordPieceBackquotedCommandSubstitution)
		if !ok || c.Command != tt.want {
			t.Errorf("parsing %q: got %s, want the command %q", tt.input, ronOf(pieces[0]), tt.want)
		}
	}
}

func TestParseExtglobWithEmbeddedParameter(t *testing.T) {
	t.Parallel()
	matchWordSnapshot(t, "parse_extglob_with_embedded_parameter", "+([$var])")
}

func TestParseArithmeticExpansion(t *testing.T) {
	t.Parallel()
	matchWordSnapshot(t, "parse_arithmetic_expansion", "$((0))")
}

func TestParseArithmeticExpansionWithParens(t *testing.T) {
	t.Parallel()
	matchWordSnapshot(t, "parse_arithmetic_expansion_with_parens", "$((((1+2)*3)))")
}

func TestParseArithmeticExpansionWithUnmatchedBrackets(t *testing.T) {
	t.Parallel()
	// An arithmetic expression that is not valid stays arithmetic. It does
	// not fall back to a command substitution.
	for _, expr := range []string{"echo unexpected [", "1[", "a[1", "[ ["} {
		word := "$((" + expr + "))"
		if got, ok := onlyArithmeticExpression(mustParseWord(t, word)); !ok || got != expr {
			t.Errorf("for %q: got %q, %v, want %q", word, got, ok, expr)
		}
	}
}

func TestParseArithmeticExpansionWithDeepBrackets(t *testing.T) {
	t.Parallel()
	// The brackets of the expression do not grow the stack of the parser of
	// words. The evaluation of the expression can reject it after its ends
	// are found.
	expr := strings.Repeat("[", 15_000) + "1" + strings.Repeat("]", 15_000)
	for _, delims := range [][2]string{{"$((", "))"}, {"$[", "]"}} {
		word := delims[0] + expr + delims[1]
		if got, ok := onlyArithmeticExpression(mustParseWord(t, word)); !ok || got != expr {
			t.Errorf("for %s...%s: got an expression of %d bytes, %v, want %d bytes", delims[0], delims[1], len(got), ok, len(expr))
		}
	}
}

func TestParseLegacyArithmeticExpansionWithArraySubscripts(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ word, expr string }{
		{"$[a[1]]", "a[1]"},
		{"$[ a[1] + 1 ]", " a[1] + 1 "},
		{"$[ a[ a[0] ] ]", " a[ a[0] ] "},
		{"$[ a[$[1]] + $(printf 2) ]", " a[$[1]] + $(printf 2) "},
		{"$[ 'é]' ]", " 'é]' "},
		{"$[ \\] ]", " \\] "},
	} {
		if got, ok := onlyArithmeticExpression(mustParseWord(t, tt.word)); !ok || got != tt.expr {
			t.Errorf("for %q: got %q, %v, want %q", tt.word, got, ok, tt.expr)
		}
	}
}

func TestParseMalformedExpansionsAsErrors(t *testing.T) {
	t.Parallel()
	// As in bash, a "$" before "(" or "[" always starts an expansion. If
	// none parses, the text is wrong, and it is not text.
	options := DefaultParserOptions()
	for _, word := range []string{"a$(echo", "\"$(echo\"", "$((1 +", "$[1 +", "\"a $[1 + b\""} {
		if _, err := ParseWord(word, options); err == nil {
			t.Errorf("for %q: got no error", word)
		}
	}
	for _, body := range []string{
		"a $(echo hi\n",
		"a $(echo 'b) c\n",
		"a $((1 + b\n",
		"a $[1 + b\n",
	} {
		if _, err := ParseHeredoc(body, options); err == nil {
			t.Errorf("for %q: got no error", body)
		}
	}
}

func TestParseMalformedExpansionsNestedInParameterExpansionsQuickly(t *testing.T) {
	t.Parallel()
	// Each ${...} can match about 20 forms of expression. Unless its parse
	// is kept, a failure in it, such as a $( that is not closed, is found
	// again by each form, which takes time exponential in the depth.
	options := DefaultParserOptions()
	nested := func(inner string) string {
		return strings.Repeat("${x:-", 30) + inner + strings.Repeat("}", 30) + "\n"
	}
	if _, err := ParseHeredoc(nested("$(echo"), options); err == nil {
		t.Error("for $(echo: got no error")
	}
	if _, err := ParseHeredoc(nested("$((1 +"), options); err == nil {
		t.Error("for $((1 +: got no error")
	}
	if _, err := ParseWord("\""+strings.TrimRight(nested("$[1"), " \t\n")+"\"", options); err == nil {
		t.Error("for $[1: got no error")
	}
}

func TestParseLoneDollarSignsAsText(t *testing.T) {
	t.Parallel()
	options := DefaultParserOptions()
	for _, word := range []string{"$", "a$", "$ b", "$%", "\"$\"", "\"a$ b\"", "\"$'x'\"", "${x}$"} {
		if _, err := ParseWord(word, options); err != nil {
			t.Errorf("for %q: %v", word, err)
		}
	}
	if _, err := ParseHeredoc("cost: $5 $ $% \"$'x'\" a$\n", options); err != nil {
		t.Error(err)
	}
}

func TestParseDoubleQuotedTextAsHeredocBody(t *testing.T) {
	t.Parallel()
	const kind = DoubleQuotedTextHereDoc

	// Quotes are text, and a backslash escapes only "$", "`" and "\".
	input := `a "b" 'c' \" \$ \z \\ $'d'`
	matchPieces(t, input, quotedText(t, input, kind),
		textPiece(`a "b" 'c' \" `),
		escapePiece(`\$`),
		textPiece(` \z `),
		escapePiece(`\\`),
		textPiece(" $'d'"),
	)
	matchPieces(t, "a\\\nb", quotedText(t, "a\\\nb", kind), textPiece("a\\\nb"))
	matchPieces(t, `a\}b`, quotedText(t, `a\}b`, kind), textPiece(`a\}b`))

	body := "a \"$x\" b\n"
	heredoc, err := ParseHeredoc(body, DefaultParserOptions())
	if err != nil {
		t.Fatal(err)
	}
	quoted, err := ParseDoubleQuotedText(body, kind, DefaultParserOptions())
	if err != nil {
		t.Fatal(err)
	}
	r1, r2 := &ron{}, &ron{}
	r1.pieces(heredoc)
	r2.pieces(quoted)
	if r1.String() != r2.String() {
		t.Errorf("ParseHeredoc gives:\n%s\nParseDoubleQuotedText gives:\n%s", r1, r2)
	}
}

func TestParseDoubleQuotedTextAsPrompt(t *testing.T) {
	t.Parallel()
	const kind = DoubleQuotedTextPrompt

	// \" is an escape, and a quote is still text.
	matchPieces(t, `a\"b"c`, quotedText(t, `a\"b"c`, kind),
		textPiece("a"), escapePiece(`\"`), textPiece(`b"c`))
	// \\ is split off first, so the quote after it is not escaped.
	matchPieces(t, `a\\"b`, quotedText(t, `a\\"b`, kind),
		textPiece("a"), escapePiece(`\\`), textPiece(`"b`))

	// A backslash and the new line after it give nothing.
	matchPieces(t, "a\\\nb", quotedText(t, "a\\\nb", kind), textPiece("a"), textPiece("b"))
	matchPieces(t, "\\\n", quotedText(t, "\\\n", kind))
	// An escaped backslash does not continue the line.
	matchPieces(t, "a\\\\\nb", quotedText(t, "a\\\\\nb", kind),
		textPiece("a"), escapePiece(`\\`), textPiece("\nb"))
}

func TestParseDoubleQuotedTextAsWordInHeredocOrPrompt(t *testing.T) {
	t.Parallel()
	const kind = DoubleQuotedTextWordInHereDocOrPrompt

	// The quotes of the word are removed.
	matchPieces(t, `a"b c"d`, quotedText(t, `a"b c"d`, kind),
		textPiece("a"), textPiece("b c"), textPiece("d"))
	matchPieces(t, `"it's"`, quotedText(t, `"it's"`, kind), textPiece("it's"))
	matchPieces(t, `""`, quotedText(t, `""`, kind))
	matchPieces(t, "", quotedText(t, "", kind))

	// Outside the quotes, a backslash also escapes '"' and "}". Between
	// them, it escapes any character.
	matchPieces(t, `a\zb\}c\"d`, quotedText(t, `a\zb\}c\"d`, kind),
		textPiece(`a\zb`),
		escapePiece(`\}`),
		textPiece("c"),
		escapePiece(`\"`),
		textPiece("d"),
	)
	matchPieces(t, `"a\zb\'c"`, quotedText(t, `"a\zb\'c"`, kind),
		textPiece("a"),
		escapePiece(`\z`),
		textPiece("b"),
		escapePiece(`\'`),
		textPiece("c"),
	)

	// A pair of quotes can hold expansions, and a pair that is not closed
	// runs to the end.
	pieces := quotedText(t, `x"a $y b"z`, kind)
	if len(pieces) != 5 {
		t.Fatalf("got %d pieces, want 5: %s", len(pieces), wordPiecesRON(pieces))
	}
	matchPieces(t, `x"a $y b"z`, pieces[1:2], textPiece("a "))
	if _, ok := pieces[2].(*WordPieceParameterExpansion); !ok {
		t.Errorf("got %s, want a parameter expansion", wordPiecesRON(pieces[2:3]))
	}
	matchPieces(t, `x"a $y b"z`, pieces[3:4], textPiece(" b"))
	matchPieces(t, `a"b`, quotedText(t, `a"b`, kind), textPiece("a"), textPiece("b"))

	// $'...' is text, as in the body.
	matchPieces(t, `a$'b\tc'd`, quotedText(t, `a$'b\tc'd`, kind), textPiece(`a$'b\tc'd`))
}

func TestParseDoubleQuotedTextAsWordInDoubleQuotes(t *testing.T) {
	t.Parallel()
	const kind = DoubleQuotedTextWordInDoubleQuotes

	// It is read as a word in a here-document, but $'...' and $"..." are
	// quotes.
	matchPieces(t, `a$'b\tc'd`, quotedText(t, `a$'b\tc'd`, kind),
		textPiece("a"),
		&WordPieceAnsiCQuotedText{Text: `b\tc`},
		textPiece("d"),
	)
	pieces := quotedText(t, `a$"b"c`, kind)
	if len(pieces) != 3 {
		t.Fatalf("got %d pieces, want 3: %s", len(pieces), wordPiecesRON(pieces))
	}
	if g, ok := pieces[1].(*WordPieceGettextDoubleQuotedSequence); !ok || len(g.Pieces) != 1 {
		t.Errorf("got %s, want a gettext sequence of 1 piece", wordPiecesRON(pieces[1:2]))
	}
	// They are not quotes between the quotes of the word, where a backslash
	// escapes any character.
	matchPieces(t, `"$'a\x41b'"`, quotedText(t, `"$'a\x41b'"`, kind),
		textPiece("$'a"), escapePiece(`\x`), textPiece("41b'"))
	matchPieces(t, `"it's"`, quotedText(t, `"it's"`, kind), textPiece("it's"))
	matchPieces(t, `a\}b\"c`, quotedText(t, `a\}b\"c`, kind),
		textPiece("a"),
		escapePiece(`\}`),
		textPiece("b"),
		escapePiece(`\"`),
		textPiece("c"),
	)
}

func TestQuoteDoubleQuotedTextRoundTrips(t *testing.T) {
	t.Parallel()
	// Each character that the kind treats as special, and each that it
	// does not, comes back as the text it was.
	var b strings.Builder
	for c := byte(' '); c <= '~'; c++ {
		b.WriteByte(c)
	}
	b.WriteString("\t\n")
	b.WriteString(`$'a\x41b' $"loc" \" \} \\" `)
	text := b.String()
	for _, kind := range []DoubleQuotedTextKind{
		DoubleQuotedTextHereDoc,
		DoubleQuotedTextPrompt,
		DoubleQuotedTextWordInHereDocOrPrompt,
		DoubleQuotedTextWordInDoubleQuotes,
	} {
		pieces, err := ParseDoubleQuotedText(kind.Quote(text), kind, DefaultParserOptions())
		if err != nil {
			t.Errorf("%v: %v", kind, err)
			continue
		}
		var readBack strings.Builder
		for _, piece := range pieces {
			switch p := piece.Piece.(type) {
			case *WordPieceText:
				readBack.WriteString(p.Text)
			case *WordPieceEscapeSequence:
				s, ok := strings.CutPrefix(p.Text, `\`)
				if !ok {
					t.Fatalf("%v: bad escape %q", kind, p.Text)
				}
				readBack.WriteString(s)
			default:
				t.Fatalf("%v: %s is not literal text", kind, ronOf(piece))
			}
		}
		if got := readBack.String(); got != text {
			t.Errorf("%v: got %q, want %q", kind, got, text)
		}
	}
}

func TestParseHeredocWithCommandSubstitutionsNestedTooDeeply(t *testing.T) {
	t.Parallel()
	// The bodies of here-documents are not tokenized with the script, so
	// the parser of words is the first to find nesting deeper than the
	// limit of the tokenizer. That is an error, and not text.
	nested := func(depth int) string {
		return strings.Repeat("$(", depth) + ":" + strings.Repeat(")", depth) + "\n"
	}
	options := DefaultParserOptions()
	if _, err := ParseHeredoc(nested(maxExpansionNesting), options); err != nil {
		t.Errorf("at the limit: %v", err)
	}
	if _, err := ParseHeredoc(nested(maxExpansionNesting+1), options); err == nil {
		t.Error("past the limit: got no error")
	}
}

func TestArithmeticWordParsing(t *testing.T) {
	t.Parallel()
	options := DefaultParserOptions()
	for _, word := range []string{"a", "b", " a + b ", "(a)", "((a))", "(((a)))", "(1+2)", "(1+2)*3", "((1+2)*3)"} {
		if _, loc := runWordRule(word, options, (*wordParser).isArithmeticWord); loc != nil {
			t.Errorf("for %q: %v", word, loc)
		}
	}
}

func TestArithmeticWordPieceParsing(t *testing.T) {
	t.Parallel()
	options := DefaultParserOptions()
	for _, word := range []string{"a", "b", " a + b ", "(a)", "((a))", "(((a)))", "(1+2)", "((1+2))", "((1+2)*3)"} {
		if _, loc := runWordRule(word, options, (*wordParser).isArithmeticWordPiece); loc != nil {
			t.Errorf("for %q: %v", word, loc)
		}
	}
	for _, word := range []string{"(a", "(a))", "((a)"} {
		if _, loc := runWordRule(word, options, (*wordParser).isArithmeticWordPiece); loc == nil {
			t.Errorf("for %q: got no error", word)
		}
	}
}

func TestBraceExpansionParsing(t *testing.T) {
	t.Parallel()
	options := DefaultParserOptions()
	for i, input := range []string{"x{a,b}y", "{a,b{1,2}}"} {
		pieces, err := ParseBraceExpansions(input, options)
		if err != nil {
			t.Fatal(err)
		}
		if pieces == nil {
			t.Fatalf("for %q: expected brace expansion to be parsed successfully", input)
		}
		r := &ron{}
		r.braceExpressionOrTexts(pieces)
		// insta names the second snapshot of a test with the suffix -2.
		name := wordSnapshotPrefix + "brace_expansion_parsing"
		if i > 0 {
			name += "-2"
		}
		matchSnapshot(t, name, r.String())
	}
}

func TestBraceSequenceWithOutOfRangeIncrementIsText(t *testing.T) {
	t.Parallel()
	options := DefaultParserOptions()
	for _, input := range []string{
		"{1..5..99999999999999999999}",
		"{1..5..-99999999999999999999}",
		"{a..e..99999999999999999999}",
		// No sequence steps by the smallest int64, whose magnitude
		// overflows.
		"{1..5..-9223372036854775808}",
		"{5..1..-9223372036854775808}",
		"{3..3..-9223372036854775808}",
		"{a..e..-9223372036854775808}",
		"{e..a..-9223372036854775808}",
	} {
		pieces, err := ParseBraceExpansions(input, options)
		if err != nil {
			t.Fatal(err)
		}
		for _, piece := range pieces {
			if _, ok := piece.(*BraceExpressionOrTextText); !ok {
				r := &ron{}
				r.braceExpressionOrTexts(pieces)
				t.Errorf("%s does not parse as a brace sequence: %s", input, r)
				break
			}
		}
	}
}

func TestParseRunsOfUnterminatedBracesQuickly(t *testing.T) {
	t.Parallel()
	// Each "{" is tried both as the start of a brace expression and as text.
	// Unless the parse of a brace expression is kept, that takes time
	// exponential in the length of the run.
	options := DefaultParserOptions()
	run := strings.Repeat("{", 30)
	brace := func(word string) string {
		pieces, err := ParseBraceExpansions(word, options)
		if err != nil {
			t.Fatal(err)
		}
		r := &ron{}
		r.braceExpressionOrTexts(pieces)
		return r.String()
	}
	want := func(pieces ...BraceExpressionOrText) string {
		r := &ron{}
		r.braceExpressionOrTexts(pieces)
		return r.String()
	}
	child := func(s string) BraceExpressionMember {
		return &BraceExpressionMemberChild{Children: []BraceExpressionOrText{&BraceExpressionOrTextText{Text: s}}}
	}

	word := run + "."
	if got, w := brace(word), want(&BraceExpressionOrTextText{Text: word}); got != w {
		t.Errorf("for a run and a dot:\n got: %s\nwant: %s", got, w)
	}

	// A whole brace expression after the run is still found.
	word = run + "{a,b}"
	if got, w := brace(word), want(
		&BraceExpressionOrTextText{Text: run},
		&BraceExpressionOrTextExpr{Expr: BraceExpression{child("a"), child("b")}},
	); got != w {
		t.Errorf("for a run and an expression:\n got: %s\nwant: %s", got, w)
	}

	// So is one that holds the run, with a "}" for each "{" of the run, as
	// bash pairs them. bash answers "a" and the run with "b" and its "}".
	closing := strings.Repeat("}", 30)
	word = "{a," + run + "b" + closing + "}"
	if got, w := brace(word), want(
		&BraceExpressionOrTextExpr{Expr: BraceExpression{child("a"), child(run + "b" + closing)}},
	); got != w {
		t.Errorf("for an expression that holds a run:\n got: %s\nwant: %s", got, w)
	}

	// Without those, no "}" closes the first "{", and the word is text, as
	// in bash.
	word = "{a," + run + "b}"
	if got, w := brace(word), want(&BraceExpressionOrTextText{Text: word}); got != w {
		t.Errorf("for a run that is not closed:\n got: %s\nwant: %s", got, w)
	}
}

func TestScalarAssignmentParsing(t *testing.T) {
	t.Parallel()
	options := DefaultParserOptions()
	for _, word := range []string{"x=3", "x=", "x[3]=a", "x[${y[3]}]=a", "x[y[3]]=a"} {
		if _, err := ParseScalarAssignment(word, options); err != nil {
			t.Errorf("for %q: %v", word, err)
		}
	}
}

func TestParseCompoundAssignmentValue(t *testing.T) {
	t.Parallel()
	options := DefaultParserOptions()
	parse := func(value string) ([]AssignmentArrayElement, bool) {
		return parseCompoundAssignmentElements(value, options)
	}

	if elements, ok := parse("()"); !ok || len(elements) != 0 {
		t.Errorf("for (): got %d elements, %v, want 0, true", len(elements), ok)
	}

	elements, ok := parse("(1 2)")
	if !ok || len(elements) != 2 ||
		elements[0].Key != nil || elements[0].Value.Value != "1" ||
		elements[1].Key != nil || elements[1].Value.Value != "2" {
		t.Errorf("for (1 2): got %d elements, %v", len(elements), ok)
	}

	elements, ok = parse(`([key]=value "other one")`)
	if !ok || len(elements) != 2 ||
		elements[0].Key == nil || elements[0].Key.Value != "key" || elements[0].Value.Value != "value" ||
		elements[1].Key != nil || elements[1].Value.Value != `"other one"` {
		t.Errorf("for ([key]=value \"other one\"): got %d elements, %v", len(elements), ok)
	}

	// Text that holds more than a compound value is not accepted, so that
	// the syntax of the shell after the value in an expanded value is not
	// dropped with no error.
	for _, value := range []string{`(x); printf "INJECTED\n"; #`, "(unterminated", "plain text", ""} {
		if _, ok := parse(value); ok {
			t.Errorf("for %q: got a value", value)
		}
	}
}

func TestParseSequenceBound(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		text string
		want int64
		ok   bool
	}{
		{"3", 3, true},
		{"007", 7, true},
		{"+7", 7, true},
		{"-007", -7, true},
		{"0", 0, true},
		{"-0", 0, true},
		{"99999999999999999999", 0, false},
		// The digits of the smallest int64 are one more than the largest
		// int64, so the sign must be parsed with them.
		{"-9223372036854775808", math.MinInt64, true},
		{"9223372036854775807", math.MaxInt64, true},
		{"-9223372036854775809", 0, false},
	} {
		got, ok := parseSequenceBound(tt.text)
		if ok != tt.ok || (ok && got != tt.want) {
			t.Errorf("for %q: got %d, %v, want %d, %v", tt.text, got, ok, tt.want, tt.ok)
		}
	}
}

func TestZeroPaddedWidth(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		start, end string
		want       int
		ok         bool
	}{
		// No end starts with a zero.
		{"1", "5", 0, false},
		{"0", "10", 0, false},
		{"-0", "3", 0, false},

		// The width is the length of the longer end as it was written,
		// whichever end asked for padding.
		{"01", "5", 2, true},
		{"1", "005", 3, true},
		{"0009", "11", 4, true},

		// A sign takes one of the columns.
		{"-01", "01", 3, true},
		{"00", "-3", 2, true},

		// A zero after a plus does not ask for padding, but its text counts
		// toward the width once the other end has asked.
		{"+01", "3", 0, false},
		{"+01", "05", 3, true},
	} {
		got, ok := zeroPaddedWidth(tt.start, tt.end)
		if ok != tt.ok || got != tt.want {
			t.Errorf("for %q, %q: got %d, %v, want %d, %v", tt.start, tt.end, got, ok, tt.want, tt.ok)
		}
	}
}

// TestWordParseErrorText checks the text and the location of an error of the
// parser of words. It is not a test of brush.
func TestWordParseErrorText(t *testing.T) {
	t.Parallel()
	_, err := ParseWord("a$(echo", DefaultParserOptions())
	var werr ErrParseWord
	if !errors.As(err, &werr) {
		t.Fatalf("got %#v, want ErrParseWord", err)
	}
	if got, want := err.Error(), "failed to parse word 'a$(echo'"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	// The farthest failure is after the "$", where no parameter starts.
	if got, want := werr.Location.Position, (Position{Offset: 2, Line: 1, Column: 3}); got != want {
		t.Errorf("got the position %v, want %v", got, want)
	}
	want := `error at 1:3: expected one of "!", "#", "$", "*", "-", "0", "?", "@", ['1'..='9'], ['_' | '0'..='9' | 'a'..='z' | 'A'..='Z']`
	if got := werr.Location.Error(); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
