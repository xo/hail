package syntax

// The tests in this file cover the places where the port departs from
// brush-parser on purpose, to read text as bash 5.3 does. docs/PORT.md
// lists the departures. brush_test.go shows how brush-parser reads the same
// texts, in TestDeparturesFromBrush.

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestNestedParensTime parses runs of "(" that never close (W25). bash
// answers at once. brush-parser takes time that doubles with each "(", so
// that 26 take about a second and 60 would take years. The cache of
// arithmeticExpressionPiece makes each answer come in well under a second.
func TestNestedParensTime(t *testing.T) {
	t.Parallel()
	inputs := []string{
		strings.Repeat("(", 60) + "\x01",
		strings.Repeat("(", 60),
		strings.Repeat("( ", 60) + "x",
		strings.Repeat("((", 30) + ")",
		strings.Repeat("(a;", 60),
		"f() " + strings.Repeat("(", 60),
		"for ((" + strings.Repeat("(", 60),
		strings.Repeat("(", 1000),
	}
	const limit = time.Second
	for _, input := range inputs {
		done := make(chan error, 1)
		start := time.Now()
		go func() {
			_, err := NewParser(strings.NewReader(input), DefaultParserOptions()).ParseProgram()
			done <- err
		}()
		select {
		case err := <-done:
			// None of the inputs is a whole command, so each is a syntax
			// error, as in bash.
			if err == nil {
				t.Errorf("%.20q...: parsed, want a syntax error", input)
			}
			t.Logf("%.20q... (%d bytes): %v", input, len(input), time.Since(start))
		case <-time.After(limit):
			t.Fatalf("%.20q... (%d bytes): no answer in %v", input, len(input), limit)
		}
	}
}

// TestNestedParensStillParse checks that the cache of W25 leaves deep
// arithmetic and nested subshells as they were.
func TestNestedParensStillParse(t *testing.T) {
	t.Parallel()
	const depth = 200
	for _, input := range []string{
		"((" + strings.Repeat("(", depth) + "1" + strings.Repeat(")", depth) + "))",
		strings.Repeat("( ", depth) + "x" + strings.Repeat(" )", depth),
	} {
		if _, err := NewParser(strings.NewReader(input), DefaultParserOptions()).ParseProgram(); err != nil {
			t.Errorf("%.20q...: %v", input, err)
		}
	}
}

// parameterPiece returns the piece of a parameter expansion of expr.
func parameterPiece(expr ParameterExpr) WordPiece {
	return &WordPieceParameterExpansion{Expr: expr}
}

// lastJob is the parameter $!.
func lastJob() Parameter {
	return &ParameterSpecial{Param: &SpecialParameterLastBackgroundProcessID{}}
}

// strPtr returns a pointer to s.
func strPtr(s string) *string { return &s }

// TestBracedLastBackgroundProcessID reads the forms of ${!...} (W29). bash
// reads "!" as an indirection only before a name, a digit, "@", "*", "#"
// or "?". Before anything else, it is the parameter $!. brush-parser reads
// every "!" as an indirection.
func TestBracedLastBackgroundProcessID(t *testing.T) {
	t.Parallel()
	named := func(name string) Parameter { return &ParameterNamed{Name: name} }
	tests := []struct {
		word string
		want WordPiece
	}{
		// bash: ${!} is $!.
		{"${!}", parameterPiece(&ParameterExprParameter{Parameter: lastJob()})},
		// bash: ${!-d} and ${!:-d} are $!, or d when no job ran.
		{"${!-d}", parameterPiece(&ParameterExprUseDefaultValues{
			Parameter: lastJob(), TestType: ParameterTestTypeUnset, DefaultValue: strPtr("d"),
		})},
		{"${!:-d}", parameterPiece(&ParameterExprUseDefaultValues{
			Parameter: lastJob(), TestType: ParameterTestTypeUnsetOrNull, DefaultValue: strPtr("d"),
		})},
		// bash: ${!-} is $!, and not the indirection of $-.
		{"${!-}", parameterPiece(&ParameterExprUseDefaultValues{
			Parameter: lastJob(), TestType: ParameterTestTypeUnset, DefaultValue: strPtr(""),
		})},
		// bash: ${!:1} is $! from its second digit.
		{"${!:1}", parameterPiece(&ParameterExprSubstring{
			Parameter: lastJob(), Offset: UnexpandedArithmeticExpr{Value: "1"},
		})},
		// bash: ${!+a} is a when a job ran.
		{"${!+a}", parameterPiece(&ParameterExprUseAlternativeValue{
			Parameter: lastJob(), TestType: ParameterTestTypeUnset, AlternativeValue: strPtr("a"),
		})},
		// bash: ${!x}, ${!1}, ${!#} and ${!?} are indirections.
		{"${!x}", parameterPiece(&ParameterExprParameter{Parameter: named("x"), Indirect: true})},
		{"${!1}", parameterPiece(&ParameterExprParameter{Parameter: &ParameterPositional{N: 1}, Indirect: true})},
		{"${!#}", parameterPiece(&ParameterExprParameter{
			Parameter: &ParameterSpecial{Param: &SpecialParameterPositionalParameterCount{}}, Indirect: true,
		})},
		{"${!?}", parameterPiece(&ParameterExprParameter{
			Parameter: &ParameterSpecial{Param: &SpecialParameterLastExitStatus{}}, Indirect: true,
		})},
		// bash: ${!$} and ${!!} are bad substitutions.
		{"${!$}", &WordPieceBadSubstitution{Text: "${!$}"}},
		{"${!!}", &WordPieceBadSubstitution{Text: "${!!}"}},
	}
	for _, tt := range tests {
		matchPieces(t, tt.word, pieceValues(mustParseWord(t, tt.word)), tt.want)
	}

	// In the POSIX mode, bash reads ${!#} as $! with a prefix removed.
	options := DefaultParserOptions()
	options.PosixMode = true
	pieces, err := ParseWord("${!#}", options)
	if err != nil {
		t.Fatalf("parsing ${!#} in the POSIX mode: %v", err)
	}
	matchPieces(t, "${!#}", pieceValues(pieces), parameterPiece(&ParameterExprRemoveSmallestPrefixPattern{
		Parameter: lastJob(), Pattern: strPtr(""),
	}))
}

// TestToggleCase reads ${x~} and ${x~~} (W29). bash changes the case of the
// first character, or of each character that the pattern matches.
// brush-parser does not read these forms.
func TestToggleCase(t *testing.T) {
	t.Parallel()
	x := &ParameterNamed{Name: "x"}
	tests := []struct {
		word string
		want WordPiece
	}{
		// bash: x=abC; ${x~} is AbC.
		{"${x~}", parameterPiece(&ParameterExprToggleCaseFirstChar{Parameter: x, Pattern: strPtr("")})},
		// bash: x=abC; ${x~~} is ABc.
		{"${x~~}", parameterPiece(&ParameterExprToggleCasePattern{Parameter: x, Pattern: strPtr("")})},
		// bash: x=abC; ${x~~[aC]} is Abc.
		{"${x~~[aC]}", parameterPiece(&ParameterExprToggleCasePattern{Parameter: x, Pattern: strPtr("[aC]")})},
		// bash: a=(ab cd); ${a[@]~} is Ab Cd.
		{"${a[@]~}", parameterPiece(&ParameterExprToggleCaseFirstChar{
			Parameter: &ParameterNamedWithAllIndices{Name: "a"}, Pattern: strPtr(""),
		})},
		// bash: r=x; ${!r~} changes the case of the first character of $x.
		{"${!r~}", parameterPiece(&ParameterExprToggleCaseFirstChar{
			Parameter: &ParameterNamed{Name: "r"}, Indirect: true, Pattern: strPtr(""),
		})},
	}
	for _, tt := range tests {
		matchPieces(t, tt.word, pieceValues(mustParseWord(t, tt.word)), tt.want)
	}
}

// TestBadSubstitution reads a ${...} that matches no form (W29). bash
// reports a bad substitution when the word expands, and not when it reads
// the word. brush-parser reads the text as text.
func TestBadSubstitution(t *testing.T) {
	t.Parallel()
	tests := []struct {
		word string
		want []WordPiece
	}{
		// bash: echo a${x!}b reports ${x!} as a bad substitution.
		{"a${x!}b", []WordPiece{textPiece("a"), &WordPieceBadSubstitution{Text: "${x!}"}, textPiece("b")}},
		{"${x y}", []WordPiece{&WordPieceBadSubstitution{Text: "${x y}"}}},
		{"${}", []WordPiece{&WordPieceBadSubstitution{Text: "${}"}}},
		// bash: a "{" needs a "}" of its own, so all of ${a{b}c} is bad.
		{"${a{b}c}", []WordPiece{&WordPieceBadSubstitution{Text: "${a{b}c}"}}},
		// bash: a quoted "}" does not close it.
		{`${a"}"b}`, []WordPiece{&WordPieceBadSubstitution{Text: `${a"}"b}`}}},
		// bash: the default of ${x:-${y!}} is ${y!}, which is bad only if
		// x is unset or empty.
		{"${x:-${y!}}", []WordPiece{parameterPiece(&ParameterExprUseDefaultValues{
			Parameter: &ParameterNamed{Name: "x"}, TestType: ParameterTestTypeUnsetOrNull, DefaultValue: strPtr("${y!}"),
		})}},
		// bash: a ${ that no "}" closes runs to the end, as in the body of
		// a here-document or in a prompt.
		{"a${x b", []WordPiece{textPiece("a"), &WordPieceBadSubstitution{Text: "${x b"}}},
		{`${x:+"a} $x`, []WordPiece{&WordPieceBadSubstitution{Text: `${x:+"a} $x`}}},
	}
	for _, tt := range tests {
		matchPieces(t, tt.word, pieceValues(mustParseWord(t, tt.word)), tt.want...)
	}
	// In double quotes too.
	pieces := mustParseWord(t, `"a${x!}b"`)
	if len(pieces) != 1 {
		t.Fatalf("got %d pieces, want 1", len(pieces))
	}
	dq, ok := pieces[0].Piece.(*WordPieceDoubleQuotedSequence)
	if !ok {
		t.Fatalf("got %s, want a double-quoted sequence", wordPiecesRON(pieceValues(pieces)))
	}
	matchPieces(t, `"a${x!}b"`, pieceValues(dq.Pieces), textPiece("a"), &WordPieceBadSubstitution{Text: "${x!}"}, textPiece("b"))
}

// TestArrayElementAppend reads [k]+=v in the value of an array (W29). bash
// adds v to the element k, as in a=([0]=1 [0]+=2), which gives a[0]=12.
// brush-parser reads [k]+=v as a value with no key.
func TestArrayElementAppend(t *testing.T) {
	t.Parallel()
	program := parseForTest(t, "a=([0]=1 [0]+=2 x [k]+=)")
	cmd := program.CompleteCommands[0].Items[0].AndOrList.First.Seq[0].(*CommandSimple)
	assignment := cmd.Command.Prefix.Items[0].(*CommandPrefixOrSuffixItemAssignmentWord).Assignment
	value, ok := assignment.Value.(*AssignmentValueArray)
	if !ok {
		t.Fatalf("got %T, want an array value", assignment.Value)
	}
	type element struct {
		key    string
		hasKey bool
		value  string
		append bool
	}
	want := []element{
		{"0", true, "1", false},
		{"0", true, "2", true},
		{"", false, "x", false},
		{"k", true, "", true},
	}
	if len(value.Elements) != len(want) {
		t.Fatalf("got %d elements, want %d", len(value.Elements), len(want))
	}
	for i, e := range value.Elements {
		got := element{value: e.Value.Value, append: e.Append}
		if e.Key != nil {
			got.key, got.hasKey = e.Key.Value, true
		}
		if got != want[i] {
			t.Errorf("element %d: got %+v, want %+v", i, got, want[i])
		}
	}
	if got, want := value.String(), "([0]=1 [0]+=2 x [k]+=)"; got != want {
		t.Errorf("String() = %q, want %q", got, want)
	}
}

// TestHereTagDollarQuotes reads a here tag written with $'...' or $"..."
// (W29). bash 5.3 ends the body at the tag with the quotes removed, and with
// the escapes of $'...' expanded, so <<$'E\x4fF' ends at the line EOF. The
// body is not expanded, because the tag is quoted. brush-parser removes the
// quotes but keeps the "$", so it looks for the line $EOF.
func TestHereTagDollarQuotes(t *testing.T) {
	t.Parallel()
	tests := []struct {
		tag, end string
	}{
		{`$'EOF'`, "EOF"},
		{`$"EOF"`, "EOF"},
		{`$'E\x4fF'`, "EOF"},
		{`E$'O\x41'F`, "EOAF"},
		{`$'a\'b'`, "a'b"},
		{`"$'x'"`, "$'x'"},
		{`'$"x"'`, `$"x"`},
		{`\$'x'`, "$x"},
	}
	for _, tt := range tests {
		if got := UnquoteHereTag(tt.tag); got != tt.end {
			t.Errorf("UnquoteHereTag(%q) = %q, want %q", tt.tag, got, tt.end)
		}
		input := "cat <<" + tt.tag + "\nbody $x\n" + tt.end + "\necho after\n"
		program := parseForTest(t, input)
		// The body ends at its tag, so echo after is the second command.
		if n := len(program.CompleteCommands); n != 2 {
			t.Errorf("%q: got %d complete commands, want 2", input, n)
			continue
		}
		cmd := program.CompleteCommands[0].Items[0].AndOrList.First.Seq[0].(*CommandSimple)
		redirect := cmd.Command.Suffix.Items[0].(*CommandPrefixOrSuffixItemIoRedirect).Redirect
		doc := redirect.(*IoRedirectHereDocument).Doc
		// The tree keeps the tag as it is written, as brush-parser does.
		if doc.HereEnd.Value != tt.tag || doc.Doc.Value != "body $x\n" || doc.RequiresExpansion {
			t.Errorf("%q: got the tag %q, the body %q and expansion %v, want %q, %q and false",
				input, doc.HereEnd.Value, doc.Doc.Value, doc.RequiresExpansion, tt.tag, "body $x\n")
		}
	}
}

// TestProcessSubstitutionInWord reads a process substitution that follows
// the text of a word. bash reads it as part of the word, so f=<(cmd) is an
// assignment and a<(cmd)b is one word. brush-parser ends the word before
// the "<", and reads an operator and a subshell. A process substitution
// that starts a word stays an operator and a subshell, as in brush.
func TestProcessSubstitutionInWord(t *testing.T) {
	t.Parallel()
	tests := []struct {
		input string
		words []string
	}{
		{"f=<(echo a)", []string{"f=<(echo a)"}},
		{"echo x<(true)y", []string{"echo", "x<(true)y"}},
		{"echo a>(cat) b", []string{"echo", "a>(cat)", "b"}},
		{"echo 2>(cat)", []string{"echo", "2>(cat)"}},
		{"cat a<(echo ')' $(x) \"(\")b c", []string{"cat", "a<(echo ')' $(x) \"(\")b", "c"}},
		{"echo a<(b)<(c)", []string{"echo", "a<(b)<(c)"}},
		{"echo a<(b\n)", []string{"echo", "a<(b\n)"}},
		// These stay as they were: a process substitution that starts a
		// word, a quoted "<", a redirection and arithmetic.
		{"cat <(true)", []string{"cat", "<", "(", "true", ")"}},
		{`echo a\<b "a<(b)"`, []string{"echo", `a\<b`, `"a<(b)"`}},
		{"echo a<b", []string{"echo", "a", "<", "b"}},
		{"((x<(1)))", []string{"(", "(", "x", "<", "(", "1", ")", ")", ")"}},
		{"echo $((x<(1)))", []string{"echo", "$((x<(1)))"}},
	}
	for _, tt := range tests {
		tokens, err := UncachedTokenizeStr(tt.input, DefaultTokenizerOptions())
		if err != nil {
			t.Errorf("%q: %v", tt.input, err)
			continue
		}
		var words []string
		for _, tok := range tokens {
			words = append(words, tok.Str())
		}
		if !slices.Equal(words, tt.words) {
			t.Errorf("%q: got the tokens %q, want %q", tt.input, words, tt.words)
		}
	}

	pieces := []struct {
		word string
		want []WordPiece
	}{
		{"x<(true)y", []WordPiece{
			&WordPieceText{Text: "x"},
			&WordPieceProcessSubstitution{Kind: ProcessSubstitutionKindRead, Command: "true"},
			&WordPieceText{Text: "y"},
		}},
		{"a>(cat >&2)", []WordPiece{
			&WordPieceText{Text: "a"},
			&WordPieceProcessSubstitution{Kind: ProcessSubstitutionKindWrite, Command: "cat >&2"},
		}},
		{"<(a)<(b)", []WordPiece{
			&WordPieceProcessSubstitution{Kind: ProcessSubstitutionKindRead, Command: "a"},
			&WordPieceProcessSubstitution{Kind: ProcessSubstitutionKindRead, Command: "b"},
		}},
		// A "<(" that no ")" closes is text, and a tilde after a process
		// substitution is text.
		{"a<(b", []WordPiece{&WordPieceText{Text: "a"}, &WordPieceText{Text: "<("}, &WordPieceText{Text: "b"}}},
		{"<(a)~", []WordPiece{
			&WordPieceProcessSubstitution{Kind: ProcessSubstitutionKindRead, Command: "a"},
			&WordPieceText{Text: "~"},
		}},
		// In quotes, after a backslash and in ${...}, it is text.
		{`"<(a)"\<(b)`, nil},
		{"${x:-<(a)}", nil},
	}
	for _, tt := range pieces {
		got, err := ParseWord(tt.word, DefaultParserOptions())
		if err != nil {
			t.Errorf("ParseWord(%q): %v", tt.word, err)
			continue
		}
		if tt.want == nil {
			for _, p := range got {
				if _, ok := p.Piece.(*WordPieceProcessSubstitution); ok {
					t.Errorf("ParseWord(%q): got a process substitution, want none", tt.word)
				}
			}
			continue
		}
		if len(got) != len(tt.want) {
			t.Errorf("ParseWord(%q): got %d pieces, want %d", tt.word, len(got), len(tt.want))
			continue
		}
		for i := range got {
			g, w := &ron{}, &ron{}
			g.node(got[i].Piece)
			w.node(tt.want[i])
			if g.String() != w.String() {
				t.Errorf("ParseWord(%q): piece %d is %s, want %s", tt.word, i, g, w)
			}
		}
	}

	// f=<(echo a) is an assignment, whose value is the word <(echo a).
	program := parseForTest(t, "f=<(echo a)")
	cmd := program.CompleteCommands[0].Items[0].AndOrList.First.Seq[0].(*CommandSimple)
	item, ok := cmd.Command.Prefix.Items[0].(*CommandPrefixOrSuffixItemAssignmentWord)
	if !ok {
		t.Fatalf("f=<(echo a): got %T, want an assignment", cmd.Command.Prefix.Items[0])
	}
	if v, ok := item.Assignment.Value.(*AssignmentValueScalar); !ok || v.Word.Value != "<(echo a)" {
		t.Errorf("f=<(echo a): got the value %v, want <(echo a)", item.Assignment.Value)
	}
}

// TestCaseInCommandSubstitution reads a case command inside $(...). bash
// parses the command, so the ")" that ends a pattern, and the "(" that can
// start one, close and open nothing. brush-parser counts them, and ends
// the command substitution at the ")" of the first pattern.
func TestCaseInCommandSubstitution(t *testing.T) {
	t.Parallel()
	tests := []struct {
		input string
		words []string
	}{
		{"echo $(case a in a) echo x; esac ) b", []string{"echo", "$(case a in a) echo x; esac )", "b"}},
		{"echo $(while :; do case $HOME in /*) echo abs ;; esac; done)", []string{"echo", "$(while :; do case $HOME in /*) echo abs ;; esac; done)"}},
		{"echo $(case a in (a) echo ok;; esac)", []string{"echo", "$(case a in (a) echo ok;; esac)"}},
		{": $(case x in x) ;; x) esac)", []string{":", "$(case x in x) ;; x) esac)"}},
		{": $(case x in x|y) a() { echo a; } esac)", []string{":", "$(case x in x|y) a() { echo a; } esac)"}},
		{": $(case x in (x) case y in (y) echo a;; esac ;; (y) foo;; esac)", []string{":", "$(case x in (x) case y in (y) echo a;; esac ;; (y) foo;; esac)"}},
		{"echo $(case a in\n a) echo k;;\n b) (echo l)\nesac) c", []string{"echo", "$(case a in\n a) echo k;;\n b) (echo l)\nesac)", "c"}},
		// A word case that is not a command opens no case.
		{"echo $(echo case a in a) b", []string{"echo", "$(echo case a in a)", "b"}},
		{"echo $(f() (x)) $( (a) )", []string{"echo", "$(f() (x))", "$( (a) )"}},
	}
	for _, tt := range tests {
		tokens, err := UncachedTokenizeStr(tt.input, DefaultTokenizerOptions())
		if err != nil {
			t.Errorf("%q: %v", tt.input, err)
			continue
		}
		var words []string
		for _, tok := range tokens {
			words = append(words, tok.Str())
		}
		if !slices.Equal(words, tt.words) {
			t.Errorf("%q: got the tokens %q, want %q", tt.input, words, tt.words)
		}
	}
	pieces, err := ParseWord(`"$(case x in x) echo matched;; esac)"`, DefaultParserOptions())
	if err != nil {
		t.Fatal(err)
	}
	inner := pieces[0].Piece.(*WordPieceDoubleQuotedSequence).Pieces
	if c, ok := inner[0].Piece.(*WordPieceCommandSubstitution); !ok || c.Command != "case x in x) echo matched;; esac" || len(inner) != 1 {
		t.Errorf("got the pieces %#v, want one command substitution of all the case", inner)
	}
}

// TestEsacIsNoPattern reads esac where a pattern of case can start. bash
// reads it as the end of the case without a "(" before it, and as a
// pattern after a "(". brush-parser reads it as a pattern in both places.
func TestEsacIsNoPattern(t *testing.T) {
	t.Parallel()
	for _, input := range []string{"case x in esac) echo done; esac", "case esac in esac) ;; *) echo x;; esac", "case x in esac|x) ;; esac"} {
		_, err := NewParser(strings.NewReader(input), DefaultParserOptions()).ParseProgram()
		var near ErrParsingNear
		if !errors.As(err, &near) {
			t.Errorf("%q: got %v, want a syntax error", input, err)
		}
	}
	for _, input := range []string{"case x in (esac) echo done;; esac", "case x in x|esac) ;; esac", "case x in x) echo esac;; esac"} {
		if _, err := NewParser(strings.NewReader(input), DefaultParserOptions()).ParseProgram(); err != nil {
			t.Errorf("%q: %v", input, err)
		}
	}
}

// TestSpecialParameterLength reads ${#-} and the forms near it. bash reads
// ${#-} and ${#?} as the length of $- and of $?, and ${#%}, ${#:}, ${#=},
// ${#+}, ${#/} and a ${#...} that changes case as bad substitutions.
// brush-parser reads each of them as $# with an operator.
func TestSpecialParameterLength(t *testing.T) {
	t.Parallel()
	tests := []struct {
		word string
		want string
	}{
		{"${#-}", "ParameterLength(\n        parameter: Special(CurrentOptionFlags)"},
		{"${#?}", "ParameterLength(\n        parameter: Special(LastExitStatus)"},
		{"${#%}", `BadSubstitution("${#%}")`},
		{"${#:}", `BadSubstitution("${#:}")`},
		{"${#=}", `BadSubstitution("${#=}")`},
		{"${#+}", `BadSubstitution("${#+}")`},
		{"${#/}", `BadSubstitution("${#/}")`},
		{"${#^x}", `BadSubstitution("${#^x}")`},
		{"${#,}", `BadSubstitution("${#,}")`},
		// These keep the forms of brush: $# with an operand.
		{"${#-x}", "UseDefaultValues("},
		{"${#:-}", "UseDefaultValues("},
		{"${##}", "ParameterLength("},
		{"${#//}", "ReplaceSubstring("},
	}
	for _, tt := range tests {
		pieces, err := ParseWord(tt.word, DefaultParserOptions())
		if err != nil {
			t.Errorf("ParseWord(%q): %v", tt.word, err)
			continue
		}
		r := &ron{}
		parseTestResults{input: tt.word, result: pieces}.ron(r)
		if !strings.Contains(r.String(), tt.want) {
			t.Errorf("ParseWord(%q) gives\n%s\nwhich does not hold %q", tt.word, r, tt.want)
		}
	}
}

// TestHereDocCutAtClose reads a here-document in $(...) whose body ends at
// a line of the tag and the ")" that closes the command substitution, as
// "EOF)" does. bash ends the body there, and warns that the body ends at
// the end of the file. brush-parser reads on to the end of the input, and
// finds no end tag. The text of the command substitution puts the tag on a
// line of its own, and Reader notes the cut, for the warning.
func TestHereDocCutAtClose(t *testing.T) {
	t.Parallel()
	tests := []struct {
		input string
		words []string
	}{
		{"x=$(cat <<EOF\nhi\nEOF)\necho $x\n", []string{"x=$(cat <<EOF\nhi\nEOF\n)", "\n", "echo", "$x", "\n"}},
		{"x=$(cat <<EOF\nhi\nEOF )\n", []string{"x=$(cat <<EOF\nhi\nEOF\n )", "\n"}},
		{"echo $(\ncat <<\\)\nhi\n))\n", []string{"echo", "$(\ncat <<\\)\nhi\n)\n)", "\n"}},
		// A line of the tag alone still ends the body.
		{"x=$(cat <<EOF\nhi\nEOF\n)\n", []string{"x=$(cat <<EOF\nhi\nEOF\n)", "\n"}},
	}
	for _, tt := range tests {
		tokens, err := UncachedTokenizeStr(tt.input, DefaultTokenizerOptions())
		if err != nil {
			t.Errorf("%q: %v", tt.input, err)
			continue
		}
		var words []string
		for _, tok := range tokens {
			words = append(words, tok.Str())
		}
		if !slices.Equal(words, tt.words) {
			t.Errorf("%q: got the tokens %q, want %q", tt.input, words, tt.words)
		}
	}
	// Outside $(...), the body goes on.
	if _, err := UncachedTokenizeStr("cat <<EOF\nhi\nEOF)\n", DefaultTokenizerOptions()); err == nil {
		t.Error("cat <<EOF with the line EOF): got no error, want an unterminated here-document")
	}
	rd := NewReader(strings.NewReader("echo a\nx=$(cat <<EOF\nhi\nEOF)\necho b\n"))
	var cuts []HereDocCut
	for {
		u, err := rd.ReadCommand(DefaultParserOptions())
		if err != nil {
			break
		}
		cuts = append(cuts, u.HereDocCuts...)
	}
	if want := []HereDocCut{{Tag: "EOF", Line: 1, EndLine: 3}}; !slices.Equal(cuts, want) {
		t.Errorf("got the cuts %+v, want %+v", cuts, want)
	}
}

// TestPosixQuoteInBracedWord reads a "'" in a ${...} in double quotes in
// the POSIX mode. bash reads it as text in the word of an operator that
// takes no pattern, such as the + of "${x+'a}", and as a quote after an
// operator that takes one, such as the # of "${x#'a'}". brush-parser reads
// it as a quote in every mode.
func TestPosixQuoteInBracedWord(t *testing.T) {
	t.Parallel()
	posix := DefaultParserOptions()
	posix.PosixMode = true
	tests := []struct {
		input string
		words []string
	}{
		{`echo "foo ${IFS+'bar} baz"`, []string{"echo", `"foo ${IFS+'bar} baz"`}},
		{`echo "${IFS+'}'z}"`, []string{"echo", `"${IFS+'}'z}"`}},
		{`echo "${x#'}'}"`, []string{"echo", `"${x#'}'}"`}},
		{`echo ${IFS+'}'z}`, []string{"echo", `${IFS+'}'z}`}},
	}
	for _, tt := range tests {
		tokens, err := UncachedTokenizeStr(tt.input, posix.TokenizerOptions())
		if err != nil {
			t.Errorf("%q: %v", tt.input, err)
			continue
		}
		var words []string
		for _, tok := range tokens {
			words = append(words, tok.Str())
		}
		if !slices.Equal(words, tt.words) {
			t.Errorf("%q: got the tokens %q, want %q", tt.input, words, tt.words)
		}
	}
	// Outside the POSIX mode, the "'" of "foo ${IFS+'bar} baz" is a quote,
	// which the input does not close.
	if _, err := UncachedTokenizeStr(`echo "foo ${IFS+'bar} baz"`, DefaultTokenizerOptions()); err == nil {
		t.Error(`"foo ${IFS+'bar} baz": got no error outside the POSIX mode`)
	}

	pieces := []struct {
		word string
		want string
	}{
		// The word of + ends at the first "}".
		{`"${IFS+'}'z}"`, `alternative_value: Some("\'")`},
		{`"${IFS:-'a}"`, `default_value: Some("\'a")`},
		// After # the "'" is a quote.
		{`"${x#'}'}"`, `pattern: Some("\'}\'")`},
		// Outside double quotes it is a quote.
		{`${IFS+'}'z}`, `alternative_value: Some("\'}\'z")`},
	}
	for _, tt := range pieces {
		got, err := ParseWord(tt.word, posix)
		if err != nil {
			t.Errorf("ParseWord(%q): %v", tt.word, err)
			continue
		}
		r := &ron{}
		parseTestResults{input: tt.word, result: got}.ron(r)
		if !strings.Contains(r.String(), tt.want) {
			t.Errorf("ParseWord(%q) gives\n%s\nwhich does not hold %q", tt.word, r, tt.want)
		}
	}
	if got, err := ParseHeredoc("${IFS+'}'z}\n", posix); err != nil || len(got) != 2 {
		t.Errorf("ParseHeredoc: got %d pieces, %v; want the expansion and the text after it", len(got), err)
	}
}

// TestArrayAfterName reads the assignment of an array after the name of a
// command. bash reads it only after alias, declare, export, local,
// readonly, typeset, eval and let, and reports a syntax error at the "("
// after any other name. brush-parser reads it after any name.
func TestArrayAfterName(t *testing.T) {
	t.Parallel()
	for _, input := range []string{"declare a=(1 2)", "local -a a=(x)", "export a=(1)", "eval a=(1)", "let a=(1)", "a=(1) echo", "declare -a b a=(1)"} {
		if _, err := NewParser(strings.NewReader(input), DefaultParserOptions()).ParseProgram(); err != nil {
			t.Errorf("%q: %v", input, err)
		}
	}
	tests := []struct {
		input string
		col   int
	}{
		{"echo a=(1 2)", 8},
		{"printf %s -a a=(a 'b  c')", 16},
		{"command declare a=(1)", 19},
		{"f x a=(1\n2)", 7},
		{"echo a=(1", 8},
	}
	for _, tt := range tests {
		_, err := NewParser(strings.NewReader(tt.input), DefaultParserOptions()).ParseProgram()
		near, ok := err.(ErrParsingNear)
		if !ok || near.Position.Column != tt.col {
			t.Errorf("%q: got %v, want a syntax error at the column %d", tt.input, err, tt.col)
		}
	}
}

// TestReaderSubscript reads the subscript of an array element in an
// assignment with Reader. bash reads it as one piece of the word, blanks,
// parentheses and all, where an assignment can come, and in the value of
// an array. brush-parser ends the word at the blank or at the "(". Only
// Reader departs: its expander of aliases knows where a command can
// start.
func TestReaderSubscript(t *testing.T) {
	t.Parallel()
	tests := []struct {
		input string
		want  string
	}{
		{"a[7 + 8]=\"test 2\"", `a[7 + 8]="test 2"`},
		{"c[(1)]=x", "c[(1)]=x"},
		{"x=1 a[1 + 2]=z", "x=1 a[1 + 2]=z"},
		{"a=([1 + 1]=y [k]=v)", "a=([1 + 1]=y [k]=v)"},
		{"a[$(echo ']') + 1]=q", "a[$(echo ']') + 1]=q"},
		// An argument and a test are not assignments.
		{"echo a[1 2]", "echo a[1 2]"},
		{"[ 1 = 1 ]", "[ 1 = 1 ]"},
	}
	for _, tt := range tests {
		u, err := NewReader(strings.NewReader(tt.input)).ReadCommand(DefaultParserOptions())
		if err != nil {
			t.Errorf("%q: %v", tt.input, err)
			continue
		}
		if got := u.Program.String(); got != tt.want {
			t.Errorf("%q: got %q, want %q", tt.input, got, tt.want)
		}
	}
	cmd := func(input string) *SimpleCommand {
		u, err := NewReader(strings.NewReader(input)).ReadCommand(DefaultParserOptions())
		if err != nil {
			t.Fatalf("%q: %v", input, err)
		}
		return &u.Program.CompleteCommands[0].Items[0].AndOrList.First.Seq[0].(*CommandSimple).Command
	}
	if c := cmd("a[7 + 8]=x"); c.Prefix == nil || len(c.Prefix.Items) != 1 || c.WordOrName != nil {
		t.Errorf("a[7 + 8]=x: got %+v, want one assignment", c)
	}
	if c := cmd("echo a[1 2]"); c.Suffix == nil || len(c.Suffix.Items) != 2 {
		t.Errorf("echo a[1 2]: got %+v, want two words after echo", c)
	}
	_, err := NewReader(strings.NewReader("a[1 + 1")).ReadCommand(DefaultParserOptions())
	var tok ErrTokenizing
	if !errors.As(err, &tok) || tok.Inner != (ErrUnterminatedSubscript{Pos: Position{Offset: 7, Line: 1, Column: 8}}) {
		t.Errorf("a[1 + 1: got %v, want an unterminated subscript", err)
	}
}

// TestTildePrefixEnd parses tilde prefixes. As in bash, a tilde prefix runs
// to the next "/" or ":", or to the end of the word. brush ends it at ";"
// and "}" too, so that ~;x and ~} expand.
func TestTildePrefixEnd(t *testing.T) {
	t.Parallel()
	tests := []struct {
		input string
		tilde bool
	}{
		{"~", true},
		{"~/x", true},
		{"~:x", true},
		{"~user/x", true},
		{"~;x", false},
		{"~}", false},
		{"~;", false},
	}
	for _, tt := range tests {
		pieces, err := ParseWord(tt.input, DefaultParserOptions())
		if err != nil {
			t.Errorf("%q: %v", tt.input, err)
			continue
		}
		_, got := pieces[0].Piece.(*WordPieceTildeExpansion)
		if got != tt.tilde {
			t.Errorf("%q: got a tilde expansion %t, want %t", tt.input, got, tt.tilde)
		}
	}
}

// TestBackquoteInDoubleQuotes parses `...` in double quotes. As in bash,
// a backslash before a '"' in it is removed. brush keeps it. Outside double
// quotes, the backslash stays.
func TestBackquoteInDoubleQuotes(t *testing.T) {
	t.Parallel()
	tests := []struct {
		input, want string
	}{
		{"\"`echo \\\"q\\\"`\"", `echo "q"`},
		{"\"`echo 'a\\\"b'`\"", `echo 'a"b'`},
		{"\"`echo \\$x`\"", `echo $x`},
		{"`echo \\\"q\\\"`", `echo \"q\"`},
	}
	for _, tt := range tests {
		pieces, err := ParseWord(tt.input, DefaultParserOptions())
		if err != nil {
			t.Errorf("%q: %v", tt.input, err)
			continue
		}
		piece := pieces[0].Piece
		if dq, ok := piece.(*WordPieceDoubleQuotedSequence); ok {
			piece = dq.Pieces[0].Piece
		}
		got, ok := piece.(*WordPieceBackquotedCommandSubstitution)
		if !ok || got.Command != tt.want {
			t.Errorf("%q: got %#v, want the command %q", tt.input, piece, tt.want)
		}
	}
}

// TestIndirectArrayTransform parses ${!name[@]...}. It lists the keys only
// when the "}" follows. Otherwise, as in bash, "!" is an indirection. brush
// makes ${!a[@]@Q} a bad substitution.
func TestIndirectArrayTransform(t *testing.T) {
	t.Parallel()
	expr := func(input string) ParameterExpr {
		pieces, err := ParseWord(input, DefaultParserOptions())
		if err != nil {
			t.Fatalf("%q: %v", input, err)
		}
		p, ok := pieces[0].Piece.(*WordPieceParameterExpansion)
		if !ok {
			t.Fatalf("%q: got %#v, want a parameter expansion", input, pieces[0].Piece)
		}
		return p.Expr
	}
	if e, ok := expr("${!a[@]}").(*ParameterExprMemberKeys); !ok || e.VariableName != "a" {
		t.Errorf("${!a[@]}: got %#v, want the keys of a", e)
	}
	if e, ok := expr("${!a[*]@Q}").(*ParameterExprTransform); !ok || !e.Indirect {
		t.Errorf("${!a[*]@Q}: got %#v, want an indirect transform", e)
	}
	if e, ok := expr("${!a[@]:1}").(*ParameterExprSubstring); !ok || !e.Indirect {
		t.Errorf("${!a[@]:1}: got %#v, want an indirect substring", e)
	}
}

// TestSlashStartsPattern parses ${x//pattern/text}. As in bash, a "/" that
// starts the pattern is a part of it. brush reads an empty pattern.
func TestSlashStartsPattern(t *testing.T) {
	t.Parallel()
	text := func(s string) *string { return &s }
	tests := []struct {
		input, pattern string
		replacement    *string
	}{
		{"${a///a/}", "/a", text("")},
		{"${a///}", "/", nil},
		{"${a/#/x/y}", "", text("x/y")},
	}
	for _, tt := range tests {
		pieces, err := ParseWord(tt.input, DefaultParserOptions())
		if err != nil {
			t.Errorf("%q: %v", tt.input, err)
			continue
		}
		p, _ := pieces[0].Piece.(*WordPieceParameterExpansion)
		e, ok := p.Expr.(*ParameterExprReplaceSubstring)
		if !ok {
			t.Errorf("%q: got %#v, want a replacement", tt.input, pieces[0].Piece)
			continue
		}
		if e.Pattern != tt.pattern || (e.Replacement == nil) != (tt.replacement == nil) || e.Replacement != nil && *e.Replacement != *tt.replacement {
			t.Errorf("%q: got the pattern %q and the replacement %v, want %q and %v", tt.input, e.Pattern, e.Replacement, tt.pattern, tt.replacement)
		}
	}
}

// TestSubstringTernary parses ${x:offset:length} whose offset or length
// holds the conditional operator. As in bash, a ":" that ends a "?" does
// not end the offset. brush ends it at the first ":".
func TestSubstringTernary(t *testing.T) {
	t.Parallel()
	tests := []struct {
		input, offset, length string
	}{
		{"${s:j?1:0:j}", "j?1:0", "j"},
		{"${s:j?(x?1:0):0:j}", "j?(x?1:0):0", "j"},
		{"${s:0:j?2:3}", "0", "j?2:3"},
		{"${s:(j?1:0):j}", "(j?1:0)", "j"},
		{"${s:1:2}", "1", "2"},
	}
	for _, tt := range tests {
		pieces, err := ParseWord(tt.input, DefaultParserOptions())
		if err != nil {
			t.Errorf("%q: %v", tt.input, err)
			continue
		}
		p, _ := pieces[0].Piece.(*WordPieceParameterExpansion)
		e, ok := p.Expr.(*ParameterExprSubstring)
		if !ok || e.Offset.Value != tt.offset || e.Length == nil || e.Length.Value != tt.length {
			t.Errorf("%q: got %#v, want the offset %q and the length %q", tt.input, pieces[0].Piece, tt.offset, tt.length)
		}
	}
}

// TestBraceAroundParameter parses a word for brace expansion with a ${...}
// that holds braces. As in bash, the ${...} runs to the "}" that matches
// its "{". brush ends it at the first "}".
func TestBraceAroundParameter(t *testing.T) {
	t.Parallel()
	pieces, err := ParseBraceExpansions("x{a,${u:-{1..2}}}y", DefaultParserOptions())
	if err != nil {
		t.Fatal(err)
	}
	if len(pieces) != 3 {
		t.Fatalf("got %d pieces, want 3: %#v", len(pieces), pieces)
	}
	e, ok := pieces[1].(*BraceExpressionOrTextExpr)
	if !ok || len(e.Expr) != 2 {
		t.Fatalf("got %#v, want a brace expression of two members", pieces[1])
	}
	m, ok := e.Expr[1].(*BraceExpressionMemberChild)
	if !ok || len(m.Children) != 1 {
		t.Fatalf("got %#v, want one child", e.Expr[1])
	}
	if text, ok := m.Children[0].(*BraceExpressionOrTextText); !ok || text.Text != "${u:-{1..2}}" {
		t.Errorf("got %#v, want the text ${u:-{1..2}}", m.Children[0])
	}
}

// TestFunctionSubstitution reads the ${ command; } and ${| command; } of
// bash 5.3 (W42). The "}" that ends one is a "}" where a reserved word can
// be. brush-parser reads a parameter expansion, and fails.
func TestFunctionSubstitution(t *testing.T) {
	t.Parallel()
	funsub := func(command string, value bool) WordPiece {
		return &WordPieceFunctionSubstitution{Command: command, Value: value}
	}
	tests := []struct {
		word string
		want []WordPiece
	}{
		{"${ echo a; }", []WordPiece{funsub(" echo a; ", false)}},
		{"A${ echo a; }B", []WordPiece{textPiece("A"), funsub(" echo a; ", false), textPiece("B")}},
		{"${|REPLY=4;}", []WordPiece{funsub("REPLY=4;", true)}},
		{"${\techo a\n}", []WordPiece{funsub("\techo a\n", false)}},
		// bash: a "}" inside a word does not end it, so this prints a}b.
		{"${ echo a}b; }", []WordPiece{funsub(" echo a}b; ", false)}},
		// bash: a group command needs its own "}".
		{"${ { echo x; }; }", []WordPiece{funsub(" { echo x; }; ", false)}},
		{`${ echo "}"; }`, []WordPiece{funsub(` echo "}"; `, false)}},
		// bash: a "}" after the ")" of a subshell ends it.
		{"${ ( shift) }", []WordPiece{funsub(" ( shift) ", false)}},
		{"${ case a in a) echo c;; esac; }", []WordPiece{funsub(" case a in a) echo c;; esac; ", false)}},
		{"${ echo X${ echo n; }Y; }", []WordPiece{funsub(" echo X${ echo n; }Y; ", false)}},
		{"${  }", []WordPiece{funsub("  ", false)}},
	}
	for _, tt := range tests {
		matchPieces(t, tt.word, pieceValues(mustParseWord(t, tt.word)), tt.want...)
	}
	// The tokenizer keeps it in one word, with the text after it.
	for _, tt := range []struct {
		input string
		words []string
	}{
		{"echo ${ echo a; }b c", []string{"echo", "${ echo a; }b", "c"}},
		{"echo \"${ echo a; }\" c", []string{"echo", "\"${ echo a; }\"", "c"}},
		{"echo ${ echo a; } }", []string{"echo", "${ echo a; }", "}"}},
		{"x=${ { echo x; }; } y", []string{"x=${ { echo x; }; }", "y"}},
	} {
		tokens, err := UncachedTokenizeStr(tt.input, DefaultTokenizerOptions())
		if err != nil {
			t.Errorf("%q: %v", tt.input, err)
			continue
		}
		if got := tokenStrs(tokens); !slices.Equal(got, tt.words) {
			t.Errorf("%q: got the tokens %q, want %q", tt.input, got, tt.words)
		}
	}
	// bash: unexpected EOF while looking for matching `}'.
	if _, err := UncachedTokenizeStr("echo ${ echo a }", DefaultTokenizerOptions()); !isTokenizerErr[ErrUnterminatedFunctionSubstitution](err) {
		t.Errorf("got %#v, want ErrUnterminatedFunctionSubstitution", err)
	}
}

// TestProcessSubstitutionStartsWord reads a process substitution that
// starts a word, with text that touches it, as one word, as bash does
// (W41). bash prints /dev/fd/63x for echo <(true)x. brush ends the word
// after the ")".
func TestProcessSubstitutionStartsWord(t *testing.T) {
	t.Parallel()
	tests := []struct {
		input string
		words []string
	}{
		{"echo <(true)x", []string{"echo", "<(true)x"}},
		{"echo <(a)<(b) c", []string{"echo", "<(a)<(b)", "c"}},
		{`echo <(a)"q"`, []string{"echo", `<(a)"q"`}},
	}
	for _, tt := range tests {
		u, err := NewReader(strings.NewReader(tt.input)).ReadCommand(DefaultParserOptions())
		if err != nil {
			t.Errorf("%q: %v", tt.input, err)
			continue
		}
		c := u.Program.CompleteCommands[0].Items[0].AndOrList.First.Seq[0].(*CommandSimple).Command
		words := []string{c.WordOrName.Value}
		for _, item := range c.Suffix.Items {
			w, ok := item.(*CommandPrefixOrSuffixItemWord)
			if !ok {
				t.Errorf("%q: got the item %#v, want a word", tt.input, item)
				continue
			}
			words = append(words, w.Word.Value)
		}
		if !slices.Equal(words, tt.words) {
			t.Errorf("%q: got the words %q, want %q", tt.input, words, tt.words)
		}
	}
	// A process substitution that is a whole word stays an item of its
	// own, as in brush.
	u, err := NewReader(strings.NewReader("cat <(a) b")).ReadCommand(DefaultParserOptions())
	if err != nil {
		t.Fatal(err)
	}
	c := u.Program.CompleteCommands[0].Items[0].AndOrList.First.Seq[0].(*CommandSimple).Command
	if _, ok := c.Suffix.Items[0].(*CommandPrefixOrSuffixItemProcessSubstitution); !ok {
		t.Errorf("cat <(a) b: got %#v, want a process substitution", c.Suffix.Items[0])
	}
	// In the value of an array, it is an element.
	if got := mustReadCommand(t, "a=(<(true) b)", DefaultParserOptions()); got != "a=(<(true) b)" {
		t.Errorf("a=(<(true) b): got %q", got)
	}
}

// mustReadCommand reads the command input with the options, and returns
// its tree as text.
func mustReadCommand(t *testing.T, input string, options ParserOptions) string {
	t.Helper()
	u, err := NewReader(strings.NewReader(input)).ReadCommand(options)
	if err != nil {
		t.Fatalf("%q: %v", input, err)
	}
	return strings.TrimSuffix(u.Program.String(), "\n")
}

// TestSelectCommand parses a select command, as bash does. brush-parser
// has no select.
func TestSelectCommand(t *testing.T) {
	t.Parallel()
	program := parseForTest(t, "select x in a b; do echo $x; done")
	c, ok := program.CompleteCommands[0].Items[0].AndOrList.First.Seq[0].(*CommandCompound)
	if !ok {
		t.Fatalf("got %#v, want a compound command", program.CompleteCommands[0].Items[0].AndOrList.First.Seq[0])
	}
	sel, ok := c.Command.(*CompoundCommandSelectClause)
	if !ok || sel.Command.VariableName != "x" || len(sel.Command.Values) != 2 {
		t.Fatalf("got %#v, want select x in a b", c.Command)
	}
	if got, want := sel.String(), "select x in a b;\ndo\n    echo $x\ndone"; !strings.HasPrefix(got, "select x in a b;\n") {
		t.Errorf("got %q, want %q", got, want)
	}
	// An in with no words is a list of no words, for for and select.
	for _, input := range []string{"for x in; do :; done", "select x in; do :; done"} {
		c := parseForTest(t, input).CompleteCommands[0].Items[0].AndOrList.First.Seq[0].(*CommandCompound)
		var loop ForClauseCommand
		switch cc := c.Command.(type) {
		case *CompoundCommandForClause:
			loop = cc.Command
		case *CompoundCommandSelectClause:
			loop = cc.Command
		}
		if loop.Values == nil {
			t.Errorf("%q: got no list, want an empty list", input)
		}
	}
}

// TestExtglobInCondPattern reads the pattern after the == of [[ ]] with
// extended globs, even when they are off, as bash does. brush reads it
// only with extglob on.
func TestExtglobInCondPattern(t *testing.T) {
	t.Parallel()
	options := DefaultParserOptions()
	options.EnableExtendedGlobbing = false
	for _, input := range []string{"[[ ab == @(a|x)b ]]", "[[ ab != !(c) ]]", "[[ ab = +(a)b ]]"} {
		if _, err := NewReader(strings.NewReader(input)).ReadCommand(options); err != nil {
			t.Errorf("%q: %v", input, err)
		}
	}
	// Elsewhere, the "(" is still a syntax error.
	for _, input := range []string{"[[ @(a) == a ]]", "case a in @(a)) ;; esac"} {
		if _, err := NewReader(strings.NewReader(input)).ReadCommand(options); err == nil {
			t.Errorf("%q: parsed, want a syntax error", input)
		}
	}
}

// TestAliasInCommandSubstitution expands the aliases of the command of a
// command substitution as the Reader reads it, in the POSIX mode only, as
// bash does. brush expands no alias.
func TestAliasInCommandSubstitution(t *testing.T) {
	t.Parallel()
	aliases := map[string]string{"switch": "case", "nest": "(", "short": "echo ok )"}
	options := DefaultParserOptions()
	options.Aliases = func(name string) (string, bool) { v, ok := aliases[name]; return v, ok }
	options.PosixMode = true
	tests := []struct{ input, want string }{
		{"echo $( switch foo in foo) echo ok;; esac )", "echo $( case foo in foo) echo ok;; esac )"},
		{"echo $( nest echo ok ) )", "echo $( ( echo ok ) )"},
		{"echo $( short\n", "echo $( echo ok )"},
		{"echo ${ switch a in a) echo b;; esac; }", "echo ${ case a in a) echo b;; esac; }"},
	}
	for _, tt := range tests {
		if got := mustReadCommand(t, tt.input, options); got != tt.want {
			t.Errorf("%q: got %q, want %q", tt.input, got, tt.want)
		}
	}
	// Outside the POSIX mode, the aliases expand when the command runs,
	// so the ")" of the pattern ends the command substitution, as in bash.
	options.PosixMode = false
	if got := mustReadCommand(t, "echo $( nest echo ok )", options); got != "echo $( nest echo ok )" {
		t.Errorf("got %q, want the text as written", got)
	}
	if _, err := NewReader(strings.NewReader("echo $( switch foo in foo) echo ok;; esac )")).ReadCommand(options); err == nil {
		t.Errorf("parsed, want a syntax error at ;;")
	}
}

// TestSubstSyntaxAtRead finds a syntax error in the command of a command
// substitution as the Reader reads it, as bash does. brush finds it when
// the command runs.
func TestSubstSyntaxAtRead(t *testing.T) {
	t.Parallel()
	tests := []struct {
		input  string
		near   bool
		closer rune
	}{
		{"echo $( if x; then echo foo )", false, ')'},
		{"echo $(echo a |) b", false, ')'},
		{"echo ${ if; }", true, '}'},
		{"echo \"$( ; )\"", true, ')'},
	}
	for _, tt := range tests {
		_, err := NewReader(strings.NewReader(tt.input)).ReadCommand(DefaultParserOptions())
		var subst ErrSubstSyntax
		if !errors.As(err, &subst) || (subst.Near != nil) != tt.near || subst.Closer != tt.closer {
			t.Errorf("%q: got %v, want an ErrSubstSyntax", tt.input, err)
		}
	}
	for _, input := range []string{"echo $(case a in a) echo b;; esac)", "x=$(cat <<EOF\nbody\nEOF\n)", "echo ${ { echo x; }; }",
		": $(case x in in|esac) foo;; esac)", ": $(case esac in (esac) echo esac;; esac)",
		"z=$(\n    f1() {\n        c <<-!\n\t!\n    }\n)\n"} {
		if _, err := NewReader(strings.NewReader(input)).ReadCommand(DefaultParserOptions()); err != nil {
			t.Errorf("%q: %v", input, err)
		}
	}
}

// TestDeclarationArraySubscript reads, with Reader, the key of an element
// in the value of an array after a name that takes arrays, as declare
// does. bash reads it blanks and all, as it does where an assignment can
// come. brush-parser ends the word at the blank.
func TestDeclarationArraySubscript(t *testing.T) {
	t.Parallel()
	tests := []struct {
		input string
		want  string
	}{
		{`declare -A w=([six]=6 [foo bar]="q")`, `declare -A w=([six]=6 [foo bar]="q")`},
		{"local -A x=([a b]=1)", "local -A x=([a b]=1)"},
		// After another name, the "(" is no array, and the blank ends the
		// word.
		{"echo [a b]=1", "echo [a b]=1"},
	}
	for _, tt := range tests {
		u, err := NewReader(strings.NewReader(tt.input)).ReadCommand(DefaultParserOptions())
		if err != nil {
			t.Errorf("%q: %v", tt.input, err)
			continue
		}
		if got := u.Program.String(); got != tt.want {
			t.Errorf("%q: got %q, want %q", tt.input, got, tt.want)
		}
	}
}

// TestArrayElementKeyEnd parses the key of an element of an array. As in
// bash, it ends where a subscript ends: quotes and a backslash hide a
// "]", and a "[" inside opens one more level. brush-parser ends the key
// at the first "]".
func TestArrayElementKeyEnd(t *testing.T) {
	t.Parallel()
	tests := []struct {
		element, key, value string
	}{
		{`[\]]=rb`, `\]`, "rb"},
		{`["]"]=q`, `"]"`, "q"},
		{"[a[1]]=x", "a[1]", "x"},
		{"[k]=v", "k", "v"},
	}
	for _, tt := range tests {
		got, err := parseArrayElements([]string{tt.element}, DefaultParserOptions())
		if err != nil || len(got) != 1 || got[0].Key == nil {
			t.Errorf("%q: got %+v, %v", tt.element, got, err)
			continue
		}
		if got[0].Key.Value != tt.key || got[0].Value.Value != tt.value {
			t.Errorf("%q: got key %q and value %q, want %q and %q", tt.element, got[0].Key.Value, got[0].Value.Value, tt.key, tt.value)
		}
	}
	for _, tt := range []struct {
		s    string
		want int
		ok   bool
	}{
		{"a[1]", 3, true},
		{"a[b[1]]", 6, true},
		{"a[$(echo ])]", 11, true},
		{"a[']']", 5, true},
		// Quotes inside ${...} inside quotes hide their brackets.
		{`a["${w#"["}"]="${v%"]"}"`, 12, true},
		{`a[${v%"]"}]`, 10, true},
		{"a[$(echo ')')]", 13, true},
		{"a[1", 0, false},
	} {
		got, ok := SubscriptEnd(tt.s, 1)
		if got != tt.want || ok != tt.ok {
			t.Errorf("SubscriptEnd(%q): got %d, %v, want %d, %v", tt.s, got, ok, tt.want, tt.ok)
		}
	}
}

// TestJoinedArrayWord parses the assignment of an array that a word
// touches after its ")", as in a=(4*3)/2. bash reads one word, whose value
// is not in parentheses, so that the assignment is one of a scalar.
// brush-parser ends the word at the ")".
func TestJoinedArrayWord(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		input, value string
	}{
		{"a=(4*3)/2", "(4*3)/2"},
		{"c=(1 2)x", "(1 2)x"},
	} {
		prog, err := NewParser(strings.NewReader(tt.input), DefaultParserOptions()).ParseProgram()
		if err != nil {
			t.Errorf("%q: %v", tt.input, err)
			continue
		}
		c := prog.CompleteCommands[0].Items[0].AndOrList.First.Seq[0].(*CommandSimple).Command
		item, ok := c.Prefix.Items[0].(*CommandPrefixOrSuffixItemAssignmentWord)
		if !ok {
			t.Errorf("%q: got %+v, want an assignment", tt.input, c.Prefix.Items[0])
			continue
		}
		v, ok := item.Assignment.Value.(*AssignmentValueScalar)
		if !ok || v.Word.Value != tt.value {
			t.Errorf("%q: got %+v, want the scalar %q", tt.input, item.Assignment.Value, tt.value)
		}
	}
}
