package syntax

// The tests in this file cover the places where the port departs from
// brush-parser on purpose, to read text as bash 5.3 does. docs/PORT.md
// lists the departures. brush_test.go shows how brush-parser reads the same
// texts, in TestDeparturesFromBrush.

import (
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
