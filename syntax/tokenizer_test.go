package syntax

// This file ports src/tokenizer.rs of brush-parser.

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"
)

// tokenizerSnapshotPrefix is the start of the names of the snapshots of the
// tests of the tokenizer.
const tokenizerSnapshotPrefix = "brush_parser__tokenizer__tests__"

// matchTokenizerSnapshot tokenizes input and compares the result with the
// snapshot name, as test_tokenizer and assert_ron_snapshot do in brush.
func matchTokenizerSnapshot(t *testing.T, name, input string) {
	t.Helper()
	tokens, err := TokenizeStr(input)
	if err != nil {
		t.Fatalf("tokenizing %q: %v", input, err)
	}
	r := &ron{}
	tokenizerResult{input: input, result: tokens}.ron(r)
	matchSnapshot(t, tokenizerSnapshotPrefix+name, r.String())
}

// mustTokenize tokenizes input, and fails the test on an error.
func mustTokenize(t *testing.T, input string) []Token {
	t.Helper()
	tokens, err := TokenizeStr(input)
	if err != nil {
		t.Fatalf("tokenizing %q: %v", input, err)
	}
	return tokens
}

// tokenStrs returns the text of each token.
func tokenStrs(tokens []Token) []string {
	strs := make([]string, len(tokens))
	for i, tok := range tokens {
		strs[i] = tok.Str()
	}
	return strs
}

// isTokenizerErr returns true if err is of the type T.
func isTokenizerErr[T error](err error) bool {
	_, ok := err.(T)
	return ok
}

// hasWordToken returns true if tokens hold a WordToken with the text word.
func hasWordToken(tokens []Token, word string) bool {
	for _, tok := range tokens {
		if w, ok := tok.(WordToken); ok && w.Text == word {
			return true
		}
	}
	return false
}

func TestTokenizeEmpty(t *testing.T) {
	t.Parallel()
	if tokens := mustTokenize(t, ""); len(tokens) != 0 {
		t.Errorf("got %d tokens, want 0", len(tokens))
	}
}

func TestTokenizeLineContinuation(t *testing.T) {
	t.Parallel()
	matchTokenizerSnapshot(t, "tokenize_line_continuation", "a\\\nbc")
}

func TestTokenizeOperators(t *testing.T) {
	t.Parallel()
	matchTokenizerSnapshot(t, "tokenize_operators", "a>>b")
}

func TestTokenizeLineContinuations(t *testing.T) {
	t.Parallel()
	// As in bash, the tokenizer removes a line continuation wherever the
	// backslash is not quoted, even inside an operator or after a "$".
	for _, tt := range []struct {
		input    string
		expected []string
	}{
		{"a&\\\n&b", []string{"a", "&&", "b"}},
		{"a|\\\n&b", []string{"a", "|&", "b"}},
		{"a&&\\\n", []string{"a", "&&"}},
		// At the end of the input, it is as if the input ended right at the
		// operator.
		{"a <<\\\n", []string{"a", "<<"}},
		{"a&&\\b", []string{"a", "&&", "\\b"}},
		{"a<\\\n<b\nx\nb\n", []string{"a", "<<", "b", "x\n", "b", "\n"}},
		{"a<<\\b\n$x\nb\n", []string{"a", "<<", "\\b", "$x\n", "b", "\n"}},
		{"$\\\n(a) $\\\n{a}", []string{"$(a)", "${a}"}},
		{"$(\\\n(1))", []string{"$((1))"}},
		{"$(a\\\nb) ${a\\\nb} $((1+\\\n1))", []string{"$(ab)", "${ab}", "$((1+1))"}},
		{"\"a\\\nb\" `'a\\\nb'`", []string{"\"ab\"", "`'ab'`"}},
		{"@(a\\\nb|\"a\\\nb\")", []string{"@(ab|\"ab\")"}},
		// The tokenizer keeps them after a backslash that escapes, in single
		// quotes, and in a comment.
		{"a\\\\\n", []string{"a\\\\", "\n"}},
		{"'a\\\nb' $'a\\\nb'", []string{"'a\\\nb'", "$'a\\\nb'"}},
		{"`\\\\\n`", []string{"`\\\\\n`"}},
		{"@('a\\\nb')", []string{"@('a\\\nb')"}},
		{"a #b\\\nc", []string{"a", "\n", "c"}},
		// In the body of a here-document, it keeps them only if the tag is
		// quoted.
		{"<<a\nb\\\nc\\\\\nd\na\n", []string{"<<", "a", "bc\\\\\nd\n", "a", "\n"}},
		{"<<a\nb\\\na\na\n", []string{"<<", "a", "ba\n", "a", "\n"}},
		{"<<'a'\n\\\nb\na\n", []string{"<<", "'a'", "\\\nb\n", "a", "\n"}},
	} {
		if got := tokenStrs(mustTokenize(t, tt.input)); !slices.Equal(got, tt.expected) {
			t.Errorf("tokenizing %q: got %q, want %q", tt.input, got, tt.expected)
		}
	}
}

func TestTokenizeTokenAfterBlanksAndLineContinuation(t *testing.T) {
	t.Parallel()
	// The blanks before the line continuation do not count toward the start
	// of "c".
	tokens := mustTokenize(t, "a; \\\n  c")
	if len(tokens) != 3 {
		t.Fatalf("got %d tokens, want 3", len(tokens))
	}
	word, ok := tokens[2].(WordToken)
	if !ok || word.Text != "c" {
		t.Fatalf("got %#v, want the word c", tokens[2])
	}
	if start := word.Span.Start; start.Line != 2 || start.Column != 3 || start.Offset != 7 {
		t.Errorf("got the start %+v, want line 2, column 3, offset 7", start)
	}
}

// tokenSourceSlices returns the source text that the span of each token
// covers. It checks that the offset of each position is at the start of a
// character, and agrees with the line and the column, which count
// characters.
func tokenSourceSlices(t *testing.T, input string, tokens []Token) []string {
	t.Helper()
	source := func(start, end int) string {
		if start < 0 || end > len(input) || start > end ||
			(start < len(input) && !utf8.RuneStart(input[start])) ||
			(end < len(input) && !utf8.RuneStart(input[end])) {
			t.Fatalf("%d..%d not on char boundaries: %q", start, end, input)
		}
		return input[start:end]
	}
	var texts []string
	for _, tok := range tokens {
		loc := tok.Location()
		for _, pos := range []Position{loc.Start, loc.End} {
			before := source(0, pos.Offset)
			line := strings.Count(before, "\n") + 1
			column := utf8.RuneCountInString(before[strings.LastIndexByte(before, '\n')+1:]) + 1
			if pos.Line != line || pos.Column != column {
				t.Errorf("%+v in %q: got line %d, column %d, want line %d, column %d",
					pos, input, pos.Line, pos.Column, line, column)
			}
		}
		text := source(loc.Start.Offset, loc.End.Offset)
		if loc.Len() != len(text) {
			t.Errorf("got the length %d, want %d", loc.Len(), len(text))
		}
		texts = append(texts, text)
	}
	return texts
}

func TestTokenizeMultibyteTokenSpans(t *testing.T) {
	t.Parallel()
	// Characters of more than one byte inside words, quotes and expansions:
	// each span slices its token.
	for _, input := range []string{
		"echo héllo \"wörld ü\" 'ç' $'ß'\n",
		"x=$(echo “é”) y=`echo ü` z=$[ü+1] w=${v:-ü} é\n",
		"echo $(echo $(echo ü) “é”) ö\n",
		"case ü in é) echo ö;; esac\n",
		"f() { echo ✓; }; [[ é == ü* ]] && echo 日本語\n",
	} {
		tokens := mustTokenize(t, input)
		if got, want := tokenSourceSlices(t, input, tokens), tokenStrs(tokens); !slices.Equal(got, want) {
			t.Errorf("%q: got %q, want %q", input, got, want)
		}
	}

	// Where the text of a token is not its source: the span of the body of a
	// here-document runs through its end tag, whose own span is empty. A
	// comment is part of the new line after it, and a line continuation is
	// dropped from its word. The tokenizer reads the body of the second
	// here-document before "é tail", and then reads "é tail" again, so the
	// tokens after the body check that second read.
	for _, tt := range []struct {
		input    string
		expected []string
	}{
		{
			"cat <<EOF\nbödy ü\nEOF\necho é\n",
			[]string{"cat", "<<", "EOF", "bödy ü\nEOF\n", "", "\n", "echo", "é", "\n"},
		},
		{
			"echo $(cat <<EOF) é tail\nbödy\nEOF\necho ü\n",
			[]string{"echo", "$(cat <<EOF)", "é", "tail", "\nbödy\nEOF\n", "echo", "ü", "\n"},
		},
		{
			"# café\necho é\\\nü\n",
			[]string{"# café\n", "echo", "é\\\nü", "\n"},
		},
	} {
		if got := tokenSourceSlices(t, tt.input, mustTokenize(t, tt.input)); !slices.Equal(got, tt.expected) {
			t.Errorf("%q: got %q, want %q", tt.input, got, tt.expected)
		}
	}
}

func TestTokenizeOperatorFollowedByBackslash(t *testing.T) {
	t.Parallel()
	// The ";" ends before the escaped "b". The "|" ends after the line
	// continuation after it, as a word does, and the "c" starts on the next
	// line.
	matchTokenizerSnapshot(t, "tokenize_operator_followed_by_backslash", "a;\\b|\\\n  c")
}

func TestTokenizeComment(t *testing.T) {
	t.Parallel()
	matchTokenizerSnapshot(t, "tokenize_comment", "a #comment\n")
}

func TestTokenizeCommentInCommandSubstitution(t *testing.T) {
	t.Parallel()
	// A comment inside "$( )" is a comment, for any number of blanks before
	// its "#", though the tokens there keep their blanks. So the apostrophe
	// in its text does not open a quote. The text of the substitution drops
	// the comment, and keeps the blanks before it, as written.
	for _, prefix := range []string{"", " ", "  ", "   ", "\t", "\t\t", " \t", "\t "} {
		input := "$(" + prefix + "# it's a comment\n)\n"
		got := tokenStrs(mustTokenize(t, input))
		if want := []string{"$(" + prefix + "\n)", "\n"}; !slices.Equal(got, want) {
			t.Errorf("tokenizing %q: got %q, want %q", input, got, want)
		}
	}
}

func TestTokenizeCommentAtEOF(t *testing.T) {
	t.Parallel()
	matchTokenizerSnapshot(t, "tokenize_comment_at_eof", "a #comment")
}

func TestTokenizeEmptyHereDoc(t *testing.T) {
	t.Parallel()
	matchTokenizerSnapshot(t, "tokenize_empty_here_doc", "cat <<HERE\nHERE\n")
}

func TestTokenizeHereDoc(t *testing.T) {
	t.Parallel()
	matchTokenizerSnapshot(t, "tokenize_here_doc", "cat <<HERE\nSOMETHING\nHERE\necho after\n")
	matchTokenizerSnapshot(t, "tokenize_here_doc-2", "cat <<HERE\nSOMETHING\nHERE\n")
	matchTokenizerSnapshot(t, "tokenize_here_doc-3", "cat <<HERE\nSOMETHING\nHERE\n\n")
	matchTokenizerSnapshot(t, "tokenize_here_doc-4", "cat <<HERE\nSOMETHING\nHERE")
}

func TestTokenizeHereDocWithTabRemoval(t *testing.T) {
	t.Parallel()
	matchTokenizerSnapshot(t, "tokenize_here_doc_with_tab_removal", "cat <<-HERE\n\tSOMETHING\n\tHERE\n")
}

func TestTokenizeHereDocWithOtherTokens(t *testing.T) {
	t.Parallel()
	matchTokenizerSnapshot(t, "tokenize_here_doc_with_other_tokens", "cat <<EOF | wc -l\nA B C\n1 2 3\nD E F\nEOF\n")
}

func TestTokenizeMultipleHereDocs(t *testing.T) {
	t.Parallel()
	matchTokenizerSnapshot(t, "tokenize_multiple_here_docs",
		"cat <<HERE1 <<HERE2\nSOMETHING\nHERE1\nOTHER\nHERE2\necho after\n")
}

func TestTokenizeUnterminatedHereDoc(t *testing.T) {
	t.Parallel()
	if _, err := TokenizeStr("cat <<HERE\nSOMETHING\n"); err == nil {
		t.Error("got no error")
	}
}

func TestTokenizeHereTagWithUnterminatedExpansion(t *testing.T) {
	t.Parallel()
	// An expansion in a here tag, open at the end of the input. What is
	// inside it, often only blanks here, is part of the word of the tag, not
	// a tag of its own. So the input ends in the middle of the expansion.
	for _, input := range []string{
		"<<E$[\t\t",
		"<<-E$[\t\t",
		"<<E$(\t\t",
		"<<E$((\t\t",
		"<<E\"$[\t\t",
		"x <<$(( )",
		"cat <<'' $(",
	} {
		if _, err := TokenizeStr(input); !isTokenizerErr[ErrUnterminatedExpansion](err) {
			t.Errorf("for %q: got %#v, want ErrUnterminatedExpansion", input, err)
		}
	}
}

func TestTokenizeHereDocWithEmptyQuotedTagAtEndOfInput(t *testing.T) {
	t.Parallel()
	// Tags that are empty after quote removal, with input that ends before a
	// body. An empty tag matches everywhere, but only a body can end at it,
	// and no body started.
	for _, input := range []string{"cat <<'' ", "cat <<\"\" "} {
		if _, err := TokenizeStr(input); !isTokenizerErr[ErrUnterminatedHereDocuments](err) {
			t.Errorf("for %q: got %#v, want ErrUnterminatedHereDocuments", input, err)
		}
	}
}

func TestTokenizeHereTagContainingExpansions(t *testing.T) {
	t.Parallel()
	for _, tag := range []string{"$(x)", "E${x}", "$((1 + 2))", "$[1]", "$(echo  a)", "\r"} {
		input := "cat <<" + tag + "\nbody\n" + tag + "\n"
		tokens, err := TokenizeStr(input)
		if err != nil || !hasWordToken(tokens, "body\n") {
			t.Errorf("for %q: got %q, %v, want the word %q", input, tokenStrs(tokens), err, "body\n")
		}
	}
}

func TestTokenizeMissingHereTagReportsWhatWasFound(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		input, found string
	}{
		{"cat <<\n", "\n"},
		{"cat <<;", ";"},
		{"cat <<)|$(\n)", ")"},
		{"echo $(cat <<  )", ")"},
		{"echo $(cat <<)", ")"},
		{"echo \"$(cat <<-)\"", ")"},
	} {
		_, err := TokenizeStr(tt.input)
		if e, ok := err.(ErrMissingHereTag); !ok || e.Found != tt.found {
			t.Errorf("for %q: got %#v, want ErrMissingHereTag{%q}", tt.input, err, tt.found)
		}
	}
}

func TestTokenizeInputEndingWhereHereTagExpectedIsIncomplete(t *testing.T) {
	t.Parallel()
	// More input can still supply the tag, as after a line continuation.
	// The tokenizer leaves input that ends right at the operator, even after
	// a line continuation, to the parser.
	for _, input := range []string{"cat << ", "cat << \\\n"} {
		_, err := TokenizeStr(input)
		if e, ok := err.(TokenizerError); !ok || !e.IsIncomplete() {
			t.Errorf("for %q: got %#v, want an incomplete error", input, err)
		}
	}
}

func TestTokenizeHereDocOperatorInParameterExpansionIsLiteral(t *testing.T) {
	t.Parallel()
	// Bash finds no operators right inside ${...}.
	for _, word := range []string{"${x:-<<}", "${x:-<< foo}", "${x:-a<<b}", "${x:-<<-EOF}"} {
		input := "echo " + word + "\n"
		tokens, err := TokenizeStr(input)
		if err != nil || !hasWordToken(tokens, word) {
			t.Errorf("for %q: got %q, %v, want the word %q", input, tokenStrs(tokens), err, word)
		}
	}
}

func TestTokenizeWordsVerbatim(t *testing.T) {
	t.Parallel()
	for _, word := range []string{
		// Text like an extended glob inside ${...} is only text.
		"${u:-a@(}",
		// "$$" is a parameter. A "{" or a "'" after it starts nothing.
		"$${u",
		"$$'a\\'x",
		// A "'" after an escaped "$" starts nothing either.
		"\\$'a\\'x",
		// Brackets nest in $[...], as in array subscripts, but not the ones
		// in quotes or in nested expansions.
		"$[ a[1] + 1 ]",
		"$[ a[ a[0] ] ]",
		"$[ ${a[1]} + 1 ]",
		"$[ $[1] + a[$[0]] ]",
		"$[ \"[\" ]",
		// A "$'" in double quotes starts nothing, even in an extended glob.
		"@(\"$'x'\")",
		// The tokenizer keeps the blanks inside ${...} as they are.
		"\"${x:-a\tb}\"",
	} {
		tokens, err := TokenizeStr(word)
		if err != nil || len(tokens) != 1 || !hasWordToken(tokens, word) {
			t.Errorf("for %q: got %q, %v, want one word", word, tokenStrs(tokens), err)
		}
	}
}

func TestTokenizeHereDocLeftOpenByCommandSubstitution(t *testing.T) {
	t.Parallel()
	// The tokenizer reads the body from the lines after the line of the
	// substitution, before the other here-documents pending by then. The
	// body becomes part of the text of the substitution.
	for _, tt := range []struct {
		input    string
		expected []string
	}{
		{
			"x=\"$(cat <<EOF)\"\nbody\nEOF\n",
			[]string{"x=\"$(cat <<EOF\nbody\nEOF\n)\"", "\n"},
		},
		{
			"echo \"[$(cat <<EOF | tr a-z A-Z)]\"\nbody\nEOF\n",
			[]string{"echo", "\"[$(cat <<EOF | tr a-z A-Z\nbody\nEOF\n)]\"", "\n"},
		},
		{
			"echo \"[$(cat <<A; cat <<-B)]\"\na\nA\n\tb\n\tB\n",
			[]string{"echo", "\"[$(cat <<A; cat <<-B\na\nA\nb\nB\n)]\"", "\n"},
		},
		{
			"echo \"[$(echo $(cat <<EOF))]\"\nbody\nEOF\n",
			[]string{"echo", "\"[$(echo $(cat <<EOF\nbody\nEOF\n))]\"", "\n"},
		},
		{
			"echo \"[${x:-$(cat <<EOF)}]\"\nbody\nEOF\n",
			[]string{"echo", "\"[${x:-$(cat <<EOF\nbody\nEOF\n)}]\"", "\n"},
		},
		{
			"cat <<A; echo \"[$(cat <<B)]\"\nb\nB\na\nA\n",
			[]string{"cat", "<<", "A", "a\n", "A", ";", "echo", "\"[$(cat <<B\nb\nB\n)]\"", "\n"},
		},
		{
			"echo \"[$(cat <<A)]\" \"[$(cat <<B)]\"\na\nA\nb\nB\n",
			[]string{"echo", "\"[$(cat <<A\na\nA\n)]\"", "\"[$(cat <<B\nb\nB\n)]\"", "\n"},
		},
	} {
		if got := tokenStrs(mustTokenize(t, tt.input)); !slices.Equal(got, tt.expected) {
			t.Errorf("for %q: got %q, want %q", tt.input, got, tt.expected)
		}
	}

	// The rest of the line keeps its place in the input, and the next line
	// follows the body.
	tokens := mustTokenize(t, "echo \"$(cat <<EOF)\" x\nbody\nEOF\ny\n")
	var got []string
	for _, tok := range tokens {
		start := tok.Location().Start
		got = append(got, strconv.Quote(tok.Str())+" "+start.String())
	}
	want := []string{
		`"echo" 1,1`,
		`"\"$(cat <<EOF\nbody\nEOF\n)\"" 1,6`,
		`"x" 1,21`,
		`"\n" 1,22`,
		`"y" 4,1`,
		`"\n" 4,2`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestTokenizeUnterminatedHereDocNamesItsTag(t *testing.T) {
	t.Parallel()
	_, err := TokenizeStr("cat <<]|$[\n]")
	if e, ok := err.(ErrUnterminatedHereDocuments); !ok || e.Tags != "`]`" {
		t.Errorf("got %#v, want ErrUnterminatedHereDocuments with the tags `]`", err)
	}
}

func TestTokenizeDeeplyNestedExpansionsIsBounded(t *testing.T) {
	t.Parallel()
	// The input chooses how deep the expansions nest, and their consumption
	// recurses, so the nesting must have a limit, and not overflow the
	// stack.
	for _, tt := range []struct{ open, close string }{
		{"$(", ")"},
		{"\"$(", ")\""},
		{"${x:-", "}"},
		{"$[", "]"},
	} {
		input := "echo " + strings.Repeat(tt.open, 10_000) + "x" + strings.Repeat(tt.close, 10_000)
		if _, err := TokenizeStr(input); !isTokenizerErr[ErrExpansionNestingTooDeep](err) {
			t.Errorf("for %q: got %#v, want ErrExpansionNestingTooDeep", tt.open, err)
		}
	}
}

func TestTokenizeNestingUpToLimit(t *testing.T) {
	t.Parallel()
	nested := func(depth int) error {
		_, err := TokenizeStr("echo " + strings.Repeat("$(", depth) + "x" + strings.Repeat(")", depth))
		return err
	}
	if err := nested(maxExpansionNesting); err != nil {
		t.Errorf("at the limit: got %v", err)
	}
	if err := nested(maxExpansionNesting + 1); !isTokenizerErr[ErrExpansionNestingTooDeep](err) {
		t.Errorf("past the limit: got %#v, want ErrExpansionNestingTooDeep", err)
	}
}

func TestTokenizeMissingHereTag(t *testing.T) {
	t.Parallel()
	if _, err := TokenizeStr("cat <<\n"); err == nil {
		t.Error("got no error")
	}
}

func TestTokenizeHereDocInCommandSubstitution(t *testing.T) {
	t.Parallel()
	matchTokenizerSnapshot(t, "tokenize_here_doc_in_command_substitution", "echo $(cat <<HERE\nTEXT\nHERE\n)")
}

func TestTokenizeHereDocInDoubleQuotedCommandSubstitution(t *testing.T) {
	t.Parallel()
	matchTokenizerSnapshot(t, "tokenize_here_doc_in_double_quoted_command_substitution",
		"echo \"$(cat <<HERE\nTEXT\nHERE\n)\"")
}

func TestTokenizeHereDocInDoubleQuotedCommandSubstitutionWithSpace(t *testing.T) {
	t.Parallel()
	matchTokenizerSnapshot(t, "tokenize_here_doc_in_double_quoted_command_substitution_with_space",
		"echo \"$(cat << HERE\nTEXT\nHERE\n)\"")
}

func TestTokenizeComplexHereDocsInCommandSubstitution(t *testing.T) {
	t.Parallel()
	matchTokenizerSnapshot(t, "tokenize_complex_here_docs_in_command_substitution",
		"echo $(cat <<HERE1 <<HERE2 | wc -l\nTEXT\nHERE1\nOTHER\nHERE2\n)")
}

func TestTokenizeSimpleBackquote(t *testing.T) {
	t.Parallel()
	matchTokenizerSnapshot(t, "tokenize_simple_backquote", "echo `echo hi`")
}

func TestTokenizeBackquoteWithEscape(t *testing.T) {
	t.Parallel()
	matchTokenizerSnapshot(t, "tokenize_backquote_with_escape", "echo `echo\\`hi`")
}

func TestTokenizeUnterminatedBackquote(t *testing.T) {
	t.Parallel()
	if _, err := TokenizeStr("`"); !isTokenizerErr[ErrUnterminatedBackquote](err) {
		t.Errorf("got %#v, want ErrUnterminatedBackquote", err)
	}
}

func TestTokenizeUnterminatedCommandSubstitution(t *testing.T) {
	t.Parallel()
	// The tokenizer consumes "$(" before it knows if it is "$(" or "$((",
	// so it goes through consumeNestedExpansion and gives
	// ErrUnterminatedExpansion.
	if _, err := TokenizeStr("$("); !isTokenizerErr[ErrUnterminatedExpansion](err) {
		t.Errorf("got %#v, want ErrUnterminatedExpansion", err)
	}
}

func TestCommandSubstitutionBodyStopsAtClosingParen(t *testing.T) {
	t.Parallel()
	options := DefaultTokenizerOptions()
	for _, tt := range []struct{ input, want string }{
		{"echo hi) rest", "echo hi"},
		{`echo ")" (a)) rest`, `echo ")" (a)`},
		{"cat <<'EOF'\n\"it's ) `\nEOF\n) rest", "cat <<'EOF'\n\"it's ) `\nEOF\n"},
		// A ")" right after the new line that starts the body of a
		// here-document belongs to the body.
		{"cat <<E\n)\nE\n) rest", "cat <<E\n)\nE\n"},
		{"cat <<E\n)\nE\necho after) rest", "cat <<E\n)\nE\necho after"},
		// A here-document that the command, or a substitution nested in
		// it, leaves open does not matter. Only the text before the ")" is
		// wanted, and a body comes after it.
		{"cat <<EOF) rest\n", "cat <<EOF"},
		{"echo $(cat <<EOF)) rest\n", "echo $(cat <<EOF)"},
		// A quoted ")" in an extended glob closes neither the pattern nor
		// the command.
		{`printf "%s" @(")")) rest`, `printf "%s" @(")")`},
		// Characters of more than one byte inside and after the command.
		{"echo “é”) ü", "echo “é”"},
	} {
		got, err := commandSubstitutionBody(tt.input, options)
		if err != nil || got != tt.want {
			t.Errorf("for %q: got %q, %v, want %q", tt.input, got, err, tt.want)
		}
	}
}

func TestCommandSubstitutionBodyUnterminated(t *testing.T) {
	t.Parallel()
	options := DefaultTokenizerOptions()
	if _, err := commandSubstitutionBody("echo hi", options); !isTokenizerErr[ErrUnterminatedExpansion](err) {
		t.Errorf("got %#v, want ErrUnterminatedExpansion", err)
	}
	if _, err := commandSubstitutionBody("echo 'hi)", options); !isTokenizerErr[ErrUnterminatedSingleQuote](err) {
		t.Errorf("got %#v, want ErrUnterminatedSingleQuote", err)
	}
}

func TestTokenizeUnterminatedArithmeticExpansion(t *testing.T) {
	t.Parallel()
	if _, err := TokenizeStr("$(("); !isTokenizerErr[ErrUnterminatedExpansion](err) {
		t.Errorf("got %#v, want ErrUnterminatedExpansion", err)
	}
}

func TestTokenizeUnterminatedLegacyArithmeticExpansion(t *testing.T) {
	t.Parallel()
	if _, err := TokenizeStr("$["); !isTokenizerErr[ErrUnterminatedExpansion](err) {
		t.Errorf("got %#v, want ErrUnterminatedExpansion", err)
	}
}

func TestTokenizeCommandSubstitution(t *testing.T) {
	t.Parallel()
	matchTokenizerSnapshot(t, "tokenize_command_substitution", "a$(echo hi)b c")
}

func TestTokenizeCommandSubstitutionWithSubshell(t *testing.T) {
	t.Parallel()
	matchTokenizerSnapshot(t, "tokenize_command_substitution_with_subshell", "$( (:) )")
}

func TestTokenizeCommandSubstitutionContainingExtglob(t *testing.T) {
	t.Parallel()
	matchTokenizerSnapshot(t, "tokenize_command_substitution_containing_extglob", "echo $(echo !(x))")
}

func TestTokenizeExtglobWithQuotesAndEscapes(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		input    string
		expected []string
	}{
		// Quoted parentheses do not close the pattern.
		{`@(")") y`, []string{`@(")")`, "y"}},
		{`@(a|')'|b)x y`, []string{`@(a|')'|b)x`, "y"}},
		{`@("(") y`, []string{`@("(")`, "y"}},
		// An escaped quote inside double quotes does not end the quotes.
		{`@("\")") y`, []string{`@("\")")`, "y"}},
		// A backslash is literal inside single quotes.
		{`@('\')x y`, []string{`@('\')x`, "y"}},
		// An escaped quote outside quotes does not start quotes.
		{`@(\") y`, []string{`@(\")`, "y"}},
		{`@(\)) y`, []string{`@(\))`, "y"}},
		// A backslash escapes a quote inside an ANSI C quote, but not inside
		// \$'...'.
		{`@($'\'')x y`, []string{`@($'\'')x`, "y"}},
		{`@($'a\')'|b) y`, []string{`@($'a\')'|b)`, "y"}},
		{`@(\$'a\')x y`, []string{`@(\$'a\')x`, "y"}},
		// "$$" is a parameter, so a quote after it is an ANSI C quote only
		// if a third "$" follows.
		{`@($$'a\')x y`, []string{`@($$'a\')x`, "y"}},
		{`@($$$'\'')x y`, []string{`@($$$'\'')x`, "y"}},
		// Backquotes are a region of their own. Quotes inside them do not
		// nest.
		{"@(}`'`)x y", []string{"@(}`'`)x", "y"}},
		{"@(`echo \\\\\"`)x y", []string{"@(`echo \\\\\"`)x", "y"}},
		{"@(`$'\\'`)x y", []string{"@(`$'\\'`)x", "y"}},
		{"@(`echo \")\"`)x y", []string{"@(`echo \")\"`)x", "y"}},
		// Inside double quotes, $(...) and backquotes are nested constructs.
		{`@("$(echo ")")")x y`, []string{`@("$(echo ")")")x`, "y"}},
		{"@(\"`echo \"\\)\"`\")x y", []string{"@(\"`echo \"\\)\"`\")x", "y"}},
		{`@("${u:-"}"}")x y`, []string{`@("${u:-"}"}")x`, "y"}},
		{`@($")")x y`, []string{`@($")")x`, "y"}},
		// The nesting still counts parentheses without quotes. Each kind of
		// quote hides the other.
		{`+(a|@(b|")")|'"') y`, []string{`+(a|@(b|")")|'"')`, "y"}},
	} {
		if got := tokenStrs(mustTokenize(t, tt.input)); !slices.Equal(got, tt.expected) {
			t.Errorf("input %s: got %q, want %q", tt.input, got, tt.expected)
		}
	}
}

func TestTokenizeUnterminatedConstructInExtglob(t *testing.T) {
	t.Parallel()
	// Each of these leaves a quote, a backquote, or a "$(" open inside the
	// extended glob.
	for _, input := range []string{`@("$(\$"\))x`, `@($"$(\)")x`, "@(`)x", "@(\"`)\")x"} {
		if _, err := TokenizeStr(input); err == nil {
			t.Errorf("input %s: got no error", input)
		}
	}
}

func TestTokenizeUnterminatedExtglob(t *testing.T) {
	t.Parallel()
	for _, input := range []string{`@(a`, `@(")"`, `@(')'`, `@(\)`} {
		if _, err := TokenizeStr(input); !isTokenizerErr[ErrUnterminatedExtendedGlob](err) {
			t.Errorf("input %s: got %#v, want ErrUnterminatedExtendedGlob", input, err)
		}
	}
}

func TestTokenizeArithmeticExpression(t *testing.T) {
	t.Parallel()
	matchTokenizerSnapshot(t, "tokenize_arithmetic_expression", "a$((1+2))b c")
}

func TestTokenizeArithmeticExpressionWithSpace(t *testing.T) {
	t.Parallel()
	// The spaces come out a little odd, but the later stages handle them.
	matchTokenizerSnapshot(t, "tokenize_arithmetic_expression_with_space", "$(( 1 ))")
}

func TestTokenizeArithmeticExpressionWithParens(t *testing.T) {
	t.Parallel()
	matchTokenizerSnapshot(t, "tokenize_arithmetic_expression_with_parens", "$(( (0) ))")
}

func TestTokenizeSpecialParameters(t *testing.T) {
	t.Parallel()
	matchTokenizerSnapshot(t, "tokenize_special_parameters", "$$")
	matchTokenizerSnapshot(t, "tokenize_special_parameters-2", "$@")
	matchTokenizerSnapshot(t, "tokenize_special_parameters-3", "$!")
	matchTokenizerSnapshot(t, "tokenize_special_parameters-4", "$?")
	matchTokenizerSnapshot(t, "tokenize_special_parameters-5", "$*")
}

func TestTokenizeUnbracedParameterExpansion(t *testing.T) {
	t.Parallel()
	matchTokenizerSnapshot(t, "tokenize_unbraced_parameter_expansion", "$x")
	matchTokenizerSnapshot(t, "tokenize_unbraced_parameter_expansion-2", "a$x")
}

func TestTokenizeUnterminatedParameterExpansion(t *testing.T) {
	t.Parallel()
	if _, err := TokenizeStr("${x"); !isTokenizerErr[ErrUnterminatedVariable](err) {
		t.Errorf("got %#v, want ErrUnterminatedVariable", err)
	}
}

func TestTokenizeBracedParameterExpansion(t *testing.T) {
	t.Parallel()
	matchTokenizerSnapshot(t, "tokenize_braced_parameter_expansion", "${x}")
	matchTokenizerSnapshot(t, "tokenize_braced_parameter_expansion-2", "a${x}b")
}

func TestTokenizeBracedParameterExpansionWithEscaping(t *testing.T) {
	t.Parallel()
	matchTokenizerSnapshot(t, "tokenize_braced_parameter_expansion_with_escaping", `a${x\}}b`)
}

func TestTokenizeWhitespace(t *testing.T) {
	t.Parallel()
	matchTokenizerSnapshot(t, "tokenize_whitespace", "1 2 3")
}

func TestTokenizeEscapedWhitespace(t *testing.T) {
	t.Parallel()
	matchTokenizerSnapshot(t, "tokenize_escaped_whitespace", `1\ 2 3`)
}

func TestTokenizeSingleQuote(t *testing.T) {
	t.Parallel()
	matchTokenizerSnapshot(t, "tokenize_single_quote", `x'a b'y`)
}

func TestTokenizeDoubleQuote(t *testing.T) {
	t.Parallel()
	matchTokenizerSnapshot(t, "tokenize_double_quote", `x"a b"y`)
}

func TestTokenizeDoubleQuotedCommandSubstitution(t *testing.T) {
	t.Parallel()
	matchTokenizerSnapshot(t, "tokenize_double_quoted_command_substitution", `x"$(echo hi)"y`)
}

func TestTokenizeDoubleQuotedArithmeticExpression(t *testing.T) {
	t.Parallel()
	matchTokenizerSnapshot(t, "tokenize_double_quoted_arithmetic_expression", `x"$((1+2))"y`)
}

func TestQuoteRemoval(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ input, want string }{
		{`"hello"`, "hello"},
		{`'hello'`, "hello"},
		{`"hel\"lo"`, `hel"lo`},
		{`hel\'lo`, `hel'lo`},
		{`a\ b\\c`, `a b\c`},

		// Quotes open and close anywhere, and each kind is literal in the
		// other.
		{`a'b c'd"e f"g`, "ab cde fg"},
		{`'a"b'"c'd"`, `a"bc'd`},

		// A backslash is literal in single quotes, so it cannot escape the
		// closing quote.
		{`'a\b'`, `a\b`},
		{`'a\'b`, `a\b`},

		// In double quotes, a backslash escapes only the characters that
		// are special there.
		{"\"a\\$b\\`c\\\"d\\\\e\"", "a$b`c\"d\\e"},
		{`"a\b\'c"`, `a\b\'c`},
		{"\"a\\\nb\"", "a\nb"},
		{"a\\\nb", "a\nb"},

		// A backslash at the end is removed, unless it is literal, in
		// quotes.
		{`a\`, "a"},
		{`"a\`, `a\`},
		{`'a\`, `a\`},

		// A quote that is not closed is removed. Nothing is expanded.
		{`"a b`, "a b"},
		{`$HOME'~'"$x"`, "$HOME~$x"},
		{"", ""},
	} {
		if got := UnquoteStr(tt.input); got != tt.want {
			t.Errorf("UnquoteStr(%q): got %q, want %q", tt.input, got, tt.want)
		}
	}
}

// TestPeeksUpToTwoAhead ports the test of src/tokenizer/char_reader.rs.
func TestPeeksUpToTwoAhead(t *testing.T) {
	t.Parallel()
	cr := newCharReader(strings.NewReader("ab"))
	check := func(step string, got charOption, want rune, wantOK bool) {
		t.Helper()
		if got.ok != wantOK || got.res.err != nil || (wantOK && got.res.c != want) {
			t.Errorf("%s: got %+v, want %q, %v", step, got, want, wantOK)
		}
	}
	check("peekSecond", cr.peekSecond(), 'b', true)
	check("peek", cr.peek(), 'a', true)
	check("next", cr.next(), 'a', true)
	check("peekSecond", cr.peekSecond(), 0, false)
	check("peek", cr.peek(), 'b', true)
	check("next", cr.next(), 'b', true)
	check("peek", cr.peek(), 0, false)
	check("peekSecond", cr.peekSecond(), 0, false)
	check("next", cr.next(), 0, false)
}
