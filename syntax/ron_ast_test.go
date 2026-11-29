package syntax

// This file ports src/ast.rs of brush-parser.
//
// It holds a method ron for each type of the tree. The method writes the
// value as the derive of serde::Serialize in brush-parser does, so that the
// tests can compare a tree with the snapshots of brush-parser. A field that
// serde skips when it is empty, None or false is left out here too.

import "strconv"

// ronWriter is a value that writes itself with the type ron.
type ronWriter interface {
	ron(r *ron)
}

// node writes v, which is a type of this file. It panics when v has no
// method ron, so that a missing method fails the test.
func (r *ron) node(v any) {
	v.(ronWriter).ron(r)
}

// spanPtr writes an Option<SourceSpan>.
func (r *ron) spanPtr(s *Span) {
	r.option(s != nil, func() { r.span(*s) })
}

// fd writes an Option<IoFd>.
func (r *ron) fd(fd *IoFd) {
	r.option(fd != nil, func() { r.raw(strconv.FormatInt(int64(*fd), 10)) })
}

// words writes a Vec<Word>.
func (r *ron) words(ws []Word) {
	r.seq(len(ws), func(i int) { ws[i].ron(r) })
}

// enumName returns the name of the variant v in names, or a name that
// shows the number when v is out of range.
func enumName(names []string, v int) string {
	if v < 0 || v >= len(names) {
		return "Unknown(" + strconv.Itoa(v) + ")"
	}
	return names[v]
}

func (p *Program) ron(r *ron) {
	r.strct("Program",
		field{"complete_commands", func() {
			r.seq(len(p.CompleteCommands), func(i int) { p.CompleteCommands[i].ron(r) })
		}},
	)
}

var separatorOperatorNames = []string{"Async", "Sequence"}

func (o SeparatorOperator) ron(r *ron) {
	r.unit(enumName(separatorOperatorNames, int(o)))
}

func (l *AndOrList) ron(r *ron) {
	fields := []field{{"first", func() { l.First.ron(r) }}}
	if len(l.Additional) != 0 {
		fields = append(fields, field{"additional", func() {
			r.seq(len(l.Additional), func(i int) { r.node(l.Additional[i]) })
		}})
	}
	r.strct("AndOrList", fields...)
}

func (a *AndOrAnd) ron(r *ron) { r.tuple("And", func() { a.Pipeline.ron(r) }) }
func (a *AndOrOr) ron(r *ron)  { r.tuple("Or", func() { a.Pipeline.ron(r) }) }

func (t *PipelineTimedTimed) ron(r *ron) {
	r.tuple("Timed", func() { r.span(t.Loc) })
}

func (t *PipelineTimedTimedWithPosixOutput) ron(r *ron) {
	r.tuple("TimedWithPosixOutput", func() { r.span(t.Loc) })
}

func (p *Pipeline) ron(r *ron) {
	var fields []field
	if p.Timed != nil {
		fields = append(fields, field{"timed", func() {
			r.option(true, func() { r.node(p.Timed) })
		}})
	}
	if p.Bang {
		fields = append(fields, field{"bang", func() { r.boolean(true) }})
	}
	fields = append(fields, field{"seq", func() {
		r.seq(len(p.Seq), func(i int) { r.node(p.Seq[i]) })
	}})
	r.strct("Pipeline", fields...)
}

func (c *CommandSimple) ron(r *ron) { r.tuple("Simple", func() { c.Command.ron(r) }) }

func (c *CommandCompound) ron(r *ron) {
	r.tuple("Compound",
		func() { r.node(c.Command) },
		func() { r.option(c.Redirects != nil, func() { c.Redirects.ron(r) }) },
	)
}

func (c *CommandFunction) ron(r *ron) { r.tuple("Function", func() { c.Definition.ron(r) }) }

func (c *CompoundCommandArithmetic) ron(r *ron) {
	r.tuple("Arithmetic", func() { c.Command.ron(r) })
}

func (c *CompoundCommandArithmeticForClause) ron(r *ron) {
	r.tuple("ArithmeticForClause", func() { c.Command.ron(r) })
}

func (c *CompoundCommandBraceGroup) ron(r *ron) {
	r.tuple("BraceGroup", func() { c.Command.ron(r) })
}

func (c *CompoundCommandSubshell) ron(r *ron) {
	r.tuple("Subshell", func() { c.Command.ron(r) })
}

func (c *CompoundCommandForClause) ron(r *ron) {
	r.tuple("ForClause", func() { c.Command.ron(r) })
}

// ron writes the command as SelectClause(...). brush has no select, so no
// snapshot holds one.
func (c *CompoundCommandSelectClause) ron(r *ron) {
	r.tuple("SelectClause", func() { c.Command.ron(r) })
}

func (c *CompoundCommandCaseClause) ron(r *ron) {
	r.tuple("CaseClause", func() { c.Command.ron(r) })
}

func (c *CompoundCommandIfClause) ron(r *ron) {
	r.tuple("IfClause", func() { c.Command.ron(r) })
}

func (c *CompoundCommandWhileClause) ron(r *ron) {
	r.tuple("WhileClause", func() { c.Command.ron(r) })
}

func (c *CompoundCommandUntilClause) ron(r *ron) {
	r.tuple("UntilClause", func() { c.Command.ron(r) })
}

func (c *CompoundCommandCoprocess) ron(r *ron) {
	r.tuple("Coprocess", func() { c.Command.ron(r) })
}

func (c *CompoundCommandExtendedTest) ron(r *ron) {
	r.tuple("ExtendedTest", func() { c.Command.ron(r) })
}

func (c *ArithmeticCommand) ron(r *ron) {
	r.strct("ArithmeticCommand",
		field{"expr", func() { c.Expr.ron(r) }},
		field{"loc", func() { r.span(c.Loc) }},
	)
}

func (c *SubshellCommand) ron(r *ron) {
	r.strct("SubshellCommand",
		field{"list", func() { c.List.ron(r) }},
		field{"loc", func() { r.span(c.Loc) }},
	)
}

func (c *ForClauseCommand) ron(r *ron) {
	r.strct("ForClauseCommand",
		field{"variable_name", func() { r.str(c.VariableName) }},
		field{"values", func() { r.option(c.Values != nil, func() { r.words(c.Values) }) }},
		field{"body", func() { c.Body.ron(r) }},
		field{"loc", func() { r.span(c.Loc) }},
	)
}

func (c *ArithmeticForClauseCommand) ron(r *ron) {
	opt := func(e *UnexpandedArithmeticExpr) func() {
		return func() { r.option(e != nil, func() { e.ron(r) }) }
	}
	r.strct("ArithmeticForClauseCommand",
		field{"initializer", opt(c.Initializer)},
		field{"condition", opt(c.Condition)},
		field{"updater", opt(c.Updater)},
		field{"body", func() { c.Body.ron(r) }},
		field{"loc", func() { r.span(c.Loc) }},
	)
}

func (c *CaseClauseCommand) ron(r *ron) {
	r.strct("CaseClauseCommand",
		field{"value", func() { c.Value.ron(r) }},
		field{"cases", func() { r.seq(len(c.Cases), func(i int) { c.Cases[i].ron(r) }) }},
		field{"loc", func() { r.span(c.Loc) }},
	)
}

func (l *CompoundList) ron(r *ron) {
	r.tuple("CompoundList", func() {
		r.seq(len(l.Items), func(i int) { l.Items[i].ron(r) })
	})
}

func (i *CompoundListItem) ron(r *ron) {
	r.tuple("CompoundListItem",
		func() { i.AndOrList.ron(r) },
		func() { i.Separator.ron(r) },
	)
}

func (c *IfClauseCommand) ron(r *ron) {
	fields := []field{
		{"condition", func() { c.Condition.ron(r) }},
		{"then", func() { c.Then.ron(r) }},
	}
	if c.Elses != nil {
		fields = append(fields, field{"elses", func() {
			r.option(true, func() {
				r.seq(len(c.Elses), func(i int) { c.Elses[i].ron(r) })
			})
		}})
	}
	fields = append(fields, field{"loc", func() { r.span(c.Loc) }})
	r.strct("IfClauseCommand", fields...)
}

func (c *ElseClause) ron(r *ron) {
	var fields []field
	if c.Condition != nil {
		fields = append(fields, field{"condition", func() {
			r.option(true, func() { c.Condition.ron(r) })
		}})
	}
	fields = append(fields, field{"body", func() { c.Body.ron(r) }})
	r.strct("ElseClause", fields...)
}

// ron writes the command. serde skips the field loc of CoprocessCommand.
func (c *CoprocessCommand) ron(r *ron) {
	var fields []field
	if c.Name != nil {
		fields = append(fields, field{"name", func() {
			r.option(true, func() { c.Name.ron(r) })
		}})
	}
	fields = append(fields, field{"body", func() { r.node(c.Body) }})
	r.strct("CoprocessCommand", fields...)
}

func (i *CaseItem) ron(r *ron) {
	r.strct("CaseItem",
		field{"patterns", func() { r.words(i.Patterns) }},
		field{"cmd", func() { r.option(i.Cmd != nil, func() { i.Cmd.ron(r) }) }},
		field{"post_action", func() { i.PostAction.ron(r) }},
		field{"loc", func() { r.spanPtr(i.Loc) }},
	)
}

var caseItemPostActionNames = []string{
	"ExitCase",
	"UnconditionallyExecuteNextCaseItem",
	"ContinueEvaluatingCases",
}

func (a CaseItemPostAction) ron(r *ron) {
	r.unit(enumName(caseItemPostActionNames, int(a)))
}

func (c *WhileOrUntilClauseCommand) ron(r *ron) {
	r.tuple("WhileOrUntilClauseCommand",
		func() { c.Condition.ron(r) },
		func() { c.Body.ron(r) },
		func() { r.span(c.Loc) },
	)
}

func (d *FunctionDefinition) ron(r *ron) {
	r.strct("FunctionDefinition",
		field{"fname", func() { d.Name.ron(r) }},
		field{"body", func() { d.Body.ron(r) }},
	)
}

func (b *FunctionBody) ron(r *ron) {
	r.tuple("FunctionBody",
		func() { r.node(b.Command) },
		func() { r.option(b.Redirects != nil, func() { b.Redirects.ron(r) }) },
	)
}

func (c *BraceGroupCommand) ron(r *ron) {
	r.strct("BraceGroupCommand",
		field{"list", func() { c.List.ron(r) }},
		field{"loc", func() { r.span(c.Loc) }},
	)
}

func (c *DoGroupCommand) ron(r *ron) {
	r.strct("DoGroupCommand",
		field{"list", func() { c.List.ron(r) }},
		field{"loc", func() { r.span(c.Loc) }},
	)
}

// ron writes the command. A command with no prefix, name or suffix writes
// SimpleCommand(), as RON writes a struct with no fields.
func (c *SimpleCommand) ron(r *ron) {
	var fields []field
	if c.Prefix != nil {
		fields = append(fields, field{"prefix", func() {
			r.option(true, func() { c.Prefix.ron(r) })
		}})
	}
	if c.WordOrName != nil {
		fields = append(fields, field{"word_or_name", func() {
			r.option(true, func() { c.WordOrName.ron(r) })
		}})
	}
	if c.Suffix != nil {
		fields = append(fields, field{"suffix", func() {
			r.option(true, func() { c.Suffix.ron(r) })
		}})
	}
	if len(fields) == 0 {
		r.raw("SimpleCommand()")
		return
	}
	r.strct("SimpleCommand", fields...)
}

func (p *CommandPrefix) ron(r *ron) {
	r.tuple("CommandPrefix", func() {
		r.seq(len(p.Items), func(i int) { r.node(p.Items[i]) })
	})
}

func (s *CommandSuffix) ron(r *ron) {
	r.tuple("CommandSuffix", func() {
		r.seq(len(s.Items), func(i int) { r.node(s.Items[i]) })
	})
}

var processSubstitutionKindNames = []string{"Read", "Write"}

func (k ProcessSubstitutionKind) ron(r *ron) {
	r.unit(enumName(processSubstitutionKindNames, int(k)))
}

func (i *CommandPrefixOrSuffixItemIoRedirect) ron(r *ron) {
	r.tuple("IoRedirect", func() { r.node(i.Redirect) })
}

func (i *CommandPrefixOrSuffixItemWord) ron(r *ron) {
	r.tuple("Word", func() { i.Word.ron(r) })
}

func (i *CommandPrefixOrSuffixItemAssignmentWord) ron(r *ron) {
	r.tuple("AssignmentWord",
		func() { i.Assignment.ron(r) },
		func() { i.Word.ron(r) },
	)
}

func (i *CommandPrefixOrSuffixItemProcessSubstitution) ron(r *ron) {
	r.tuple("ProcessSubstitution",
		func() { i.Kind.ron(r) },
		func() { i.Command.ron(r) },
	)
}

func (a *Assignment) ron(r *ron) {
	fields := []field{
		{"name", func() { r.node(a.Name) }},
		{"value", func() { r.node(a.Value) }},
	}
	if a.Append {
		fields = append(fields, field{"append", func() { r.boolean(true) }})
	}
	fields = append(fields, field{"loc", func() { r.span(a.Loc) }})
	r.strct("Assignment", fields...)
}

func (n *AssignmentNameVariableName) ron(r *ron) {
	r.tuple("VariableName", func() { r.str(n.Name) })
}

func (n *AssignmentNameArrayElementName) ron(r *ron) {
	r.tuple("ArrayElementName",
		func() { r.str(n.Name) },
		func() { r.str(n.Index) },
	)
}

func (v *AssignmentValueScalar) ron(r *ron) {
	r.tuple("Scalar", func() { v.Word.ron(r) })
}

func (v *AssignmentValueArray) ron(r *ron) {
	r.tuple("Array", func() {
		r.seq(len(v.Elements), func(i int) { v.Elements[i].ron(r) })
	})
}

// ron writes the element as the tuple (Option<Word>, Word). An element
// that adds to its value, which brush does not read (W29), gets true as a
// third member.
func (e *AssignmentArrayElement) ron(r *ron) {
	members := []func(){
		func() { r.option(e.Key != nil, func() { e.Key.ron(r) }) },
		func() { e.Value.ron(r) },
	}
	if e.Append {
		members = append(members, func() { r.raw("true") })
	}
	r.tuple("", members...)
}

func (l *RedirectList) ron(r *ron) {
	r.tuple("RedirectList", func() {
		r.seq(len(l.Items), func(i int) { r.node(l.Items[i]) })
	})
}

func (x *IoRedirectFile) ron(r *ron) {
	r.tuple("File",
		func() { r.fd(x.Fd) },
		func() { x.Kind.ron(r) },
		func() { r.node(x.Target) },
	)
}

func (x *IoRedirectHereDocument) ron(r *ron) {
	r.tuple("HereDocument",
		func() { r.fd(x.Fd) },
		func() { x.Doc.ron(r) },
	)
}

func (x *IoRedirectHereString) ron(r *ron) {
	r.tuple("HereString",
		func() { r.fd(x.Fd) },
		func() { x.Word.ron(r) },
	)
}

func (x *IoRedirectOutputAndError) ron(r *ron) {
	r.tuple("OutputAndError",
		func() { x.Target.ron(r) },
		func() { r.boolean(x.Append) },
	)
}

var ioFileRedirectKindNames = []string{
	"Read",
	"Write",
	"Append",
	"ReadAndWrite",
	"Clobber",
	"DuplicateInput",
	"DuplicateOutput",
}

func (k IoFileRedirectKind) ron(r *ron) {
	r.unit(enumName(ioFileRedirectKindNames, int(k)))
}

func (t *IoFileRedirectTargetFilename) ron(r *ron) {
	r.tuple("Filename", func() { t.Word.ron(r) })
}

func (t *IoFileRedirectTargetFd) ron(r *ron) {
	r.tuple("Fd", func() { r.raw(strconv.FormatInt(int64(t.Fd), 10)) })
}

func (t *IoFileRedirectTargetProcessSubstitution) ron(r *ron) {
	r.tuple("ProcessSubstitution",
		func() { t.Kind.ron(r) },
		func() { t.Command.ron(r) },
	)
}

func (t *IoFileRedirectTargetDuplicate) ron(r *ron) {
	r.tuple("Duplicate", func() { t.Word.ron(r) })
}

func (d *IoHereDocument) ron(r *ron) {
	var fields []field
	if d.RemoveTabs {
		fields = append(fields, field{"remove_tabs", func() { r.boolean(true) }})
	}
	if d.RequiresExpansion {
		fields = append(fields, field{"requires_expansion", func() { r.boolean(true) }})
	}
	fields = append(fields,
		field{"here_end", func() { d.HereEnd.ron(r) }},
		field{"doc", func() { d.Doc.ron(r) }},
	)
	r.strct("IoHereDocument", fields...)
}

func (*TestExprFalse) ron(r *ron) { r.unit("False") }

func (e *TestExprLiteral) ron(r *ron) { r.tuple("Literal", func() { r.str(e.Value) }) }

func (e *TestExprAnd) ron(r *ron) {
	r.tuple("And", func() { r.node(e.Left) }, func() { r.node(e.Right) })
}

func (e *TestExprOr) ron(r *ron) {
	r.tuple("Or", func() { r.node(e.Left) }, func() { r.node(e.Right) })
}

func (e *TestExprNot) ron(r *ron) { r.tuple("Not", func() { r.node(e.Expr) }) }

func (e *TestExprParenthesized) ron(r *ron) {
	r.tuple("Parenthesized", func() { r.node(e.Expr) })
}

func (e *TestExprUnaryTest) ron(r *ron) {
	r.tuple("UnaryTest", func() { e.Predicate.ron(r) }, func() { r.str(e.Operand) })
}

func (e *TestExprBinaryTest) ron(r *ron) {
	r.tuple("BinaryTest",
		func() { e.Predicate.ron(r) },
		func() { r.str(e.Left) },
		func() { r.str(e.Right) },
	)
}

func (e *ExtendedTestExprAnd) ron(r *ron) {
	r.tuple("And", func() { r.node(e.Left) }, func() { r.node(e.Right) })
}

func (e *ExtendedTestExprOr) ron(r *ron) {
	r.tuple("Or", func() { r.node(e.Left) }, func() { r.node(e.Right) })
}

func (e *ExtendedTestExprNot) ron(r *ron) { r.tuple("Not", func() { r.node(e.Expr) }) }

func (e *ExtendedTestExprParenthesized) ron(r *ron) {
	r.tuple("Parenthesized", func() { r.node(e.Expr) })
}

func (e *ExtendedTestExprUnaryTest) ron(r *ron) {
	r.tuple("UnaryTest", func() { e.Predicate.ron(r) }, func() { e.Operand.ron(r) })
}

func (e *ExtendedTestExprBinaryTest) ron(r *ron) {
	r.tuple("BinaryTest",
		func() { e.Predicate.ron(r) },
		func() { e.Left.ron(r) },
		func() { e.Right.ron(r) },
	)
}

func (c *ExtendedTestExprCommand) ron(r *ron) {
	r.strct("ExtendedTestExprCommand",
		field{"expr", func() { r.node(c.Expr) }},
		field{"loc", func() { r.span(c.Loc) }},
	)
}

var unaryPredicateNames = []string{
	"FileExists",
	"FileExistsAndIsBlockSpecialFile",
	"FileExistsAndIsCharSpecialFile",
	"FileExistsAndIsDir",
	"FileExistsAndIsRegularFile",
	"FileExistsAndIsSetgid",
	"FileExistsAndIsSymlink",
	"FileExistsAndHasStickyBit",
	"FileExistsAndIsFifo",
	"FileExistsAndIsReadable",
	"FileExistsAndIsNotZeroLength",
	"FdIsOpenTerminal",
	"FileExistsAndIsSetuid",
	"FileExistsAndIsWritable",
	"FileExistsAndIsExecutable",
	"FileExistsAndOwnedByEffectiveGroupId",
	"FileExistsAndModifiedSinceLastRead",
	"FileExistsAndOwnedByEffectiveUserId",
	"FileExistsAndIsSocket",
	"ShellOptionEnabled",
	"ShellVariableIsSetAndAssigned",
	"ShellVariableIsSetAndNameRef",
	"StringHasZeroLength",
	"StringHasNonZeroLength",
}

func (p UnaryPredicate) ron(r *ron) {
	r.unit(enumName(unaryPredicateNames, int(p)))
}

var binaryPredicateNames = []string{
	"FilesReferToSameDeviceAndInodeNumbers",
	"LeftFileIsNewerOrExistsWhenRightDoesNot",
	"LeftFileIsOlderOrDoesNotExistWhenRightDoes",
	"StringExactlyMatchesPattern",
	"StringDoesNotExactlyMatchPattern",
	"StringMatchesRegex",
	"StringExactlyMatchesString",
	"StringDoesNotExactlyMatchString",
	"StringContainsSubstring",
	"LeftSortsBeforeRight",
	"LeftSortsAfterRight",
	"ArithmeticEqualTo",
	"ArithmeticNotEqualTo",
	"ArithmeticLessThan",
	"ArithmeticLessThanOrEqualTo",
	"ArithmeticGreaterThan",
	"ArithmeticGreaterThanOrEqualTo",
}

func (p BinaryPredicate) ron(r *ron) {
	r.unit(enumName(binaryPredicateNames, int(p)))
}

func (w *Word) ron(r *ron) {
	r.strct("Word",
		field{"value", func() { r.str(w.Value) }},
		field{"loc", func() { r.spanPtr(w.Loc) }},
	)
}

func (e *UnexpandedArithmeticExpr) ron(r *ron) {
	r.strct("UnexpandedArithmeticExpr",
		field{"value", func() { r.str(e.Value) }},
	)
}

func (e *ArithmeticExprLiteral) ron(r *ron) {
	r.tuple("Literal", func() { r.raw(strconv.FormatInt(e.Value, 10)) })
}

func (e *ArithmeticExprReference) ron(r *ron) {
	r.tuple("Reference", func() { r.node(e.Target) })
}

func (e *ArithmeticExprUnaryOp) ron(r *ron) {
	r.tuple("UnaryOp", func() { e.Op.ron(r) }, func() { r.node(e.Operand) })
}

func (e *ArithmeticExprBinaryOp) ron(r *ron) {
	r.tuple("BinaryOp",
		func() { e.Op.ron(r) },
		func() { r.node(e.Left) },
		func() { r.node(e.Right) },
	)
}

func (e *ArithmeticExprConditional) ron(r *ron) {
	r.tuple("Conditional",
		func() { r.node(e.Condition) },
		func() { r.node(e.Then) },
		func() { r.node(e.Else) },
	)
}

func (e *ArithmeticExprAssignment) ron(r *ron) {
	r.tuple("Assignment", func() { r.node(e.Target) }, func() { r.node(e.Value) })
}

func (e *ArithmeticExprBinaryAssignment) ron(r *ron) {
	r.tuple("BinaryAssignment",
		func() { e.Op.ron(r) },
		func() { r.node(e.Target) },
		func() { r.node(e.Operand) },
	)
}

func (e *ArithmeticExprUnaryAssignment) ron(r *ron) {
	r.tuple("UnaryAssignment", func() { e.Op.ron(r) }, func() { r.node(e.Target) })
}

var binaryOperatorNames = []string{
	"Power",
	"Multiply",
	"Divide",
	"Modulo",
	"Comma",
	"Add",
	"Subtract",
	"ShiftLeft",
	"ShiftRight",
	"LessThan",
	"LessThanOrEqualTo",
	"GreaterThan",
	"GreaterThanOrEqualTo",
	"Equals",
	"NotEquals",
	"BitwiseAnd",
	"BitwiseXor",
	"BitwiseOr",
	"LogicalAnd",
	"LogicalOr",
}

func (o BinaryOperator) ron(r *ron) {
	r.unit(enumName(binaryOperatorNames, int(o)))
}

var unaryOperatorNames = []string{"UnaryPlus", "UnaryMinus", "BitwiseNot", "LogicalNot"}

func (o UnaryOperator) ron(r *ron) {
	r.unit(enumName(unaryOperatorNames, int(o)))
}

var unaryAssignmentOperatorNames = []string{
	"PrefixIncrement",
	"PrefixDecrement",
	"PostfixIncrement",
	"PostfixDecrement",
}

func (o UnaryAssignmentOperator) ron(r *ron) {
	r.unit(enumName(unaryAssignmentOperatorNames, int(o)))
}

func (t *ArithmeticTargetVariable) ron(r *ron) {
	r.tuple("Variable", func() { r.str(t.Name) })
}

func (t *ArithmeticTargetArrayElement) ron(r *ron) {
	r.tuple("ArrayElement", func() { r.str(t.Name) }, func() { r.node(t.Index) })
}
