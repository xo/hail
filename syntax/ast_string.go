package syntax

// This file ports src/ast.rs of brush-parser.
//
// It holds the methods that print the tree as shell text. They port the
// implementations of Display, and print the same text, fault for fault.

import (
	"strconv"
	"strings"
)

// displayIndent is the indent of one level of the printed text.
const displayIndent = "    "

// writeIndented writes s to b, with displayIndent before each line that is
// not empty. It does what the crate indenter does for brush-parser: the
// first line is indented too, and an empty line stays empty.
func writeIndented(b *strings.Builder, s string) {
	for i, line := range strings.Split(s, "\n") {
		if i > 0 {
			b.WriteByte('\n')
		}
		if line == "" {
			continue
		}
		b.WriteString(displayIndent)
		b.WriteString(line)
	}
}

// indented writes to b what write writes, indented by writeIndented.
func indented(b *strings.Builder, write func(b *strings.Builder)) {
	var inner strings.Builder
	write(&inner)
	writeIndented(b, inner.String())
}

// toString returns what write writes.
func toString(write func(b *strings.Builder)) string {
	var b strings.Builder
	write(&b)
	return b.String()
}

// String returns the program as shell text. It prints the complete
// commands one after the other, with nothing between them.
func (p *Program) String() string { return toString(p.format) }

func (p *Program) format(b *strings.Builder) {
	for i := range p.CompleteCommands {
		p.CompleteCommands[i].format(b)
	}
}

// String returns "&" or ";".
func (o SeparatorOperator) String() string {
	switch o {
	case SeparatorOperatorAsync:
		return "&"
	case SeparatorOperatorSequence:
		return ";"
	}
	return "SeparatorOperator(" + strconv.Itoa(int(o)) + ")"
}

// String returns the list as shell text.
func (l *AndOrList) String() string { return toString(l.format) }

func (l *AndOrList) format(b *strings.Builder) {
	l.First.format(b)
	for _, a := range l.Additional {
		a.format(b)
	}
}

// String returns " && " and the pipeline.
func (a *AndOrAnd) String() string { return toString(a.format) }

func (a *AndOrAnd) format(b *strings.Builder) {
	b.WriteString(" && ")
	a.Pipeline.format(b)
}

// String returns " || " and the pipeline.
func (a *AndOrOr) String() string { return toString(a.format) }

func (a *AndOrOr) format(b *strings.Builder) {
	b.WriteString(" || ")
	a.Pipeline.format(b)
}

// String returns "time".
func (t *PipelineTimedTimed) String() string { return "time" }

func (t *PipelineTimedTimed) format(b *strings.Builder) { b.WriteString(t.String()) }

// String returns "time -p".
func (t *PipelineTimedTimedWithPosixOutput) String() string { return "time -p" }

func (t *PipelineTimedTimedWithPosixOutput) format(b *strings.Builder) {
	b.WriteString(t.String())
}

// String returns the pipeline as shell text. It writes " |" between two
// commands, with no space after the bar.
func (p *Pipeline) String() string { return toString(p.format) }

func (p *Pipeline) format(b *strings.Builder) {
	if p.Timed != nil {
		p.Timed.format(b)
		b.WriteByte(' ')
	}
	if p.Bang {
		b.WriteString("! ")
	}
	for i, c := range p.Seq {
		if i > 0 {
			b.WriteString(" |")
		}
		c.format(b)
	}
}

// String returns the command as shell text.
func (c *CommandSimple) String() string { return toString(c.format) }

func (c *CommandSimple) format(b *strings.Builder) { c.Command.format(b) }

// String returns the command and its redirections as shell text.
func (c *CommandCompound) String() string { return toString(c.format) }

func (c *CommandCompound) format(b *strings.Builder) {
	c.Command.format(b)
	if c.Redirects != nil {
		c.Redirects.format(b)
	}
}

// String returns the function definition as shell text.
func (c *CommandFunction) String() string { return toString(c.format) }

func (c *CommandFunction) format(b *strings.Builder) { c.Definition.format(b) }

// String returns the command as shell text.
func (c *CompoundCommandArithmetic) String() string { return toString(c.format) }

func (c *CompoundCommandArithmetic) format(b *strings.Builder) { c.Command.format(b) }

// String returns the command as shell text.
func (c *CompoundCommandArithmeticForClause) String() string { return toString(c.format) }

func (c *CompoundCommandArithmeticForClause) format(b *strings.Builder) { c.Command.format(b) }

// String returns the command as shell text.
func (c *CompoundCommandBraceGroup) String() string { return toString(c.format) }

func (c *CompoundCommandBraceGroup) format(b *strings.Builder) { c.Command.format(b) }

// String returns the command as shell text.
func (c *CompoundCommandSubshell) String() string { return toString(c.format) }

func (c *CompoundCommandSubshell) format(b *strings.Builder) { c.Command.format(b) }

// String returns the command as shell text.
func (c *CompoundCommandForClause) String() string { return toString(c.format) }

func (c *CompoundCommandForClause) format(b *strings.Builder) { c.Command.format(b) }

// String returns the command as shell text.
func (c *CompoundCommandSelectClause) String() string { return toString(c.format) }

func (c *CompoundCommandSelectClause) format(b *strings.Builder) {
	c.Command.formatLoop(b, "select ")
}

// String returns the command as shell text.
func (c *CompoundCommandCaseClause) String() string { return toString(c.format) }

func (c *CompoundCommandCaseClause) format(b *strings.Builder) { c.Command.format(b) }

// String returns the command as shell text.
func (c *CompoundCommandIfClause) String() string { return toString(c.format) }

func (c *CompoundCommandIfClause) format(b *strings.Builder) { c.Command.format(b) }

// String returns "while " and the loop as shell text.
func (c *CompoundCommandWhileClause) String() string { return toString(c.format) }

func (c *CompoundCommandWhileClause) format(b *strings.Builder) {
	b.WriteString("while ")
	c.Command.format(b)
}

// String returns "until " and the loop as shell text.
func (c *CompoundCommandUntilClause) String() string { return toString(c.format) }

func (c *CompoundCommandUntilClause) format(b *strings.Builder) {
	b.WriteString("until ")
	c.Command.format(b)
}

// String returns the command as shell text.
func (c *CompoundCommandCoprocess) String() string { return toString(c.format) }

func (c *CompoundCommandCoprocess) format(b *strings.Builder) { c.Command.format(b) }

// String returns the expression in "[[ " and " ]]".
func (c *CompoundCommandExtendedTest) String() string { return toString(c.format) }

func (c *CompoundCommandExtendedTest) format(b *strings.Builder) {
	b.WriteString("[[ ")
	c.Command.format(b)
	b.WriteString(" ]]")
}

// String returns the expression in "((" and "))".
func (c *ArithmeticCommand) String() string { return toString(c.format) }

func (c *ArithmeticCommand) format(b *strings.Builder) {
	b.WriteString("((")
	c.Expr.format(b)
	b.WriteString("))")
}

// String returns the list in "( " and " )".
func (c *SubshellCommand) String() string { return toString(c.format) }

func (c *SubshellCommand) format(b *strings.Builder) {
	b.WriteString("( ")
	c.List.format(b)
	b.WriteString(" )")
}

// String returns the loop as shell text. It writes "in" even when the loop
// has no values.
func (c *ForClauseCommand) String() string { return toString(c.format) }

func (c *ForClauseCommand) format(b *strings.Builder) { c.formatLoop(b, "for ") }

// formatLoop writes the loop, after the keyword, which is "for " or
// "select ".
func (c *ForClauseCommand) formatLoop(b *strings.Builder, keyword string) {
	b.WriteString(keyword)
	b.WriteString(c.VariableName)
	b.WriteString(" in ")
	for i := range c.Values {
		if i > 0 {
			b.WriteByte(' ')
		}
		c.Values[i].format(b)
	}
	b.WriteString(";\n")
	c.Body.format(b)
}

// String returns the loop as shell text.
func (c *ArithmeticForClauseCommand) String() string { return toString(c.format) }

func (c *ArithmeticForClauseCommand) format(b *strings.Builder) {
	b.WriteString("for ((")
	if c.Initializer != nil {
		c.Initializer.format(b)
	}
	b.WriteString("; ")
	if c.Condition != nil {
		c.Condition.format(b)
	}
	b.WriteString("; ")
	if c.Updater != nil {
		c.Updater.format(b)
	}
	b.WriteString("))\n")
	c.Body.format(b)
}

// String returns the command as shell text. It writes a space after "in",
// as the shell does when it prints a case command.
func (c *CaseClauseCommand) String() string { return toString(c.format) }

func (c *CaseClauseCommand) format(b *strings.Builder) {
	b.WriteString("case ")
	c.Value.format(b)
	b.WriteString(" in ")
	for i := range c.Cases {
		indented(b, c.Cases[i].format)
	}
	b.WriteString("\nesac")
}

// String returns the list as shell text, one item on each line. It leaves
// out a ";" after the last item.
func (l *CompoundList) String() string { return toString(l.format) }

func (l *CompoundList) format(b *strings.Builder) { l.formatItems(b, false) }

// formatTerminated writes the list and keeps a ";" after the last item, as
// the shell prints the body of a block that a reserved word closes, such as
// fi, else or done.
func (l *CompoundList) formatTerminated(b *strings.Builder) { l.formatItems(b, true) }

// formatItems writes the items of the list, one on each line. It leaves out
// a ";" after the last item unless keepTrailingSeparator is true.
func (l *CompoundList) formatItems(b *strings.Builder, keepTrailingSeparator bool) {
	for i := range l.Items {
		item := &l.Items[i]
		if i > 0 {
			b.WriteByte('\n')
		}
		item.AndOrList.format(b)
		if keepTrailingSeparator || i < len(l.Items)-1 || item.Separator != SeparatorOperatorSequence {
			b.WriteString(item.Separator.String())
		}
	}
}

// String returns the command and its separator.
func (i *CompoundListItem) String() string { return toString(i.format) }

func (i *CompoundListItem) format(b *strings.Builder) {
	i.AndOrList.format(b)
	b.WriteString(i.Separator.String())
}

// String returns the command as shell text, on more than one line.
func (c *IfClauseCommand) String() string { return toString(c.format) }

func (c *IfClauseCommand) format(b *strings.Builder) {
	b.WriteString("if ")
	c.Condition.format(b)
	b.WriteString("; then\n")
	indented(b, c.Then.formatTerminated)
	for i := range c.Elses {
		c.Elses[i].format(b)
	}
	b.WriteString("\nfi")
}

// String returns the clause as shell text. It starts with a new line.
func (c *ElseClause) String() string { return toString(c.format) }

func (c *ElseClause) format(b *strings.Builder) {
	b.WriteByte('\n')
	if c.Condition != nil {
		b.WriteString("elif ")
		c.Condition.format(b)
		b.WriteString("; then\n")
	} else {
		b.WriteString("else\n")
	}
	indented(b, c.Body.formatTerminated)
}

// String returns the command as shell text.
func (c *CoprocessCommand) String() string { return toString(c.format) }

func (c *CoprocessCommand) format(b *strings.Builder) {
	b.WriteString("coproc")
	if c.Name != nil {
		b.WriteByte(' ')
		c.Name.format(b)
	}
	b.WriteByte(' ')
	c.Body.format(b)
}

// String returns the branch as shell text. It starts with a new line, and
// writes " | " between two patterns, as the shell does.
func (i *CaseItem) String() string { return toString(i.format) }

func (i *CaseItem) format(b *strings.Builder) {
	b.WriteByte('\n')
	for j := range i.Patterns {
		if j > 0 {
			b.WriteString(" | ")
		}
		i.Patterns[j].format(b)
	}
	b.WriteString(")\n")
	if i.Cmd != nil {
		indented(b, i.Cmd.format)
	}
	b.WriteByte('\n')
	b.WriteString(i.PostAction.String())
}

// String returns ";;", ";&" or ";;&".
func (a CaseItemPostAction) String() string {
	switch a {
	case CaseItemPostActionExitCase:
		return ";;"
	case CaseItemPostActionUnconditionallyExecuteNextCaseItem:
		return ";&"
	case CaseItemPostActionContinueEvaluatingCases:
		return ";;&"
	}
	return "CaseItemPostAction(" + strconv.Itoa(int(a)) + ")"
}

// String returns the condition, "; " and the body. It does not write the
// while or until keyword.
func (c *WhileOrUntilClauseCommand) String() string { return toString(c.format) }

func (c *WhileOrUntilClauseCommand) format(b *strings.Builder) {
	c.Condition.format(b)
	b.WriteString("; ")
	c.Body.format(b)
}

// String returns the definition as shell text.
func (d *FunctionDefinition) String() string { return toString(d.format) }

func (d *FunctionDefinition) format(b *strings.Builder) {
	b.WriteString(d.Name.Value)
	b.WriteString(" () \n")
	d.Body.format(b)
}

// String returns the body and its redirections as shell text.
func (fb *FunctionBody) String() string { return toString(fb.format) }

func (fb *FunctionBody) format(b *strings.Builder) {
	fb.Command.format(b)
	if fb.Redirects != nil {
		fb.Redirects.format(b)
	}
}

// String returns the group as shell text, on more than one line.
func (c *BraceGroupCommand) String() string { return toString(c.format) }

func (c *BraceGroupCommand) format(b *strings.Builder) {
	b.WriteString("{ \n")
	indented(b, c.List.format)
	b.WriteString("\n}")
}

// String returns the group as shell text, on more than one line.
func (c *DoGroupCommand) String() string { return toString(c.format) }

func (c *DoGroupCommand) format(b *strings.Builder) {
	b.WriteString("do\n")
	indented(b, c.List.formatTerminated)
	b.WriteString("\ndone")
}

// String returns the command as shell text.
func (c *SimpleCommand) String() string { return toString(c.format) }

func (c *SimpleCommand) format(b *strings.Builder) {
	wroteSomething := false
	if c.Prefix != nil {
		c.Prefix.format(b)
		wroteSomething = true
	}
	if c.WordOrName != nil {
		if wroteSomething {
			b.WriteByte(' ')
		}
		c.WordOrName.format(b)
		wroteSomething = true
	}
	if c.Suffix != nil {
		if wroteSomething {
			b.WriteByte(' ')
		}
		c.Suffix.format(b)
	}
}

// String returns the items, with a space between two items.
func (p *CommandPrefix) String() string { return toString(p.format) }

func (p *CommandPrefix) format(b *strings.Builder) { formatItems(b, p.Items) }

// String returns the items, with a space between two items.
func (s *CommandSuffix) String() string { return toString(s.format) }

func (s *CommandSuffix) format(b *strings.Builder) { formatItems(b, s.Items) }

// formatItems writes items with a space between two items.
func formatItems(b *strings.Builder, items []CommandPrefixOrSuffixItem) {
	for i, item := range items {
		if i > 0 {
			b.WriteByte(' ')
		}
		item.format(b)
	}
}

// String returns "<" or ">".
func (k ProcessSubstitutionKind) String() string {
	switch k {
	case ProcessSubstitutionKindRead:
		return "<"
	case ProcessSubstitutionKindWrite:
		return ">"
	}
	return "ProcessSubstitutionKind(" + strconv.Itoa(int(k)) + ")"
}

// String returns the redirection as shell text.
func (i *CommandPrefixOrSuffixItemIoRedirect) String() string { return toString(i.format) }

func (i *CommandPrefixOrSuffixItemIoRedirect) format(b *strings.Builder) { i.Redirect.format(b) }

// String returns the word.
func (i *CommandPrefixOrSuffixItemWord) String() string { return toString(i.format) }

func (i *CommandPrefixOrSuffixItemWord) format(b *strings.Builder) { i.Word.format(b) }

// String returns the text of the assignment.
func (i *CommandPrefixOrSuffixItemAssignmentWord) String() string { return toString(i.format) }

func (i *CommandPrefixOrSuffixItemAssignmentWord) format(b *strings.Builder) { i.Word.format(b) }

// String returns the kind and the subshell in parentheses. The subshell
// prints its own parentheses too, so the text is like "<(( ls ))".
func (i *CommandPrefixOrSuffixItemProcessSubstitution) String() string {
	return toString(i.format)
}

func (i *CommandPrefixOrSuffixItemProcessSubstitution) format(b *strings.Builder) {
	b.WriteString(i.Kind.String())
	b.WriteByte('(')
	i.Command.format(b)
	b.WriteByte(')')
}

// String returns the assignment as shell text, such as "x+=1".
func (a *Assignment) String() string { return toString(a.format) }

func (a *Assignment) format(b *strings.Builder) {
	a.Name.format(b)
	if a.Append {
		b.WriteByte('+')
	}
	b.WriteByte('=')
	a.Value.format(b)
}

// String returns the name.
func (n *AssignmentNameVariableName) String() string { return n.Name }

func (n *AssignmentNameVariableName) format(b *strings.Builder) { b.WriteString(n.Name) }

// String returns the name and the index in brackets.
func (n *AssignmentNameArrayElementName) String() string { return toString(n.format) }

func (n *AssignmentNameArrayElementName) format(b *strings.Builder) {
	b.WriteString(n.Name)
	b.WriteByte('[')
	b.WriteString(n.Index)
	b.WriteByte(']')
}

// String returns the word.
func (v *AssignmentValueScalar) String() string { return toString(v.format) }

func (v *AssignmentValueScalar) format(b *strings.Builder) { v.Word.format(b) }

// String returns the elements in parentheses, such as "(a [2]=b)".
func (v *AssignmentValueArray) String() string { return toString(v.format) }

func (v *AssignmentValueArray) format(b *strings.Builder) {
	b.WriteByte('(')
	for i := range v.Elements {
		e := &v.Elements[i]
		if i > 0 {
			b.WriteByte(' ')
		}
		if e.Key != nil {
			b.WriteByte('[')
			e.Key.format(b)
			if e.Append {
				b.WriteString("]+=")
			} else {
				b.WriteString("]=")
			}
		}
		e.Value.format(b)
	}
	b.WriteByte(')')
}

// String returns the redirections, with nothing between them.
func (l *RedirectList) String() string { return toString(l.format) }

func (l *RedirectList) format(b *strings.Builder) {
	for _, r := range l.Items {
		r.format(b)
	}
}

// writeFdOrVar writes the name in braces when name is not "", and fd
// otherwise.
func writeFdOrVar(b *strings.Builder, fd *IoFd, name string) {
	if name != "" {
		b.WriteString("{" + name + "}")
		return
	}
	writeFd(b, fd)
}

// writeFd writes fd when it is not nil.
func writeFd(b *strings.Builder, fd *IoFd) {
	if fd != nil {
		b.WriteString(strconv.FormatInt(int64(*fd), 10))
	}
}

// String returns the redirection as shell text, such as "2> file".
func (r *IoRedirectFile) String() string { return toString(r.format) }

func (r *IoRedirectFile) format(b *strings.Builder) {
	writeFdOrVar(b, r.Fd, r.FdVar)
	b.WriteString(r.Kind.String())
	b.WriteByte(' ')
	r.Target.format(b)
}

// String returns "<<" and the here-document as shell text.
func (r *IoRedirectHereDocument) String() string { return toString(r.format) }

func (r *IoRedirectHereDocument) format(b *strings.Builder) {
	writeFdOrVar(b, r.Fd, r.FdVar)
	b.WriteString("<<")
	r.Doc.format(b)
}

// String returns "<<< " and the word.
func (r *IoRedirectHereString) String() string { return toString(r.format) }

func (r *IoRedirectHereString) format(b *strings.Builder) {
	writeFdOrVar(b, r.Fd, r.FdVar)
	b.WriteString("<<< ")
	r.Word.format(b)
}

// String returns "&> " or "&>> " and the target.
func (r *IoRedirectOutputAndError) String() string { return toString(r.format) }

func (r *IoRedirectOutputAndError) format(b *strings.Builder) {
	b.WriteString("&>")
	if r.Append {
		b.WriteByte('>')
	}
	b.WriteByte(' ')
	r.Target.format(b)
}

// String returns the operator of the redirection, such as ">>".
func (k IoFileRedirectKind) String() string {
	switch k {
	case IoFileRedirectKindRead:
		return "<"
	case IoFileRedirectKindWrite:
		return ">"
	case IoFileRedirectKindAppend:
		return ">>"
	case IoFileRedirectKindReadAndWrite:
		return "<>"
	case IoFileRedirectKindClobber:
		return ">|"
	case IoFileRedirectKindDuplicateInput:
		return "<&"
	case IoFileRedirectKindDuplicateOutput:
		return ">&"
	}
	return "IoFileRedirectKind(" + strconv.Itoa(int(k)) + ")"
}

// String returns the path.
func (t *IoFileRedirectTargetFilename) String() string { return toString(t.format) }

func (t *IoFileRedirectTargetFilename) format(b *strings.Builder) { t.Word.format(b) }

// String returns the number of the file descriptor.
func (t *IoFileRedirectTargetFd) String() string { return toString(t.format) }

func (t *IoFileRedirectTargetFd) format(b *strings.Builder) { writeFd(b, &t.Fd) }

// String returns the kind and the subshell, such as "<( ls )".
func (t *IoFileRedirectTargetProcessSubstitution) String() string { return toString(t.format) }

func (t *IoFileRedirectTargetProcessSubstitution) format(b *strings.Builder) {
	b.WriteString(t.Kind.String())
	t.Command.format(b)
}

// String returns the word.
func (t *IoFileRedirectTargetDuplicate) String() string { return toString(t.format) }

func (t *IoFileRedirectTargetDuplicate) format(b *strings.Builder) { t.Word.format(b) }

// String returns the here-document as shell text: the delimiter, a new line,
// the body, the delimiter and a new line. It writes "-" first when tabs are
// removed. It does not write "<<".
func (d *IoHereDocument) String() string { return toString(d.format) }

func (d *IoHereDocument) format(b *strings.Builder) {
	if d.RemoveTabs {
		b.WriteByte('-')
	}
	d.HereEnd.format(b)
	b.WriteByte('\n')
	d.Doc.format(b)
	d.HereEnd.format(b)
	b.WriteByte('\n')
}

// String returns an empty string.
func (*TestExprFalse) String() string { return "" }

func (*TestExprFalse) format(*strings.Builder) {}

// String returns the string.
func (e *TestExprLiteral) String() string { return e.Value }

func (e *TestExprLiteral) format(b *strings.Builder) { b.WriteString(e.Value) }

// String returns the two expressions with " -a " between them.
func (e *TestExprAnd) String() string { return toString(e.format) }

func (e *TestExprAnd) format(b *strings.Builder) {
	e.Left.format(b)
	b.WriteString(" -a ")
	e.Right.format(b)
}

// String returns the two expressions with " -o " between them.
func (e *TestExprOr) String() string { return toString(e.format) }

func (e *TestExprOr) format(b *strings.Builder) {
	e.Left.format(b)
	b.WriteString(" -o ")
	e.Right.format(b)
}

// String returns "! " and the expression.
func (e *TestExprNot) String() string { return toString(e.format) }

func (e *TestExprNot) format(b *strings.Builder) {
	b.WriteString("! ")
	e.Expr.format(b)
}

// String returns the expression in "( " and " )".
func (e *TestExprParenthesized) String() string { return toString(e.format) }

func (e *TestExprParenthesized) format(b *strings.Builder) {
	b.WriteString("( ")
	e.Expr.format(b)
	b.WriteString(" )")
}

// String returns the predicate and the operand.
func (e *TestExprUnaryTest) String() string { return toString(e.format) }

func (e *TestExprUnaryTest) format(b *strings.Builder) {
	b.WriteString(e.Predicate.String())
	b.WriteByte(' ')
	b.WriteString(e.Operand)
}

// String returns the predicate, the left operand and the right operand, in
// that order, as brush-parser does. The predicate comes first and not
// between the operands.
func (e *TestExprBinaryTest) String() string { return toString(e.format) }

func (e *TestExprBinaryTest) format(b *strings.Builder) {
	b.WriteString(e.Predicate.String())
	b.WriteByte(' ')
	b.WriteString(e.Left)
	b.WriteByte(' ')
	b.WriteString(e.Right)
}

// String returns the two expressions with " && " between them.
func (e *ExtendedTestExprAnd) String() string { return toString(e.format) }

func (e *ExtendedTestExprAnd) format(b *strings.Builder) {
	e.Left.format(b)
	b.WriteString(" && ")
	e.Right.format(b)
}

// String returns the two expressions with " || " between them.
func (e *ExtendedTestExprOr) String() string { return toString(e.format) }

func (e *ExtendedTestExprOr) format(b *strings.Builder) {
	e.Left.format(b)
	b.WriteString(" || ")
	e.Right.format(b)
}

// String returns "! " and the expression.
func (e *ExtendedTestExprNot) String() string { return toString(e.format) }

func (e *ExtendedTestExprNot) format(b *strings.Builder) {
	b.WriteString("! ")
	e.Expr.format(b)
}

// String returns the expression in "( " and " )".
func (e *ExtendedTestExprParenthesized) String() string { return toString(e.format) }

func (e *ExtendedTestExprParenthesized) format(b *strings.Builder) {
	b.WriteString("( ")
	e.Expr.format(b)
	b.WriteString(" )")
}

// String returns the predicate and the operand.
func (e *ExtendedTestExprUnaryTest) String() string { return toString(e.format) }

func (e *ExtendedTestExprUnaryTest) format(b *strings.Builder) {
	b.WriteString(e.Predicate.String())
	b.WriteByte(' ')
	e.Operand.format(b)
}

// String returns the left operand, the predicate and the right operand.
func (e *ExtendedTestExprBinaryTest) String() string { return toString(e.format) }

func (e *ExtendedTestExprBinaryTest) format(b *strings.Builder) {
	e.Left.format(b)
	b.WriteByte(' ')
	b.WriteString(e.Predicate.String())
	b.WriteByte(' ')
	e.Right.format(b)
}

// String returns the expression. It does not write "[[" and "]]".
func (c *ExtendedTestExprCommand) String() string { return toString(c.format) }

func (c *ExtendedTestExprCommand) format(b *strings.Builder) { c.Expr.format(b) }

// String returns the option of the test, such as "-f".
func (p UnaryPredicate) String() string {
	switch p {
	case UnaryPredicateFileExists:
		return "-e"
	case UnaryPredicateFileExistsAndIsBlockSpecialFile:
		return "-b"
	case UnaryPredicateFileExistsAndIsCharSpecialFile:
		return "-c"
	case UnaryPredicateFileExistsAndIsDir:
		return "-d"
	case UnaryPredicateFileExistsAndIsRegularFile:
		return "-f"
	case UnaryPredicateFileExistsAndIsSetgid:
		return "-g"
	case UnaryPredicateFileExistsAndIsSymlink:
		return "-h"
	case UnaryPredicateFileExistsAndHasStickyBit:
		return "-k"
	case UnaryPredicateFileExistsAndIsFifo:
		return "-p"
	case UnaryPredicateFileExistsAndIsReadable:
		return "-r"
	case UnaryPredicateFileExistsAndIsNotZeroLength:
		return "-s"
	case UnaryPredicateFdIsOpenTerminal:
		return "-t"
	case UnaryPredicateFileExistsAndIsSetuid:
		return "-u"
	case UnaryPredicateFileExistsAndIsWritable:
		return "-w"
	case UnaryPredicateFileExistsAndIsExecutable:
		return "-x"
	case UnaryPredicateFileExistsAndOwnedByEffectiveGroupID:
		return "-G"
	case UnaryPredicateFileExistsAndModifiedSinceLastRead:
		return "-N"
	case UnaryPredicateFileExistsAndOwnedByEffectiveUserID:
		return "-O"
	case UnaryPredicateFileExistsAndIsSocket:
		return "-S"
	case UnaryPredicateShellOptionEnabled:
		return "-o"
	case UnaryPredicateShellVariableIsSetAndAssigned:
		return "-v"
	case UnaryPredicateShellVariableIsSetAndNameRef:
		return "-R"
	case UnaryPredicateStringHasZeroLength:
		return "-z"
	case UnaryPredicateStringHasNonZeroLength:
		return "-n"
	}
	return "UnaryPredicate(" + strconv.Itoa(int(p)) + ")"
}

// String returns the operator of the test, such as "-nt" or "==".
func (p BinaryPredicate) String() string {
	switch p {
	case BinaryPredicateFilesReferToSameDeviceAndInodeNumbers:
		return "-ef"
	case BinaryPredicateLeftFileIsNewerOrExistsWhenRightDoesNot:
		return "-nt"
	case BinaryPredicateLeftFileIsOlderOrDoesNotExistWhenRightDoes:
		return "-ot"
	case BinaryPredicateStringExactlyMatchesPattern:
		return "=="
	case BinaryPredicateStringDoesNotExactlyMatchPattern:
		return "!="
	case BinaryPredicateStringMatchesRegex:
		return "=~"
	case BinaryPredicateStringContainsSubstring:
		return "=~"
	case BinaryPredicateStringExactlyMatchesString:
		return "=="
	case BinaryPredicateStringDoesNotExactlyMatchString:
		return "!="
	case BinaryPredicateLeftSortsBeforeRight:
		return "<"
	case BinaryPredicateLeftSortsAfterRight:
		return ">"
	case BinaryPredicateArithmeticEqualTo:
		return "-eq"
	case BinaryPredicateArithmeticNotEqualTo:
		return "-ne"
	case BinaryPredicateArithmeticLessThan:
		return "-lt"
	case BinaryPredicateArithmeticLessThanOrEqualTo:
		return "-le"
	case BinaryPredicateArithmeticGreaterThan:
		return "-gt"
	case BinaryPredicateArithmeticGreaterThanOrEqualTo:
		return "-ge"
	}
	return "BinaryPredicate(" + strconv.Itoa(int(p)) + ")"
}

// String returns the text of the word.
func (w *Word) String() string { return w.Value }

func (w *Word) format(b *strings.Builder) { b.WriteString(w.Value) }

// String returns the text of the expression.
func (e *UnexpandedArithmeticExpr) String() string { return e.Value }

func (e *UnexpandedArithmeticExpr) format(b *strings.Builder) { b.WriteString(e.Value) }

// String returns the integer in decimal.
func (e *ArithmeticExprLiteral) String() string { return strconv.FormatInt(e.Value, 10) }

func (e *ArithmeticExprLiteral) format(b *strings.Builder) { b.WriteString(e.String()) }

// String returns the target.
func (e *ArithmeticExprReference) String() string { return toString(e.format) }

func (e *ArithmeticExprReference) format(b *strings.Builder) { e.Target.format(b) }

// String returns the operator and the operand, with no space between them.
func (e *ArithmeticExprUnaryOp) String() string { return toString(e.format) }

func (e *ArithmeticExprUnaryOp) format(b *strings.Builder) {
	b.WriteString(e.Op.String())
	e.Operand.format(b)
}

// String returns the two operands with the operator between them. It writes
// a space on each side of the operator, except for a comma, which gets a
// space after it only.
func (e *ArithmeticExprBinaryOp) String() string { return toString(e.format) }

func (e *ArithmeticExprBinaryOp) format(b *strings.Builder) {
	e.Left.format(b)
	if e.Op != BinaryOperatorComma {
		b.WriteByte(' ')
	}
	b.WriteString(e.Op.String())
	b.WriteByte(' ')
	e.Right.format(b)
}

// String returns the expression as "c ? a : b".
func (e *ArithmeticExprConditional) String() string { return toString(e.format) }

func (e *ArithmeticExprConditional) format(b *strings.Builder) {
	e.Condition.format(b)
	b.WriteString(" ? ")
	e.Then.format(b)
	b.WriteString(" : ")
	e.Else.format(b)
}

// String returns the assignment as "x = e".
func (e *ArithmeticExprAssignment) String() string { return toString(e.format) }

func (e *ArithmeticExprAssignment) format(b *strings.Builder) {
	e.Target.format(b)
	b.WriteString(" = ")
	e.Value.format(b)
}

// String returns the assignment as "x op= e".
func (e *ArithmeticExprBinaryAssignment) String() string { return toString(e.format) }

func (e *ArithmeticExprBinaryAssignment) format(b *strings.Builder) {
	e.Target.format(b)
	b.WriteByte(' ')
	b.WriteString(e.Op.String())
	b.WriteString("= ")
	e.Operand.format(b)
}

// String returns the target with the operator before it or after it.
func (e *ArithmeticExprUnaryAssignment) String() string { return toString(e.format) }

func (e *ArithmeticExprUnaryAssignment) format(b *strings.Builder) {
	switch e.Op {
	case UnaryAssignmentOperatorPrefixIncrement, UnaryAssignmentOperatorPrefixDecrement:
		b.WriteString(e.Op.String())
		e.Target.format(b)
	default:
		e.Target.format(b)
		b.WriteString(e.Op.String())
	}
}

// String returns the operator, such as "**".
func (o BinaryOperator) String() string {
	switch o {
	case BinaryOperatorPower:
		return "**"
	case BinaryOperatorMultiply:
		return "*"
	case BinaryOperatorDivide:
		return "/"
	case BinaryOperatorModulo:
		return "%"
	case BinaryOperatorComma:
		return ","
	case BinaryOperatorAdd:
		return "+"
	case BinaryOperatorSubtract:
		return "-"
	case BinaryOperatorShiftLeft:
		return "<<"
	case BinaryOperatorShiftRight:
		return ">>"
	case BinaryOperatorLessThan:
		return "<"
	case BinaryOperatorLessThanOrEqualTo:
		return "<="
	case BinaryOperatorGreaterThan:
		return ">"
	case BinaryOperatorGreaterThanOrEqualTo:
		return ">="
	case BinaryOperatorEquals:
		return "=="
	case BinaryOperatorNotEquals:
		return "!="
	case BinaryOperatorBitwiseAnd:
		return "&"
	case BinaryOperatorBitwiseXor:
		return "^"
	case BinaryOperatorBitwiseOr:
		return "|"
	case BinaryOperatorLogicalAnd:
		return "&&"
	case BinaryOperatorLogicalOr:
		return "||"
	}
	return "BinaryOperator(" + strconv.Itoa(int(o)) + ")"
}

// String returns the operator, such as "~".
func (o UnaryOperator) String() string {
	switch o {
	case UnaryOperatorUnaryPlus:
		return "+"
	case UnaryOperatorUnaryMinus:
		return "-"
	case UnaryOperatorBitwiseNot:
		return "~"
	case UnaryOperatorLogicalNot:
		return "!"
	}
	return "UnaryOperator(" + strconv.Itoa(int(o)) + ")"
}

// String returns "++" or "--".
func (o UnaryAssignmentOperator) String() string {
	switch o {
	case UnaryAssignmentOperatorPrefixIncrement, UnaryAssignmentOperatorPostfixIncrement:
		return "++"
	case UnaryAssignmentOperatorPrefixDecrement, UnaryAssignmentOperatorPostfixDecrement:
		return "--"
	}
	return "UnaryAssignmentOperator(" + strconv.Itoa(int(o)) + ")"
}

// String returns the name of the variable.
func (t *ArithmeticTargetVariable) String() string { return t.Name }

func (t *ArithmeticTargetVariable) format(b *strings.Builder) { b.WriteString(t.Name) }

// String returns the name of the array and the index in brackets.
func (t *ArithmeticTargetArrayElement) String() string { return toString(t.format) }

func (t *ArithmeticTargetArrayElement) format(b *strings.Builder) {
	b.WriteString(t.Name)
	b.WriteByte('[')
	t.Index.format(b)
	b.WriteByte(']')
}
