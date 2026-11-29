package syntax

// This file ports src/ast.rs of brush-parser.
//
// The tests of ast.rs parse a script and test the location of a node.

import (
	"testing"
)

// astSpan returns the span from the position (off, line, col) to the position
// (endOff, endLine, endCol).
func astSpan(off, line, col, endOff, endLine, endCol int) Span {
	return Span{
		Start: Position{Offset: off, Line: line, Column: col},
		End:   Position{Offset: endOff, Line: endLine, Column: endCol},
	}
}

// astSuffix returns a suffix that holds the words ws.
func astSuffix(ws ...Word) *CommandSuffix {
	if len(ws) == 0 {
		return nil
	}
	s := &CommandSuffix{}
	for _, w := range ws {
		s.Items = append(s.Items, &CommandPrefixOrSuffixItemWord{Word: w})
	}
	return s
}

// astSimpleAt returns a simple command with the name name and the arguments
// args.
func astSimpleAt(name Word, args ...Word) Command {
	return &CommandSimple{Command: SimpleCommand{WordOrName: &name, Suffix: astSuffix(args...)}}
}

// astList returns a compound list with one item for each pipeline, each with
// the separator ";".
func astList(ps ...Pipeline) CompoundList {
	var l CompoundList
	for _, p := range ps {
		l.Items = append(l.Items, CompoundListItem{
			AndOrList: AndOrList{First: p},
			Separator: SeparatorOperatorSequence,
		})
	}
	return l
}

// astCmdList returns a compound list with one item for each command, each in a
// pipeline of its own.
func astCmdList(cs ...Command) CompoundList {
	ps := make([]Pipeline, len(cs))
	for i, c := range cs {
		ps[i] = Pipeline{Seq: []Command{c}}
	}
	return astList(ps...)
}

// astFirstCommand returns the first command of the first complete command of
// p, as program.complete_commands[0].0[0].0.first.seq[0] does in the tests
// of brush-parser.
func astFirstCommand(p *Program) Command {
	return p.CompleteCommands[0].Items[0].AndOrList.First.Seq[0]
}

// checkASTLocation fails the test when loc does not go from start to end.
func checkASTLocation(t *testing.T, loc Span, ok bool, start, end Position) {
	t.Helper()
	if !ok {
		t.Fatal("the location is not known")
	}
	if loc.Start != start {
		t.Errorf("start = %+v, want %+v", loc.Start, start)
	}
	if loc.End != end {
		t.Errorf("end = %+v, want %+v", loc.End, end)
	}
}

// TestProgramSourceLoc ports the test program_source_loc.
func TestProgramSourceLoc(t *testing.T) {
	t.Parallel()
	program := parseForTest(t, "echo hi\necho there\n")
	loc, ok := program.Location()
	checkASTLocation(t, loc, ok,
		Position{Line: 1, Column: 1, Offset: 0},
		Position{Line: 2, Column: 11, Offset: 18},
	)
}

// TestFunctionDefLoc ports the test function_def_loc.
func TestFunctionDefLoc(t *testing.T) {
	t.Parallel()
	program := parseForTest(t, "my_func() {\n  echo hi\n  echo there\n}\n\nmy_func\n")
	funcDef, ok := astFirstCommand(program).(*CommandFunction)
	if !ok {
		t.Fatal("expected function definition")
	}
	loc, ok := funcDef.Definition.Location()
	checkASTLocation(t, loc, ok,
		Position{Line: 1, Column: 1, Offset: 0},
		Position{Line: 4, Column: 2, Offset: 36},
	)
}

// TestSimpleCmdLoc ports the test simple_cmd_loc.
func TestSimpleCmdLoc(t *testing.T) {
	t.Parallel()
	program := parseForTest(t, "var=value somecmd arg1 arg2\n")
	cmd, ok := astFirstCommand(program).(*CommandSimple)
	if !ok {
		t.Fatal("expected function definition")
	}
	loc, ok := cmd.Command.Location()
	checkASTLocation(t, loc, ok,
		Position{Line: 1, Column: 1, Offset: 0},
		Position{Line: 1, Column: 28, Offset: 27},
	)
}

// TestSimpleCmdLocAfterMultibyteComment ports the test
// simple_cmd_loc_after_multibyte_comment.
func TestSimpleCmdLocAfterMultibyteComment(t *testing.T) {
	t.Parallel()
	// Line 1 is "# café\n". The é takes 2 bytes, so the line takes 8 bytes.
	// Line 2 is "ls\n". The l is at the offset 8, and the line takes 3 bytes.
	input := "# café\nls\n"
	program := parseForTest(t, input)
	cmd, ok := astFirstCommand(program).(*CommandSimple)
	if !ok {
		t.Fatal("expected simple command")
	}
	loc, ok := cmd.Command.Location()
	checkASTLocation(t, loc, ok,
		Position{Line: 2, Column: 1, Offset: 8},
		Position{Line: 2, Column: 3, Offset: 10},
	)
	if got := input[loc.Start.Offset:loc.End.Offset]; got != "ls" {
		t.Errorf("the text at the location is %q, want %q", got, "ls")
	}
}

// TestSimpleCmdLocAfterMultipleMultibyteChars ports the test
// simple_cmd_loc_after_multiple_multibyte_chars.
func TestSimpleCmdLocAfterMultipleMultibyteChars(t *testing.T) {
	t.Parallel()
	// Line 1 is "# café 日本語\n", 18 bytes: é takes 2 bytes, and 日, 本 and
	// 語 take 3 bytes each. The l of "ls" is at the offset 18.
	input := "# café 日本語\nls\n"
	program := parseForTest(t, input)
	cmd, ok := astFirstCommand(program).(*CommandSimple)
	if !ok {
		t.Fatal("expected simple command")
	}
	loc, ok := cmd.Command.Location()
	checkASTLocation(t, loc, ok,
		Position{Line: 2, Column: 1, Offset: 18},
		Position{Line: 2, Column: 3, Offset: 20},
	)
	if got := input[loc.Start.Offset:loc.End.Offset]; got != "ls" {
		t.Errorf("the text at the location is %q, want %q", got, "ls")
	}
}

// astWord returns a word with a location, the zero span.
func astWord(s string) Word {
	return Word{Value: s, Loc: &Span{}}
}

// astSimple returns a simple command with the name name and the arguments
// args, with no locations.
func astSimple(name string, args ...string) Command {
	ws := make([]Word, len(args))
	for i, a := range args {
		ws[i] = astWord(a)
	}
	return astSimpleAt(astWord(name), ws...)
}

// astFd returns a pointer to the file descriptor n.
func astFd(n IoFd) *IoFd {
	return &n
}

// TestASTString tests the text that String prints for nodes that the
// snapshots of the parser do not hold. The expected text follows the
// implementations of Display in brush-parser, including their faults.
func TestASTString(t *testing.T) {
	t.Parallel()
	inner := astCmdList(astSimple("a"), astSimple("b"))
	inner.Items[0].Separator = SeparatorOperatorAsync
	nested := &BraceGroupCommand{List: astCmdList(
		&CommandCompound{Command: &CompoundCommandBraceGroup{Command: BraceGroupCommand{List: inner}}},
	)}
	tests := []struct {
		name string
		node interface{ String() string }
		want string
	}{
		{"nested brace groups", nested, "{ \n    { \n        a&\n        b\n    }\n}"},
		{"for", &ForClauseCommand{
			VariableName: "i",
			Values:       []Word{astWord("1"), astWord("2")},
			Body:         DoGroupCommand{List: astCmdList(astSimple("echo", "$i"))},
		}, "for i in 1 2;\ndo\n    echo $i;\ndone"},
		{"for without in", &ForClauseCommand{
			VariableName: "i",
			Body:         DoGroupCommand{List: astCmdList(astSimple("x"))},
		}, "for i in ;\ndo\n    x;\ndone"},
		{"arithmetic for", &ArithmeticForClauseCommand{
			Condition: &UnexpandedArithmeticExpr{Value: "i<3"},
			Body:      DoGroupCommand{List: astCmdList(astSimple("x"))},
		}, "for ((; i<3; ))\ndo\n    x;\ndone"},
		{"until", &CompoundCommandUntilClause{Command: WhileOrUntilClauseCommand{
			Condition: astCmdList(astSimple("false")),
			Body:      DoGroupCommand{List: astCmdList(astSimple("x"))},
		}}, "until false; do\n    x;\ndone"},
		{"subshell and process substitution", &CommandPrefixOrSuffixItemProcessSubstitution{
			Kind:    ProcessSubstitutionKindRead,
			Command: SubshellCommand{List: astCmdList(astSimple("ls"))},
		}, "<(( ls ))"},
		{"redirect target process substitution", &IoRedirectFile{
			Kind: IoFileRedirectKindRead,
			Target: &IoFileRedirectTargetProcessSubstitution{
				Kind:    ProcessSubstitutionKindRead,
				Command: SubshellCommand{List: astCmdList(astSimple("ls"))},
			},
		}, "< <( ls )"},
		{"output and error", &IoRedirectOutputAndError{Target: astWord("f"), Append: true}, "&>> f"},
		{"here-string", &IoRedirectHereString{Fd: astFd(0), Word: astWord("x")}, "0<<< x"},
		{"here-document with tabs", &IoRedirectHereDocument{Doc: IoHereDocument{
			RemoveTabs: true,
			HereEnd:    astWord("EOF"),
			Doc:        astWord("a\n"),
		}}, "<<-EOF\na\nEOF\n"},
		{"and-or", &AndOrList{
			First: Pipeline{Bang: true, Seq: []Command{astSimple("a"), astSimple("b")}},
			Additional: []AndOr{
				&AndOrAnd{Pipeline: Pipeline{Seq: []Command{astSimple("c")}}},
				&AndOrOr{Pipeline: Pipeline{Timed: &PipelineTimedTimed{}, Seq: []Command{astSimple("d")}}},
			},
		}, "! a |b && c || time d"},
		{"case fallthrough and empty item", &CaseClauseCommand{
			Value: astWord("$x"),
			Cases: []CaseItem{
				{Patterns: []Word{astWord("a")}, PostAction: CaseItemPostActionUnconditionallyExecuteNextCaseItem},
				{Patterns: []Word{astWord("b")}, PostAction: CaseItemPostActionContinueEvaluatingCases},
			},
		}, "case $x in \n    a)\n\n    ;&\n    b)\n\n    ;;&\nesac"},
		{"coprocess with name", &CoprocessCommand{Name: astWordPtr("co"), Body: astSimple("cat")}, "coproc co cat"},
		{"assignment", &Assignment{
			Name:   &AssignmentNameArrayElementName{Name: "a", Index: "1"},
			Value:  &AssignmentValueScalar{Word: astWord("x")},
			Append: true,
		}, "a[1]+=x"},
		{"arithmetic command", &ArithmeticCommand{Expr: UnexpandedArithmeticExpr{Value: "x+1"}}, "((x+1))"},
		{"extended test", &CompoundCommandExtendedTest{Command: ExtendedTestExprCommand{
			Expr: &ExtendedTestExprAnd{
				Left: &ExtendedTestExprNot{Expr: &ExtendedTestExprUnaryTest{
					Predicate: UnaryPredicateFileExistsAndIsDir,
					Operand:   astWord("d"),
				}},
				Right: &ExtendedTestExprParenthesized{Expr: &ExtendedTestExprBinaryTest{
					Predicate: BinaryPredicateArithmeticLessThan,
					Left:      astWord("1"),
					Right:     astWord("2"),
				}},
			},
		}}, "[[ ! -d d && ( 1 -lt 2 ) ]]"},
		{"test expression", &TestExprOr{
			Left:  &TestExprBinaryTest{Predicate: BinaryPredicateStringExactlyMatchesString, Left: "a", Right: "b"},
			Right: &TestExprAnd{Left: &TestExprFalse{}, Right: &TestExprLiteral{Value: "x"}},
		}, "== a b -o  -a x"},
		{"arithmetic expression", &ArithmeticExprConditional{
			Condition: &ArithmeticExprBinaryOp{
				Op:    BinaryOperatorComma,
				Left:  &ArithmeticExprLiteral{Value: -1},
				Right: &ArithmeticExprUnaryOp{Op: UnaryOperatorLogicalNot, Operand: &ArithmeticExprLiteral{Value: 2}},
			},
			Then: &ArithmeticExprBinaryAssignment{
				Op:      BinaryOperatorShiftLeft,
				Target:  &ArithmeticTargetArrayElement{Name: "a", Index: &ArithmeticExprLiteral{Value: 0}},
				Operand: &ArithmeticExprReference{Target: &ArithmeticTargetVariable{Name: "y"}},
			},
			Else: &ArithmeticExprAssignment{
				Target: &ArithmeticTargetVariable{Name: "z"},
				Value: &ArithmeticExprBinaryOp{
					Op:    BinaryOperatorPower,
					Left:  &ArithmeticExprUnaryAssignment{Op: UnaryAssignmentOperatorPrefixIncrement, Target: &ArithmeticTargetVariable{Name: "i"}},
					Right: &ArithmeticExprUnaryAssignment{Op: UnaryAssignmentOperatorPostfixDecrement, Target: &ArithmeticTargetVariable{Name: "j"}},
				},
			},
		}, "-1, !2 ? a[0] <<= y : z = ++i ** j--"},
	}
	for _, tt := range tests {
		// Write each node with ron too, so that a missing method ron fails.
		(&ron{}).node(tt.node)
		if got := tt.node.String(); got != tt.want {
			t.Errorf("%s: String() =\n%q\nwant\n%q", tt.name, got, tt.want)
		}
	}
}

// astWordPtr returns a pointer to a word with the text s.
func astWordPtr(s string) *Word {
	word := astWord(s)
	return &word
}

// TestAndOrListAll tests that All gives each pipeline with the operator
// before it.
func TestAndOrListAll(t *testing.T) {
	t.Parallel()
	l := &AndOrList{
		First: Pipeline{Seq: []Command{astSimple("a")}},
		Additional: []AndOr{
			NewAndOr(PipelineOperatorOr, Pipeline{Seq: []Command{astSimple("b")}}),
			NewAndOr(PipelineOperatorAnd, Pipeline{Seq: []Command{astSimple("c")}}),
		},
	}
	var got []string
	for op, p := range l.All() {
		name := "&&"
		if op == PipelineOperatorOr {
			name = "||"
		}
		got = append(got, name+" "+p.String())
	}
	want := []string{"&& a", "|| b", "&& c"}
	if len(got) != len(want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	if !PipelineOperatorOr.Matches(l.Additional[0]) || PipelineOperatorOr.Matches(l.Additional[1]) {
		t.Error("Matches gives the wrong answer")
	}
}

// TestLocationWithoutTokens tests the locations that brush-parser does not
// track, and the rules that join two locations.
func TestLocationWithoutTokens(t *testing.T) {
	t.Parallel()
	cmdLoc := astSpan(0, 1, 1, 5, 1, 6)
	// A redirection has no location, so a compound command with one keeps
	// its own location.
	c := &CommandCompound{
		Command:   &CompoundCommandSubshell{Command: SubshellCommand{Loc: cmdLoc}},
		Redirects: &RedirectList{Items: []IoRedirect{&IoRedirectOutputAndError{Target: astWord("f")}}},
	}
	loc, ok := c.Location()
	checkASTLocation(t, loc, ok, cmdLoc.Start, cmdLoc.End)

	// A simple command with only a redirection has no location.
	s := &SimpleCommand{Suffix: &CommandSuffix{Items: []CommandPrefixOrSuffixItem{
		&CommandPrefixOrSuffixItemIoRedirect{Redirect: &IoRedirectOutputAndError{Target: astWord("f")}},
	}}}
	if _, ok := s.Location(); ok {
		t.Error("a simple command with only a redirection has a location")
	}

	// A word with no location has none.
	word := NewWord("x")
	if _, ok := word.Location(); ok || word.Flatten() != "x" {
		t.Error("NewWord gives a word with a location, or the wrong text")
	}

	// An empty program has no location.
	if _, ok := (&Program{}).Location(); ok {
		t.Error("an empty program has a location")
	}
}
