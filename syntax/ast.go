package syntax

// This file ports src/ast.rs of brush-parser.

import (
	"iter"
	"strings"
)

// Locator is a part of a script that can know where it is in the text. It
// ports the trait SourceLocation of brush-parser.
type Locator interface {
	// Location returns the span of the text that the part comes from. The
	// second result is false when the span is not known.
	Location() (Span, bool)
}

// Node is a node of the abstract syntax tree. String prints the node as
// shell text, and Location gives its place in the script.
type Node interface {
	Locator
	String() string
}

// maybeLocation returns the span from the start of start to the end of end.
// It returns false when one of the two is not known.
func maybeLocation(start Span, hasStart bool, end Span, hasEnd bool) (Span, bool) {
	if !hasStart || !hasEnd {
		return Span{}, false
	}
	return spanWithin(start, end), true
}

// Program is a complete shell program.
type Program struct {
	// CompleteCommands is the sequence of complete commands.
	CompleteCommands []CompleteCommand
}

// Location returns the span from the first complete command to the last.
func (p *Program) Location() (Span, bool) {
	if len(p.CompleteCommands) == 0 {
		return Span{}, false
	}
	start, okStart := p.CompleteCommands[0].Location()
	end, okEnd := p.CompleteCommands[len(p.CompleteCommands)-1].Location()
	return maybeLocation(start, okStart, end, okEnd)
}

// CompleteCommand is a complete shell command.
type CompleteCommand = CompoundList

// CompleteCommandItem is one item of a complete shell command.
type CompleteCommandItem = CompoundListItem

// SeparatorOperator tells whether the command before it runs synchronously
// or asynchronously.
type SeparatorOperator int

// The separator operators.
const (
	// SeparatorOperatorAsync runs the command before it asynchronously (&).
	SeparatorOperatorAsync SeparatorOperator = iota
	// SeparatorOperatorSequence runs the command before it synchronously (;).
	SeparatorOperatorSequence
)

// AndOrList is a sequence of pipelines that boolean operators connect.
type AndOrList struct {
	// First is the first pipeline.
	First Pipeline
	// Additional holds the pipelines after the first, in order.
	Additional []AndOr
}

// Location returns the span from the first pipeline to the last. When the
// last pipeline has no known location, it returns the location of the first.
func (l *AndOrList) Location() (Span, bool) {
	start, okStart := l.First.Location()
	if len(l.Additional) == 0 {
		return start, okStart
	}
	end, okEnd := l.Additional[len(l.Additional)-1].Location()
	if okStart && okEnd {
		return spanWithin(start, end), true
	}
	return start, okStart
}

// All returns each pipeline of the list with the operator before it. The
// first pipeline comes with PipelineOperatorAnd.
func (l *AndOrList) All() iter.Seq2[PipelineOperator, *Pipeline] {
	return func(yield func(PipelineOperator, *Pipeline) bool) {
		if !yield(PipelineOperatorAnd, &l.First) {
			return
		}
		for _, a := range l.Additional {
			switch a := a.(type) {
			case *AndOrAnd:
				if !yield(PipelineOperatorAnd, &a.Pipeline) {
					return
				}
			case *AndOrOr:
				if !yield(PipelineOperatorOr, &a.Pipeline) {
					return
				}
			}
		}
	}
}

// PipelineOperator is a boolean operator that connects pipelines in an
// AndOrList.
type PipelineOperator int

// The pipeline operators.
const (
	// PipelineOperatorAnd is the boolean AND operator.
	PipelineOperatorAnd PipelineOperator = iota
	// PipelineOperatorOr is the boolean OR operator.
	PipelineOperatorOr
)

// Matches reports whether a uses the operator o.
func (o PipelineOperator) Matches(a AndOr) bool {
	return a.Operator() == o
}

// NewAndOr returns an AndOr with the operator op and the pipeline p.
func NewAndOr(op PipelineOperator, p Pipeline) AndOr {
	if op == PipelineOperatorOr {
		return &AndOrOr{Pipeline: p}
	}
	return &AndOrAnd{Pipeline: p}
}

// AndOr is a boolean operator and the pipeline after it.
type AndOr interface {
	Node
	// Operator returns the operator of the AndOr.
	Operator() PipelineOperator
	andOr()
	format(b *strings.Builder)
}

// AndOrAnd runs its pipeline only when the command before it succeeded.
type AndOrAnd struct {
	// Pipeline is the pipeline after the operator.
	Pipeline Pipeline
}

// AndOrOr runs its pipeline only when the command before it did not succeed.
type AndOrOr struct {
	// Pipeline is the pipeline after the operator.
	Pipeline Pipeline
}

func (*AndOrAnd) andOr() {}
func (*AndOrOr) andOr()  {}

// Operator returns PipelineOperatorAnd.
func (*AndOrAnd) Operator() PipelineOperator { return PipelineOperatorAnd }

// Operator returns PipelineOperatorOr.
func (*AndOrOr) Operator() PipelineOperator { return PipelineOperatorOr }

// Location returns the location of the pipeline. It does not include the
// operator.
func (a *AndOrAnd) Location() (Span, bool) { return a.Pipeline.Location() }

// Location returns the location of the pipeline. It does not include the
// operator.
func (a *AndOrOr) Location() (Span, bool) { return a.Pipeline.Location() }

// PipelineTimed is the kind of timing that a pipeline asks for.
type PipelineTimed interface {
	Node
	// IsPosixOutput reports whether the timing uses the output of POSIX.
	IsPosixOutput() bool
	pipelineTimed()
	format(b *strings.Builder)
}

// PipelineTimedTimed times the pipeline with the output of bash.
type PipelineTimedTimed struct {
	// Loc is the location of the time keyword.
	Loc Span
}

// PipelineTimedTimedWithPosixOutput times the pipeline with the output of
// POSIX.
type PipelineTimedTimedWithPosixOutput struct {
	// Loc is the location of the time keyword and its option.
	Loc Span
}

func (*PipelineTimedTimed) pipelineTimed()                {}
func (*PipelineTimedTimedWithPosixOutput) pipelineTimed() {}

// IsPosixOutput returns false.
func (*PipelineTimedTimed) IsPosixOutput() bool { return false }

// IsPosixOutput returns true.
func (*PipelineTimedTimedWithPosixOutput) IsPosixOutput() bool { return true }

// Location returns the location of the keyword.
func (t *PipelineTimedTimed) Location() (Span, bool) { return t.Loc, true }

// Location returns the location of the keyword and its option.
func (t *PipelineTimedTimedWithPosixOutput) Location() (Span, bool) { return t.Loc, true }

// Pipeline is a sequence of commands. The output of each command goes to the
// standard input of the command after it.
type Pipeline struct {
	// Timed asks for the time of the pipeline to be reported. It is nil when
	// the pipeline is not timed.
	Timed PipelineTimed
	// Bang tells whether the result of the pipeline is negated.
	Bang bool
	// Seq is the sequence of commands in the pipeline.
	Seq []Command
}

// Location returns the span from the time keyword, or else from the first
// command, to the last command. It does not include a bang.
func (p *Pipeline) Location() (Span, bool) {
	var start Span
	okStart := false
	if p.Timed != nil {
		start, okStart = p.Timed.Location()
	}
	if !okStart && len(p.Seq) != 0 {
		start, okStart = p.Seq[0].Location()
	}
	if len(p.Seq) == 0 {
		return Span{}, false
	}
	end, okEnd := p.Seq[len(p.Seq)-1].Location()
	return maybeLocation(start, okStart, end, okEnd)
}

// Command is a shell command.
type Command interface {
	Node
	command()
	format(b *strings.Builder)
}

// CommandSimple is a simple command. It runs an external command, a builtin,
// a shell function or the like.
type CommandSimple struct {
	// Command is the simple command.
	Command SimpleCommand
}

// CommandCompound is a compound command, made of other commands.
type CommandCompound struct {
	// Command is the compound command.
	Command CompoundCommand
	// Redirects holds the redirections of the command. It is nil when the
	// command has none.
	Redirects *RedirectList
}

// CommandFunction defines a shell function.
type CommandFunction struct {
	// Definition is the definition of the function.
	Definition FunctionDefinition
}

func (*CommandSimple) command()   {}
func (*CommandCompound) command() {}
func (*CommandFunction) command() {}

// Location returns the location of the simple command.
func (c *CommandSimple) Location() (Span, bool) { return c.Command.Location() }

// Location returns the span from the compound command to its last
// redirection. When the redirections have no known location, it returns the
// location of the compound command.
func (c *CommandCompound) Location() (Span, bool) {
	start, okStart := c.Command.Location()
	if c.Redirects != nil {
		end, okEnd := c.Redirects.Location()
		if okStart && okEnd {
			return spanWithin(start, end), true
		}
	}
	return start, okStart
}

// Location returns the location of the function definition.
func (c *CommandFunction) Location() (Span, bool) { return c.Definition.Location() }

// CompoundCommand is a compound command, which can hold other commands.
type CompoundCommand interface {
	Node
	compoundCommand()
	format(b *strings.Builder)
}

// CompoundCommandArithmetic is an arithmetic command, such as ((x+1)).
type CompoundCommandArithmetic struct {
	// Command is the arithmetic command.
	Command ArithmeticCommand
}

// CompoundCommandArithmeticForClause is an arithmetic for loop, such as
// for ((i=0; i<3; i++)).
type CompoundCommandArithmeticForClause struct {
	// Command is the arithmetic for loop.
	Command ArithmeticForClauseCommand
}

// CompoundCommandBraceGroup is a group of commands in braces.
type CompoundCommandBraceGroup struct {
	// Command is the brace group.
	Command BraceGroupCommand
}

// CompoundCommandSubshell is a list of commands that runs in a subshell.
type CompoundCommandSubshell struct {
	// Command is the subshell.
	Command SubshellCommand
}

// CompoundCommandForClause is a for loop over a list of values.
type CompoundCommandForClause struct {
	// Command is the for loop.
	Command ForClauseCommand
}

// CompoundCommandSelectClause is a select command, which reads the choice
// of a word of a menu and runs its body for it, until a break. Its syntax
// is that of a for loop. brush-parser has no select, and the port departs
// from it here.
type CompoundCommandSelectClause struct {
	// Command is the select command, in the form of a for loop.
	Command ForClauseCommand
}

// CompoundCommandCaseClause is a case command. It selects commands by
// patterns that match a value.
type CompoundCommandCaseClause struct {
	// Command is the case command.
	Command CaseClauseCommand
}

// CompoundCommandIfClause is an if command.
type CompoundCommandIfClause struct {
	// Command is the if command.
	Command IfClauseCommand
}

// CompoundCommandWhileClause is a while loop. It runs while a condition is
// true.
type CompoundCommandWhileClause struct {
	// Command is the loop.
	Command WhileOrUntilClauseCommand
}

// CompoundCommandUntilClause is an until loop. It runs until a condition is
// true.
type CompoundCommandUntilClause struct {
	// Command is the loop.
	Command WhileOrUntilClauseCommand
}

// CompoundCommandCoprocess is a coprocess. It runs a command asynchronously
// in a subshell.
type CompoundCommandCoprocess struct {
	// Command is the coprocess.
	Command CoprocessCommand
}

// CompoundCommandExtendedTest is an extended test command, such as
// [[ -f x ]].
type CompoundCommandExtendedTest struct {
	// Command is the extended test command.
	Command ExtendedTestExprCommand
}

func (*CompoundCommandArithmetic) compoundCommand()          {}
func (*CompoundCommandArithmeticForClause) compoundCommand() {}
func (*CompoundCommandBraceGroup) compoundCommand()          {}
func (*CompoundCommandSubshell) compoundCommand()            {}
func (*CompoundCommandForClause) compoundCommand()           {}
func (*CompoundCommandSelectClause) compoundCommand()        {}
func (*CompoundCommandCaseClause) compoundCommand()          {}
func (*CompoundCommandIfClause) compoundCommand()            {}
func (*CompoundCommandWhileClause) compoundCommand()         {}
func (*CompoundCommandUntilClause) compoundCommand()         {}
func (*CompoundCommandCoprocess) compoundCommand()           {}
func (*CompoundCommandExtendedTest) compoundCommand()        {}

// Location returns the location of the command.
func (c *CompoundCommandArithmetic) Location() (Span, bool) { return c.Command.Location() }

// Location returns the location of the command.
func (c *CompoundCommandArithmeticForClause) Location() (Span, bool) { return c.Command.Location() }

// Location returns the location of the command.
func (c *CompoundCommandBraceGroup) Location() (Span, bool) { return c.Command.Location() }

// Location returns the location of the command.
func (c *CompoundCommandSubshell) Location() (Span, bool) { return c.Command.Location() }

// Location returns the location of the command.
func (c *CompoundCommandForClause) Location() (Span, bool) { return c.Command.Location() }

// Location returns the location of the command.
func (c *CompoundCommandSelectClause) Location() (Span, bool) { return c.Command.Location() }

// Location returns the location of the command.
func (c *CompoundCommandCaseClause) Location() (Span, bool) { return c.Command.Location() }

// Location returns the location of the command.
func (c *CompoundCommandIfClause) Location() (Span, bool) { return c.Command.Location() }

// Location returns the location of the command.
func (c *CompoundCommandWhileClause) Location() (Span, bool) { return c.Command.Location() }

// Location returns the location of the command.
func (c *CompoundCommandUntilClause) Location() (Span, bool) { return c.Command.Location() }

// Location returns the location of the command.
func (c *CompoundCommandCoprocess) Location() (Span, bool) { return c.Command.Location() }

// Location returns the location of the command.
func (c *CompoundCommandExtendedTest) Location() (Span, bool) { return c.Command.Location() }

// ArithmeticCommand is an arithmetic command. It evaluates an arithmetic
// expression.
type ArithmeticCommand struct {
	// Expr is the text of the expression. It is not parsed or expanded.
	Expr UnexpandedArithmeticExpr
	// Text is the text between "((" and "))" as the script wrote it, with
	// its spaces, or "" when the parser does not know it. bash prints this
	// text when it prints the command. brush has no such field.
	Text string
	// Loc is the location of the command.
	Loc Span
}

// Location returns the location of the command.
func (c *ArithmeticCommand) Location() (Span, bool) { return c.Loc, true }

// SubshellCommand is a list of commands that runs in a subshell.
type SubshellCommand struct {
	// List is the list of commands.
	List CompoundList
	// Loc is the location of the subshell.
	Loc Span
}

// Location returns the location of the subshell.
func (c *SubshellCommand) Location() (Span, bool) { return c.Loc, true }

// ForClauseCommand is a for loop over a list of values.
type ForClauseCommand struct {
	// VariableName is the name of the variable that takes each value.
	VariableName string
	// Values holds the values of the loop. It is nil when the loop has no
	// in, and the loop then runs over the positional parameters. A list
	// that is empty but not nil is a list that is present.
	Values []Word
	// Body is the command that runs for each value.
	Body DoGroupCommand
	// Loc is the location of the loop.
	Loc Span
}

// Location returns the location of the loop.
func (c *ForClauseCommand) Location() (Span, bool) { return c.Loc, true }

// ArithmeticForClauseCommand is an arithmetic for loop. It runs until an
// arithmetic condition is false.
type ArithmeticForClauseCommand struct {
	// Initializer is evaluated before the first pass of the loop. It is nil
	// when the loop has none.
	Initializer *UnexpandedArithmeticExpr
	// Condition is evaluated before each pass, and ends the loop. It is nil
	// when the loop has none.
	Condition *UnexpandedArithmeticExpr
	// Updater is evaluated after each pass. It is nil when the loop has none.
	Updater *UnexpandedArithmeticExpr
	// Text is the text between "((" and "))" as the script wrote it, with
	// its spaces, or "" when the parser does not know it. bash prints this
	// text when it prints the loop. brush has no such field.
	Text string
	// Body is the command that runs on each pass.
	Body DoGroupCommand
	// Loc is the location of the loop.
	Loc Span
}

// Location returns the location of the loop.
func (c *ArithmeticForClauseCommand) Location() (Span, bool) { return c.Loc, true }

// CaseClauseCommand is a case command. It selects commands by patterns that
// match a value.
type CaseClauseCommand struct {
	// Value is the value to match.
	Value Word
	// Cases holds the branches of the command.
	Cases []CaseItem
	// Loc is the location of the command.
	Loc Span
}

// Location returns the location of the command.
func (c *CaseClauseCommand) Location() (Span, bool) { return c.Loc, true }

// CompoundList is a sequence of commands.
type CompoundList struct {
	// Items holds the commands, each with its separator.
	Items []CompoundListItem
}

// Location returns the span from the first item to the last. It does not
// include a separator after the last item.
func (l *CompoundList) Location() (Span, bool) {
	if len(l.Items) == 0 {
		return Span{}, false
	}
	start, okStart := l.Items[0].Location()
	end, okEnd := l.Items[len(l.Items)-1].Location()
	return maybeLocation(start, okStart, end, okEnd)
}

// CompoundListItem is one item of a CompoundList.
type CompoundListItem struct {
	// AndOrList is the command of the item.
	AndOrList AndOrList
	// Separator is the separator after the command.
	Separator SeparatorOperator
}

// Location returns the location of the command. It does not include the
// separator.
func (i *CompoundListItem) Location() (Span, bool) { return i.AndOrList.Location() }

// IfClauseCommand is an if command.
type IfClauseCommand struct {
	// Condition is the command whose result is tested.
	Condition CompoundList
	// Then is the command that runs when the condition is true.
	Then CompoundList
	// Elses holds the elif and else clauses, in order. They are tested when
	// the condition is false. It is nil when the command has none.
	Elses []ElseClause
	// Loc is the location of the command.
	Loc Span
}

// Location returns the location of the command.
func (c *IfClauseCommand) Location() (Span, bool) { return c.Loc, true }

// ElseClause is an elif clause or an else clause of an if command.
type ElseClause struct {
	// Condition is the condition of an elif clause. It is nil for an else
	// clause.
	Condition *CompoundList
	// Body is the command that runs when the clause is selected.
	Body CompoundList
}

// CoprocessCommand is a coprocess. It runs a command asynchronously in a
// subshell.
type CoprocessCommand struct {
	// Name is the name of the coprocess. It is nil when the coprocess has no
	// name.
	Name *Word
	// Body is the command that runs as the coprocess. It can be a simple or a
	// compound command.
	Body Command
	// Loc is the location of the command.
	Loc Span
}

// Location returns the location of the command.
func (c *CoprocessCommand) Location() (Span, bool) { return c.Loc, true }

// CaseItem is one branch of a case command.
type CaseItem struct {
	// Patterns holds the patterns that select the branch.
	Patterns []Word
	// Cmd is the command that runs when the branch is selected. It is nil
	// when the branch has no command.
	Cmd *CompoundList
	// PostAction is what happens after the command runs.
	PostAction CaseItemPostAction
	// Loc is the location of the branch. It is nil when it is not known.
	Loc *Span
}

// Location returns the location of the branch.
func (i *CaseItem) Location() (Span, bool) {
	if i.Loc == nil {
		return Span{}, false
	}
	return *i.Loc, true
}

// CaseItemPostAction is what happens after the command of a case branch
// runs.
type CaseItemPostAction int

// The actions after a case branch.
const (
	// CaseItemPostActionExitCase leaves the case command (;;).
	CaseItemPostActionExitCase CaseItemPostAction = iota
	// CaseItemPostActionUnconditionallyExecuteNextCaseItem runs the command
	// of the next branch, if there is one, without a test of its patterns
	// (;&).
	CaseItemPostActionUnconditionallyExecuteNextCaseItem
	// CaseItemPostActionContinueEvaluatingCases tests the patterns of the
	// branches that remain, as if this branch did not run (;;&).
	CaseItemPostActionContinueEvaluatingCases
)

// WhileOrUntilClauseCommand is a while loop or an until loop. A condition
// controls the loop.
type WhileOrUntilClauseCommand struct {
	// Condition is the command whose result controls the loop.
	Condition CompoundList
	// Body is the command that runs on each pass.
	Body DoGroupCommand
	// Loc is the location of the loop.
	Loc Span
}

// Location returns the location of the loop.
func (c *WhileOrUntilClauseCommand) Location() (Span, bool) { return c.Loc, true }

// FunctionDefinition is the definition of a shell function.
type FunctionDefinition struct {
	// Name is the name of the function.
	Name Word
	// Body is the body of the function.
	Body FunctionBody
}

// Location returns the span from the name to the end of the body. It does
// not include a function keyword before the name.
func (d *FunctionDefinition) Location() (Span, bool) {
	start, okStart := d.Name.Location()
	end, okEnd := d.Body.Location()
	return maybeLocation(start, okStart, end, okEnd)
}

// FunctionBody is the body of a function definition.
type FunctionBody struct {
	// Command is the compound command of the body.
	Command CompoundCommand
	// Redirects holds the redirections of the body. It is nil when the body
	// has none.
	Redirects *RedirectList
}

// Location returns the span from the command to its last redirection. When
// the redirections have no known location, it returns the location of the
// command.
func (b *FunctionBody) Location() (Span, bool) {
	cmd, okCmd := b.Command.Location()
	if !okCmd {
		return Span{}, false
	}
	if b.Redirects != nil {
		if redir, ok := b.Redirects.Location(); ok {
			return spanWithin(cmd, redir), true
		}
	}
	return cmd, true
}

// BraceGroupCommand is a group of commands in braces.
type BraceGroupCommand struct {
	// List is the list of commands.
	List CompoundList
	// Loc is the location of the group.
	Loc Span
}

// Location returns the location of the group.
func (c *BraceGroupCommand) Location() (Span, bool) { return c.Loc, true }

// DoGroupCommand is the group of commands between do and done.
type DoGroupCommand struct {
	// List is the list of commands.
	List CompoundList
	// Loc is the location of the group.
	Loc Span
}

// SimpleCommand is a simple command.
type SimpleCommand struct {
	// Prefix holds the assignments and redirections before the name. It is
	// nil when the command has none.
	Prefix *CommandPrefix
	// WordOrName is the name of the command to run. It is nil when the
	// command has no name.
	WordOrName *Word
	// Suffix holds the arguments and redirections after the name. It is nil
	// when the command has none.
	Suffix *CommandSuffix
}

// Location returns the span from the first part of the command to the last.
func (c *SimpleCommand) Location() (Span, bool) {
	var start, mid, end Span
	var okStart, okMid, okEnd bool
	if c.WordOrName != nil {
		mid, okMid = c.WordOrName.Location()
	}
	if c.Prefix != nil {
		start, okStart = c.Prefix.Location()
	}
	if c.Suffix != nil {
		end, okEnd = c.Suffix.Location()
	}
	switch {
	case okStart && okEnd:
		return spanWithin(start, end), true
	case okStart && okMid:
		return spanWithin(start, mid), true
	case okStart:
		return start, true
	case okMid && okEnd:
		return spanWithin(mid, end), true
	case okMid:
		return mid, true
	}
	return Span{}, false
}

// CommandPrefix holds the items before the name of a simple command.
type CommandPrefix struct {
	// Items holds the items, in order.
	Items []CommandPrefixOrSuffixItem
}

// Location returns the span from the first item to the last.
func (p *CommandPrefix) Location() (Span, bool) { return itemsLocation(p.Items) }

// CommandSuffix holds the items after the name of a simple command: words,
// assignments and redirections.
type CommandSuffix struct {
	// Items holds the items, in order.
	Items []CommandPrefixOrSuffixItem
}

// Location returns the span from the first item to the last.
func (s *CommandSuffix) Location() (Span, bool) { return itemsLocation(s.Items) }

// itemsLocation returns the span from the first item to the last.
func itemsLocation(items []CommandPrefixOrSuffixItem) (Span, bool) {
	if len(items) == 0 {
		return Span{}, false
	}
	start, okStart := items[0].Location()
	end, okEnd := items[len(items)-1].Location()
	return maybeLocation(start, okStart, end, okEnd)
}

// ProcessSubstitutionKind is the direction of a process substitution.
type ProcessSubstitutionKind int

// The kinds of process substitution.
const (
	// ProcessSubstitutionKindRead reads from the process (<).
	ProcessSubstitutionKindRead ProcessSubstitutionKind = iota
	// ProcessSubstitutionKindWrite writes to the process (>).
	ProcessSubstitutionKindWrite
)

// CommandPrefixOrSuffixItem is one item before or after the name of a simple
// command.
type CommandPrefixOrSuffixItem interface {
	Node
	commandPrefixOrSuffixItem()
	format(b *strings.Builder)
}

// CommandPrefixOrSuffixItemIoRedirect is a redirection.
type CommandPrefixOrSuffixItemIoRedirect struct {
	// Redirect is the redirection.
	Redirect IoRedirect
}

// CommandPrefixOrSuffixItemWord is a word.
type CommandPrefixOrSuffixItemWord struct {
	// Word is the word.
	Word Word
}

// CommandPrefixOrSuffixItemAssignmentWord is an assignment, such as x=1.
type CommandPrefixOrSuffixItemAssignmentWord struct {
	// Assignment is the parsed assignment.
	Assignment Assignment
	// Word is the text of the assignment.
	Word Word
}

// CommandPrefixOrSuffixItemProcessSubstitution is a process substitution,
// such as <(ls).
type CommandPrefixOrSuffixItemProcessSubstitution struct {
	// Kind is the direction of the substitution.
	Kind ProcessSubstitutionKind
	// Command is the command that runs in the subshell.
	Command SubshellCommand
}

func (*CommandPrefixOrSuffixItemIoRedirect) commandPrefixOrSuffixItem()          {}
func (*CommandPrefixOrSuffixItemWord) commandPrefixOrSuffixItem()                {}
func (*CommandPrefixOrSuffixItemAssignmentWord) commandPrefixOrSuffixItem()      {}
func (*CommandPrefixOrSuffixItemProcessSubstitution) commandPrefixOrSuffixItem() {}

// Location returns the location of the redirection.
func (i *CommandPrefixOrSuffixItemIoRedirect) Location() (Span, bool) {
	return i.Redirect.Location()
}

// Location returns the location of the word.
func (i *CommandPrefixOrSuffixItemWord) Location() (Span, bool) { return i.Word.Location() }

// Location returns the location of the assignment.
func (i *CommandPrefixOrSuffixItemAssignmentWord) Location() (Span, bool) {
	return i.Assignment.Location()
}

// Location returns the location of the subshell. It does not include the
// kind.
func (i *CommandPrefixOrSuffixItemProcessSubstitution) Location() (Span, bool) {
	return i.Command.Location()
}

// Assignment is the assignment of a value to a variable.
type Assignment struct {
	// Name is the target of the assignment.
	Name AssignmentName
	// Value is the value to assign.
	Value AssignmentValue
	// Append tells whether the value is added to the value that the variable
	// holds (+=).
	Append bool
	// Loc is the location of the assignment.
	Loc Span
}

// Location returns the location of the assignment.
func (a *Assignment) Location() (Span, bool) { return a.Loc, true }

// AssignmentName is the target of an assignment.
type AssignmentName interface {
	// BaseName returns the name of the variable, without an index.
	BaseName() string
	String() string
	assignmentName()
	format(b *strings.Builder)
}

// AssignmentNameVariableName is the name of a variable.
type AssignmentNameVariableName struct {
	// Name is the name of the variable.
	Name string
}

// AssignmentNameArrayElementName is an element of an array.
type AssignmentNameArrayElementName struct {
	// Name is the name of the array.
	Name string
	// Index is the text of the index.
	Index string
}

func (*AssignmentNameVariableName) assignmentName()     {}
func (*AssignmentNameArrayElementName) assignmentName() {}

// BaseName returns the name of the variable.
func (n *AssignmentNameVariableName) BaseName() string { return n.Name }

// BaseName returns the name of the array.
func (n *AssignmentNameArrayElementName) BaseName() string { return n.Name }

// AssignmentValue is the value of an assignment.
type AssignmentValue interface {
	Node
	assignmentValue()
	format(b *strings.Builder)
}

// AssignmentValueScalar is a value of one word.
type AssignmentValueScalar struct {
	// Word is the value.
	Word Word
}

// AssignmentValueArray is an array of values, such as (a [2]=b).
type AssignmentValueArray struct {
	// Elements holds the elements, in order.
	Elements []AssignmentArrayElement
}

// AssignmentArrayElement is one element of an AssignmentValueArray. It is
// the Go form of the tuple (Option<Word>, Word) of brush-parser, with the
// field Append, which brush does not have (W29).
type AssignmentArrayElement struct {
	// Key is the index of the element, as in [2]=b. It is nil when the
	// element has no index.
	Key *Word
	// Value is the value of the element.
	Value Word
	// Append tells whether the value adds to the element, as in [2]+=b.
	// brush-parser reads [2]+=b as a value with no index. bash adds b to
	// the element 2, and the port follows bash.
	Append bool
}

func (*AssignmentValueScalar) assignmentValue() {}
func (*AssignmentValueArray) assignmentValue()  {}

// Location returns the location of the word.
func (v *AssignmentValueScalar) Location() (Span, bool) { return v.Word.Location() }

// Location returns the span from the value of the first element to the
// value of the last. It does not include the parentheses.
func (v *AssignmentValueArray) Location() (Span, bool) {
	if len(v.Elements) == 0 {
		return Span{}, false
	}
	start, okStart := v.Elements[0].Value.Location()
	end, okEnd := v.Elements[len(v.Elements)-1].Value.Location()
	return maybeLocation(start, okStart, end, okEnd)
}

// RedirectList is a list of redirections for a command.
type RedirectList struct {
	// Items holds the redirections, in order.
	Items []IoRedirect
}

// Location returns the span from the first redirection to the last.
func (l *RedirectList) Location() (Span, bool) {
	if len(l.Items) == 0 {
		return Span{}, false
	}
	start, okStart := l.Items[0].Location()
	end, okEnd := l.Items[len(l.Items)-1].Location()
	return maybeLocation(start, okStart, end, okEnd)
}

// IoFd is the number of a file descriptor.
type IoFd = int32

// IoRedirect is a redirection.
type IoRedirect interface {
	Node
	ioRedirect()
	format(b *strings.Builder)
}

// IoRedirectFile is a redirection to or from a file.
type IoRedirectFile struct {
	// Fd is the file descriptor to redirect. It is nil when the redirection
	// names none.
	Fd *IoFd
	// FdVar is the name in braces before the operator, such as the fd of
	// {fd}>file, or "". The shell gives the redirection a new descriptor
	// of 10 or more, and sets the variable to its number. Fd is then nil.
	// brush has no such field.
	FdVar string
	// Kind is the kind of the redirection.
	Kind IoFileRedirectKind
	// Target is the target of the redirection.
	Target IoFileRedirectTarget
}

// IoRedirectHereDocument is a redirection from a here-document.
type IoRedirectHereDocument struct {
	// Fd is the file descriptor to redirect. It is nil when the redirection
	// names none.
	Fd *IoFd
	// FdVar is the name in braces before the operator, such as the fd of
	// {fd}>file, or "". The shell gives the redirection a new descriptor
	// of 10 or more, and sets the variable to its number. Fd is then nil.
	// brush has no such field.
	FdVar string
	// Doc is the here-document.
	Doc IoHereDocument
}

// IoRedirectHereString is a redirection from a here-string.
type IoRedirectHereString struct {
	// Fd is the file descriptor to redirect. It is nil when the redirection
	// names none.
	Fd *IoFd
	// FdVar is the name in braces before the operator, such as the fd of
	// {fd}>file, or "". The shell gives the redirection a new descriptor
	// of 10 or more, and sets the variable to its number. Fd is then nil.
	// brush has no such field.
	FdVar string
	// Word is the here-string.
	Word Word
}

// IoRedirectOutputAndError redirects both the standard output and the
// standard error (&> and &>>).
type IoRedirectOutputAndError struct {
	// Target is the file to redirect to.
	Target Word
	// Append tells whether the output is added to the end of the file.
	Append bool
}

func (*IoRedirectFile) ioRedirect()           {}
func (*IoRedirectHereDocument) ioRedirect()   {}
func (*IoRedirectHereString) ioRedirect()     {}
func (*IoRedirectOutputAndError) ioRedirect() {}

// Location returns false, because brush-parser does not track the location
// of a redirection.
func (*IoRedirectFile) Location() (Span, bool) { return Span{}, false }

// Location returns false, because brush-parser does not track the location
// of a redirection.
func (*IoRedirectHereDocument) Location() (Span, bool) { return Span{}, false }

// Location returns false, because brush-parser does not track the location
// of a redirection.
func (*IoRedirectHereString) Location() (Span, bool) { return Span{}, false }

// Location returns false, because brush-parser does not track the location
// of a redirection.
func (*IoRedirectOutputAndError) Location() (Span, bool) { return Span{}, false }

// IoFileRedirectKind is the kind of a redirection to or from a file.
type IoFileRedirectKind int

// The kinds of file redirection.
const (
	// IoFileRedirectKindRead reads (<).
	IoFileRedirectKindRead IoFileRedirectKind = iota
	// IoFileRedirectKindWrite writes (>).
	IoFileRedirectKindWrite
	// IoFileRedirectKindAppend appends (>>).
	IoFileRedirectKindAppend
	// IoFileRedirectKindReadAndWrite reads and writes (<>).
	IoFileRedirectKindReadAndWrite
	// IoFileRedirectKindClobber writes over a file even when noclobber is set
	// (>|).
	IoFileRedirectKindClobber
	// IoFileRedirectKindDuplicateInput duplicates an input (<&).
	IoFileRedirectKindDuplicateInput
	// IoFileRedirectKindDuplicateOutput duplicates an output (>&).
	IoFileRedirectKindDuplicateOutput
)

// IoFileRedirectTarget is the target of a redirection to or from a file.
type IoFileRedirectTarget interface {
	String() string
	ioFileRedirectTarget()
	format(b *strings.Builder)
}

// IoFileRedirectTargetFilename is the path of a file.
type IoFileRedirectTargetFilename struct {
	// Word is the path.
	Word Word
}

// IoFileRedirectTargetFd is the number of a file descriptor.
type IoFileRedirectTargetFd struct {
	// Fd is the file descriptor.
	Fd IoFd
}

// IoFileRedirectTargetProcessSubstitution is a process substitution. The
// target is the result of a command that runs in a subshell.
type IoFileRedirectTargetProcessSubstitution struct {
	// Kind is the direction of the substitution.
	Kind ProcessSubstitutionKind
	// Command is the command that runs in the subshell.
	Command SubshellCommand
}

// IoFileRedirectTargetDuplicate is the word of a duplication, as in >&2.
// After expansion, it can be a file name, a file descriptor, or a file
// descriptor and a "-" that asks to close it.
type IoFileRedirectTargetDuplicate struct {
	// Word is the word to duplicate.
	Word Word
}

func (*IoFileRedirectTargetFilename) ioFileRedirectTarget()            {}
func (*IoFileRedirectTargetFd) ioFileRedirectTarget()                  {}
func (*IoFileRedirectTargetProcessSubstitution) ioFileRedirectTarget() {}
func (*IoFileRedirectTargetDuplicate) ioFileRedirectTarget()           {}

// IoHereDocument is a here-document.
type IoHereDocument struct {
	// RemoveTabs tells whether the tabs at the start of each line are
	// removed (<<-).
	RemoveTabs bool
	// RequiresExpansion tells whether the body goes through basic expansion.
	RequiresExpansion bool
	// HereEnd is the delimiter that ends the here-document.
	HereEnd Word
	// Doc is the body of the here-document.
	Doc Word
}

// Location returns false, because brush-parser does not track the location
// of a here-document.
func (*IoHereDocument) Location() (Span, bool) { return Span{}, false }

// TestExpr is an expression of the test command. It is not an extended
// test.
type TestExpr interface {
	Node
	testExpr()
	format(b *strings.Builder)
}

// TestExprFalse is always false.
type TestExprFalse struct{}

// TestExprLiteral is a literal string.
type TestExprLiteral struct {
	// Value is the string.
	Value string
}

// TestExprAnd is the logical AND of two expressions.
type TestExprAnd struct {
	// Left is the expression on the left.
	Left TestExpr
	// Right is the expression on the right.
	Right TestExpr
}

// TestExprOr is the logical OR of two expressions.
type TestExprOr struct {
	// Left is the expression on the left.
	Left TestExpr
	// Right is the expression on the right.
	Right TestExpr
}

// TestExprNot is the logical NOT of an expression.
type TestExprNot struct {
	// Expr is the expression to negate.
	Expr TestExpr
}

// TestExprParenthesized is an expression in parentheses.
type TestExprParenthesized struct {
	// Expr is the expression in the parentheses.
	Expr TestExpr
}

// TestExprUnaryTest is a test with one operand.
type TestExprUnaryTest struct {
	// Predicate is the test.
	Predicate UnaryPredicate
	// Operand is the operand.
	Operand string
}

// TestExprBinaryTest is a test with two operands.
type TestExprBinaryTest struct {
	// Predicate is the test.
	Predicate BinaryPredicate
	// Left is the operand on the left.
	Left string
	// Right is the operand on the right.
	Right string
}

func (*TestExprFalse) testExpr()         {}
func (*TestExprLiteral) testExpr()       {}
func (*TestExprAnd) testExpr()           {}
func (*TestExprOr) testExpr()            {}
func (*TestExprNot) testExpr()           {}
func (*TestExprParenthesized) testExpr() {}
func (*TestExprUnaryTest) testExpr()     {}
func (*TestExprBinaryTest) testExpr()    {}

// Location returns false, because brush-parser does not track the location
// of a test expression.
func (*TestExprFalse) Location() (Span, bool) { return Span{}, false }

// Location returns false, because brush-parser does not track the location
// of a test expression.
func (*TestExprLiteral) Location() (Span, bool) { return Span{}, false }

// Location returns false, because brush-parser does not track the location
// of a test expression.
func (*TestExprAnd) Location() (Span, bool) { return Span{}, false }

// Location returns false, because brush-parser does not track the location
// of a test expression.
func (*TestExprOr) Location() (Span, bool) { return Span{}, false }

// Location returns false, because brush-parser does not track the location
// of a test expression.
func (*TestExprNot) Location() (Span, bool) { return Span{}, false }

// Location returns false, because brush-parser does not track the location
// of a test expression.
func (*TestExprParenthesized) Location() (Span, bool) { return Span{}, false }

// Location returns false, because brush-parser does not track the location
// of a test expression.
func (*TestExprUnaryTest) Location() (Span, bool) { return Span{}, false }

// Location returns false, because brush-parser does not track the location
// of a test expression.
func (*TestExprBinaryTest) Location() (Span, bool) { return Span{}, false }

// ExtendedTestExpr is an expression of an extended test, [[ ]].
type ExtendedTestExpr interface {
	String() string
	extendedTestExpr()
	format(b *strings.Builder)
}

// ExtendedTestExprAnd is the logical AND of two expressions.
type ExtendedTestExprAnd struct {
	// Left is the expression on the left.
	Left ExtendedTestExpr
	// Right is the expression on the right.
	Right ExtendedTestExpr
}

// ExtendedTestExprOr is the logical OR of two expressions.
type ExtendedTestExprOr struct {
	// Left is the expression on the left.
	Left ExtendedTestExpr
	// Right is the expression on the right.
	Right ExtendedTestExpr
}

// ExtendedTestExprNot is the logical NOT of an expression.
type ExtendedTestExprNot struct {
	// Expr is the expression to negate.
	Expr ExtendedTestExpr
}

// ExtendedTestExprParenthesized is an expression in parentheses.
type ExtendedTestExprParenthesized struct {
	// Expr is the expression in the parentheses.
	Expr ExtendedTestExpr
}

// ExtendedTestExprUnaryTest is a test with one operand.
type ExtendedTestExprUnaryTest struct {
	// Predicate is the test.
	Predicate UnaryPredicate
	// Operand is the operand.
	Operand Word
}

// ExtendedTestExprBinaryTest is a test with two operands.
type ExtendedTestExprBinaryTest struct {
	// Predicate is the test.
	Predicate BinaryPredicate
	// Left is the operand on the left.
	Left Word
	// Right is the operand on the right.
	Right Word
}

func (*ExtendedTestExprAnd) extendedTestExpr()           {}
func (*ExtendedTestExprOr) extendedTestExpr()            {}
func (*ExtendedTestExprNot) extendedTestExpr()           {}
func (*ExtendedTestExprParenthesized) extendedTestExpr() {}
func (*ExtendedTestExprUnaryTest) extendedTestExpr()     {}
func (*ExtendedTestExprBinaryTest) extendedTestExpr()    {}

// ExtendedTestExprCommand is an extended test command, [[ ]].
type ExtendedTestExprCommand struct {
	// Expr is the expression of the test.
	Expr ExtendedTestExpr
	// Loc is the location of the command.
	Loc Span
}

// Location returns the location of the command.
func (c *ExtendedTestExprCommand) Location() (Span, bool) { return c.Loc, true }

// UnaryPredicate is a test with one operand, in a test or an extended test.
type UnaryPredicate int

// The tests with one operand.
const (
	// UnaryPredicateFileExists tests that the operand is the path of a file
	// that exists (-e).
	UnaryPredicateFileExists UnaryPredicate = iota
	// UnaryPredicateFileExistsAndIsBlockSpecialFile tests that the operand is
	// the path of a block device (-b).
	UnaryPredicateFileExistsAndIsBlockSpecialFile
	// UnaryPredicateFileExistsAndIsCharSpecialFile tests that the operand is
	// the path of a character device (-c).
	UnaryPredicateFileExistsAndIsCharSpecialFile
	// UnaryPredicateFileExistsAndIsDir tests that the operand is the path of
	// a directory (-d).
	UnaryPredicateFileExistsAndIsDir
	// UnaryPredicateFileExistsAndIsRegularFile tests that the operand is the
	// path of a regular file (-f).
	UnaryPredicateFileExistsAndIsRegularFile
	// UnaryPredicateFileExistsAndIsSetgid tests that the operand is the path
	// of a file with the setgid bit set (-g).
	UnaryPredicateFileExistsAndIsSetgid
	// UnaryPredicateFileExistsAndIsSymlink tests that the operand is the path
	// of a symbolic link (-h).
	UnaryPredicateFileExistsAndIsSymlink
	// UnaryPredicateFileExistsAndHasStickyBit tests that the operand is the
	// path of a file with the sticky bit set (-k).
	UnaryPredicateFileExistsAndHasStickyBit
	// UnaryPredicateFileExistsAndIsFifo tests that the operand is the path of
	// a FIFO (-p).
	UnaryPredicateFileExistsAndIsFifo
	// UnaryPredicateFileExistsAndIsReadable tests that the operand is the
	// path of a file that can be read (-r).
	UnaryPredicateFileExistsAndIsReadable
	// UnaryPredicateFileExistsAndIsNotZeroLength tests that the operand is
	// the path of a file that is not empty (-s).
	UnaryPredicateFileExistsAndIsNotZeroLength
	// UnaryPredicateFdIsOpenTerminal tests that the operand is a file
	// descriptor that is open on a terminal (-t).
	UnaryPredicateFdIsOpenTerminal
	// UnaryPredicateFileExistsAndIsSetuid tests that the operand is the path
	// of a file with the setuid bit set (-u).
	UnaryPredicateFileExistsAndIsSetuid
	// UnaryPredicateFileExistsAndIsWritable tests that the operand is the
	// path of a file that can be written (-w).
	UnaryPredicateFileExistsAndIsWritable
	// UnaryPredicateFileExistsAndIsExecutable tests that the operand is the
	// path of a file that can be run (-x).
	UnaryPredicateFileExistsAndIsExecutable
	// UnaryPredicateFileExistsAndOwnedByEffectiveGroupID tests that the
	// operand is the path of a file that the effective group ID owns (-G).
	UnaryPredicateFileExistsAndOwnedByEffectiveGroupID
	// UnaryPredicateFileExistsAndModifiedSinceLastRead tests that the operand
	// is the path of a file that changed after it was last read (-N).
	UnaryPredicateFileExistsAndModifiedSinceLastRead
	// UnaryPredicateFileExistsAndOwnedByEffectiveUserID tests that the
	// operand is the path of a file that the effective user ID owns (-O).
	UnaryPredicateFileExistsAndOwnedByEffectiveUserID
	// UnaryPredicateFileExistsAndIsSocket tests that the operand is the path
	// of a socket (-S).
	UnaryPredicateFileExistsAndIsSocket
	// UnaryPredicateShellOptionEnabled tests that the operand is an option of
	// set -o that is on (-o).
	UnaryPredicateShellOptionEnabled
	// UnaryPredicateShellVariableIsSetAndAssigned tests that the operand
	// names a shell variable that is set and has a value (-v).
	UnaryPredicateShellVariableIsSetAndAssigned
	// UnaryPredicateShellVariableIsSetAndNameRef tests that the operand names
	// a shell variable that is set and is a name reference (-R).
	UnaryPredicateShellVariableIsSetAndNameRef
	// UnaryPredicateStringHasZeroLength tests that the operand is an empty
	// string (-z).
	UnaryPredicateStringHasZeroLength
	// UnaryPredicateStringHasNonZeroLength tests that the operand is a string
	// that is not empty (-n).
	UnaryPredicateStringHasNonZeroLength
)

// BinaryPredicate is a test with two operands, in a test or an extended
// test.
type BinaryPredicate int

// The tests with two operands.
const (
	// BinaryPredicateFilesReferToSameDeviceAndInodeNumbers tests that two
	// files have the same device and inode numbers (-ef).
	BinaryPredicateFilesReferToSameDeviceAndInodeNumbers BinaryPredicate = iota
	// BinaryPredicateLeftFileIsNewerOrExistsWhenRightDoesNot tests that the
	// left file is newer than the right file, or exists when the right file
	// does not (-nt).
	BinaryPredicateLeftFileIsNewerOrExistsWhenRightDoesNot
	// BinaryPredicateLeftFileIsOlderOrDoesNotExistWhenRightDoes tests that
	// the left file is older than the right file, or does not exist when the
	// right file does (-ot).
	BinaryPredicateLeftFileIsOlderOrDoesNotExistWhenRightDoes
	// BinaryPredicateStringExactlyMatchesPattern tests that a string matches
	// a pattern (==).
	BinaryPredicateStringExactlyMatchesPattern
	// BinaryPredicateStringDoesNotExactlyMatchPattern tests that a string
	// does not match a pattern (!=).
	BinaryPredicateStringDoesNotExactlyMatchPattern
	// BinaryPredicateStringMatchesRegex tests that a string matches a regular
	// expression (=~).
	BinaryPredicateStringMatchesRegex
	// BinaryPredicateStringExactlyMatchesString tests that two strings are
	// the same (==).
	BinaryPredicateStringExactlyMatchesString
	// BinaryPredicateStringDoesNotExactlyMatchString tests that two strings
	// differ (!=).
	BinaryPredicateStringDoesNotExactlyMatchString
	// BinaryPredicateStringContainsSubstring tests that a string contains
	// another string (=~).
	BinaryPredicateStringContainsSubstring
	// BinaryPredicateLeftSortsBeforeRight tests that the left value sorts
	// before the right value (<).
	BinaryPredicateLeftSortsBeforeRight
	// BinaryPredicateLeftSortsAfterRight tests that the left value sorts
	// after the right value (>).
	BinaryPredicateLeftSortsAfterRight
	// BinaryPredicateArithmeticEqualTo tests that two numbers are equal
	// (-eq).
	BinaryPredicateArithmeticEqualTo
	// BinaryPredicateArithmeticNotEqualTo tests that two numbers are not
	// equal (-ne).
	BinaryPredicateArithmeticNotEqualTo
	// BinaryPredicateArithmeticLessThan tests that the left number is less
	// than the right number (-lt).
	BinaryPredicateArithmeticLessThan
	// BinaryPredicateArithmeticLessThanOrEqualTo tests that the left number
	// is less than or equal to the right number (-le).
	BinaryPredicateArithmeticLessThanOrEqualTo
	// BinaryPredicateArithmeticGreaterThan tests that the left number is
	// greater than the right number (-gt).
	BinaryPredicateArithmeticGreaterThan
	// BinaryPredicateArithmeticGreaterThanOrEqualTo tests that the left
	// number is greater than or equal to the right number (-ge).
	BinaryPredicateArithmeticGreaterThanOrEqualTo
)

// Word is a shell word.
type Word struct {
	// Value is the text of the word, as it is in the script.
	Value string
	// Loc is the location of the word. It is nil when it is not known.
	Loc *Span
}

// NewWord returns a word with the text s and no location.
func NewWord(s string) Word {
	return Word{Value: s}
}

// NewWordWithLocation returns a word with the text s and the location loc.
func NewWordWithLocation(s string, loc Span) Word {
	return Word{Value: s, Loc: &loc}
}

// Location returns the location of the word.
func (w *Word) Location() (Span, bool) {
	if w.Loc == nil {
		return Span{}, false
	}
	return *w.Loc, true
}

// Flatten returns the text of the word.
func (w *Word) Flatten() string {
	return w.Value
}

// UnexpandedArithmeticExpr is the text of an arithmetic expression. It is
// not parsed.
type UnexpandedArithmeticExpr struct {
	// Value is the text of the expression.
	Value string
}

// ArithmeticExpr is an arithmetic expression.
type ArithmeticExpr interface {
	Node
	arithmeticExpr()
	format(b *strings.Builder)
}

// ArithmeticExprLiteral is an integer.
type ArithmeticExprLiteral struct {
	// Value is the integer.
	Value int64
}

// ArithmeticExprReference is the value of a variable or of an element of an
// array.
type ArithmeticExprReference struct {
	// Target is the variable or the element.
	Target ArithmeticTarget
}

// ArithmeticExprUnaryOp is an operation on one expression.
type ArithmeticExprUnaryOp struct {
	// Op is the operator.
	Op UnaryOperator
	// Operand is the expression to operate on.
	Operand ArithmeticExpr
}

// ArithmeticExprBinaryOp is an operation on two expressions.
type ArithmeticExprBinaryOp struct {
	// Op is the operator.
	Op BinaryOperator
	// Left is the expression on the left.
	Left ArithmeticExpr
	// Right is the expression on the right.
	Right ArithmeticExpr
}

// ArithmeticExprConditional is a conditional expression, c ? a : b.
type ArithmeticExprConditional struct {
	// Condition is the expression to test.
	Condition ArithmeticExpr
	// Then is the result when the condition is true.
	Then ArithmeticExpr
	// Else is the result when the condition is false.
	Else ArithmeticExpr
}

// ArithmeticExprAssignment is an assignment, x = e.
type ArithmeticExprAssignment struct {
	// Target is the variable or the element to assign.
	Target ArithmeticTarget
	// Value is the expression to assign.
	Value ArithmeticExpr
}

// ArithmeticExprBinaryAssignment is an assignment with an operator, such as
// x += e.
type ArithmeticExprBinaryAssignment struct {
	// Op is the operator.
	Op BinaryOperator
	// Target is the variable or the element to assign.
	Target ArithmeticTarget
	// Operand is the expression on the right.
	Operand ArithmeticExpr
}

// ArithmeticExprUnaryAssignment is an increment or a decrement, such as x++.
type ArithmeticExprUnaryAssignment struct {
	// Op is the operator.
	Op UnaryAssignmentOperator
	// Target is the variable or the element to change.
	Target ArithmeticTarget
}

func (*ArithmeticExprLiteral) arithmeticExpr()          {}
func (*ArithmeticExprReference) arithmeticExpr()        {}
func (*ArithmeticExprUnaryOp) arithmeticExpr()          {}
func (*ArithmeticExprBinaryOp) arithmeticExpr()         {}
func (*ArithmeticExprConditional) arithmeticExpr()      {}
func (*ArithmeticExprAssignment) arithmeticExpr()       {}
func (*ArithmeticExprBinaryAssignment) arithmeticExpr() {}
func (*ArithmeticExprUnaryAssignment) arithmeticExpr()  {}

// Location returns false, because brush-parser does not track the location
// of an arithmetic expression.
func (*ArithmeticExprLiteral) Location() (Span, bool) { return Span{}, false }

// Location returns false, because brush-parser does not track the location
// of an arithmetic expression.
func (*ArithmeticExprReference) Location() (Span, bool) { return Span{}, false }

// Location returns false, because brush-parser does not track the location
// of an arithmetic expression.
func (*ArithmeticExprUnaryOp) Location() (Span, bool) { return Span{}, false }

// Location returns false, because brush-parser does not track the location
// of an arithmetic expression.
func (*ArithmeticExprBinaryOp) Location() (Span, bool) { return Span{}, false }

// Location returns false, because brush-parser does not track the location
// of an arithmetic expression.
func (*ArithmeticExprConditional) Location() (Span, bool) { return Span{}, false }

// Location returns false, because brush-parser does not track the location
// of an arithmetic expression.
func (*ArithmeticExprAssignment) Location() (Span, bool) { return Span{}, false }

// Location returns false, because brush-parser does not track the location
// of an arithmetic expression.
func (*ArithmeticExprBinaryAssignment) Location() (Span, bool) { return Span{}, false }

// Location returns false, because brush-parser does not track the location
// of an arithmetic expression.
func (*ArithmeticExprUnaryAssignment) Location() (Span, bool) { return Span{}, false }

// BinaryOperator is an arithmetic operator with two operands.
type BinaryOperator int

// The arithmetic operators with two operands.
const (
	// BinaryOperatorPower raises to a power (x ** y).
	BinaryOperatorPower BinaryOperator = iota
	// BinaryOperatorMultiply multiplies (x * y).
	BinaryOperatorMultiply
	// BinaryOperatorDivide divides (x / y).
	BinaryOperatorDivide
	// BinaryOperatorModulo gives the remainder of a division (x % y).
	BinaryOperatorModulo
	// BinaryOperatorComma evaluates both operands and gives the right one
	// (x, y).
	BinaryOperatorComma
	// BinaryOperatorAdd adds (x + y).
	BinaryOperatorAdd
	// BinaryOperatorSubtract subtracts (x - y).
	BinaryOperatorSubtract
	// BinaryOperatorShiftLeft shifts the bits to the left (x << y).
	BinaryOperatorShiftLeft
	// BinaryOperatorShiftRight shifts the bits to the right (x >> y).
	BinaryOperatorShiftRight
	// BinaryOperatorLessThan compares with less than (x < y).
	BinaryOperatorLessThan
	// BinaryOperatorLessThanOrEqualTo compares with less than or equal to
	// (x <= y).
	BinaryOperatorLessThanOrEqualTo
	// BinaryOperatorGreaterThan compares with greater than (x > y).
	BinaryOperatorGreaterThan
	// BinaryOperatorGreaterThanOrEqualTo compares with greater than or equal
	// to (x >= y).
	BinaryOperatorGreaterThanOrEqualTo
	// BinaryOperatorEquals compares for equality (x == y).
	BinaryOperatorEquals
	// BinaryOperatorNotEquals compares for inequality (x != y).
	BinaryOperatorNotEquals
	// BinaryOperatorBitwiseAnd is the bitwise AND (x & y).
	BinaryOperatorBitwiseAnd
	// BinaryOperatorBitwiseXor is the bitwise exclusive OR (x ^ y).
	BinaryOperatorBitwiseXor
	// BinaryOperatorBitwiseOr is the bitwise OR (x | y).
	BinaryOperatorBitwiseOr
	// BinaryOperatorLogicalAnd is the logical AND (x && y).
	BinaryOperatorLogicalAnd
	// BinaryOperatorLogicalOr is the logical OR (x || y).
	BinaryOperatorLogicalOr
)

// UnaryOperator is an arithmetic operator with one operand.
type UnaryOperator int

// The arithmetic operators with one operand.
const (
	// UnaryOperatorUnaryPlus is the unary plus (+x).
	UnaryOperatorUnaryPlus UnaryOperator = iota
	// UnaryOperatorUnaryMinus is the unary minus (-x).
	UnaryOperatorUnaryMinus
	// UnaryOperatorBitwiseNot is the bitwise NOT (~x).
	UnaryOperatorBitwiseNot
	// UnaryOperatorLogicalNot is the logical NOT (!x).
	UnaryOperatorLogicalNot
)

// UnaryAssignmentOperator is an arithmetic operator that increments or
// decrements a variable.
type UnaryAssignmentOperator int

// The increment and decrement operators.
const (
	// UnaryAssignmentOperatorPrefixIncrement increments before the value is
	// used (++x).
	UnaryAssignmentOperatorPrefixIncrement UnaryAssignmentOperator = iota
	// UnaryAssignmentOperatorPrefixDecrement decrements before the value is
	// used (--x).
	UnaryAssignmentOperatorPrefixDecrement
	// UnaryAssignmentOperatorPostfixIncrement increments after the value is
	// used (x++).
	UnaryAssignmentOperatorPostfixIncrement
	// UnaryAssignmentOperatorPostfixDecrement decrements after the value is
	// used (x--).
	UnaryAssignmentOperatorPostfixDecrement
)

// ArithmeticTarget is the target of an arithmetic assignment.
type ArithmeticTarget interface {
	Node
	arithmeticTarget()
	format(b *strings.Builder)
}

// ArithmeticTargetVariable is a variable.
type ArithmeticTargetVariable struct {
	// Name is the name of the variable.
	Name string
}

// ArithmeticTargetArrayElement is an element of an array.
type ArithmeticTargetArrayElement struct {
	// Name is the name of the array.
	Name string
	// Index is the expression of the index.
	Index ArithmeticExpr
}

func (*ArithmeticTargetVariable) arithmeticTarget()     {}
func (*ArithmeticTargetArrayElement) arithmeticTarget() {}

// Location returns false, because brush-parser does not track the location
// of an arithmetic target.
func (*ArithmeticTargetVariable) Location() (Span, bool) { return Span{}, false }

// Location returns false, because brush-parser does not track the location
// of an arithmetic target.
func (*ArithmeticTargetArrayElement) Location() (Span, bool) { return Span{}, false }

// The variants of each interface. The compiler fails here when a variant
// does not implement its interface.
var (
	_ AndOr = (*AndOrAnd)(nil)
	_ AndOr = (*AndOrOr)(nil)

	_ PipelineTimed = (*PipelineTimedTimed)(nil)
	_ PipelineTimed = (*PipelineTimedTimedWithPosixOutput)(nil)

	_ Command = (*CommandSimple)(nil)
	_ Command = (*CommandCompound)(nil)
	_ Command = (*CommandFunction)(nil)

	_ CompoundCommand = (*CompoundCommandArithmetic)(nil)
	_ CompoundCommand = (*CompoundCommandArithmeticForClause)(nil)
	_ CompoundCommand = (*CompoundCommandBraceGroup)(nil)
	_ CompoundCommand = (*CompoundCommandSubshell)(nil)
	_ CompoundCommand = (*CompoundCommandForClause)(nil)
	_ CompoundCommand = (*CompoundCommandSelectClause)(nil)
	_ CompoundCommand = (*CompoundCommandCaseClause)(nil)
	_ CompoundCommand = (*CompoundCommandIfClause)(nil)
	_ CompoundCommand = (*CompoundCommandWhileClause)(nil)
	_ CompoundCommand = (*CompoundCommandUntilClause)(nil)
	_ CompoundCommand = (*CompoundCommandCoprocess)(nil)
	_ CompoundCommand = (*CompoundCommandExtendedTest)(nil)

	_ CommandPrefixOrSuffixItem = (*CommandPrefixOrSuffixItemIoRedirect)(nil)
	_ CommandPrefixOrSuffixItem = (*CommandPrefixOrSuffixItemWord)(nil)
	_ CommandPrefixOrSuffixItem = (*CommandPrefixOrSuffixItemAssignmentWord)(nil)
	_ CommandPrefixOrSuffixItem = (*CommandPrefixOrSuffixItemProcessSubstitution)(nil)

	_ AssignmentName = (*AssignmentNameVariableName)(nil)
	_ AssignmentName = (*AssignmentNameArrayElementName)(nil)

	_ AssignmentValue = (*AssignmentValueScalar)(nil)
	_ AssignmentValue = (*AssignmentValueArray)(nil)

	_ IoRedirect = (*IoRedirectFile)(nil)
	_ IoRedirect = (*IoRedirectHereDocument)(nil)
	_ IoRedirect = (*IoRedirectHereString)(nil)
	_ IoRedirect = (*IoRedirectOutputAndError)(nil)

	_ IoFileRedirectTarget = (*IoFileRedirectTargetFilename)(nil)
	_ IoFileRedirectTarget = (*IoFileRedirectTargetFd)(nil)
	_ IoFileRedirectTarget = (*IoFileRedirectTargetProcessSubstitution)(nil)
	_ IoFileRedirectTarget = (*IoFileRedirectTargetDuplicate)(nil)

	_ TestExpr = (*TestExprFalse)(nil)
	_ TestExpr = (*TestExprLiteral)(nil)
	_ TestExpr = (*TestExprAnd)(nil)
	_ TestExpr = (*TestExprOr)(nil)
	_ TestExpr = (*TestExprNot)(nil)
	_ TestExpr = (*TestExprParenthesized)(nil)
	_ TestExpr = (*TestExprUnaryTest)(nil)
	_ TestExpr = (*TestExprBinaryTest)(nil)

	_ ExtendedTestExpr = (*ExtendedTestExprAnd)(nil)
	_ ExtendedTestExpr = (*ExtendedTestExprOr)(nil)
	_ ExtendedTestExpr = (*ExtendedTestExprNot)(nil)
	_ ExtendedTestExpr = (*ExtendedTestExprParenthesized)(nil)
	_ ExtendedTestExpr = (*ExtendedTestExprUnaryTest)(nil)
	_ ExtendedTestExpr = (*ExtendedTestExprBinaryTest)(nil)

	_ ArithmeticExpr = (*ArithmeticExprLiteral)(nil)
	_ ArithmeticExpr = (*ArithmeticExprReference)(nil)
	_ ArithmeticExpr = (*ArithmeticExprUnaryOp)(nil)
	_ ArithmeticExpr = (*ArithmeticExprBinaryOp)(nil)
	_ ArithmeticExpr = (*ArithmeticExprConditional)(nil)
	_ ArithmeticExpr = (*ArithmeticExprAssignment)(nil)
	_ ArithmeticExpr = (*ArithmeticExprBinaryAssignment)(nil)
	_ ArithmeticExpr = (*ArithmeticExprUnaryAssignment)(nil)

	_ ArithmeticTarget = (*ArithmeticTargetVariable)(nil)
	_ ArithmeticTarget = (*ArithmeticTargetArrayElement)(nil)
)

// The other types that implement Node, as their types in brush-parser do.
var (
	_ Node = (*Program)(nil)
	_ Node = (*AndOrList)(nil)
	_ Node = (*Pipeline)(nil)
	_ Node = (*ArithmeticCommand)(nil)
	_ Node = (*SubshellCommand)(nil)
	_ Node = (*ForClauseCommand)(nil)
	_ Node = (*ArithmeticForClauseCommand)(nil)
	_ Node = (*CaseClauseCommand)(nil)
	_ Node = (*CompoundList)(nil)
	_ Node = (*CompoundListItem)(nil)
	_ Node = (*IfClauseCommand)(nil)
	_ Node = (*CoprocessCommand)(nil)
	_ Node = (*CaseItem)(nil)
	_ Node = (*WhileOrUntilClauseCommand)(nil)
	_ Node = (*FunctionDefinition)(nil)
	_ Node = (*FunctionBody)(nil)
	_ Node = (*BraceGroupCommand)(nil)
	_ Node = (*SimpleCommand)(nil)
	_ Node = (*CommandPrefix)(nil)
	_ Node = (*CommandSuffix)(nil)
	_ Node = (*Assignment)(nil)
	_ Node = (*RedirectList)(nil)
	_ Node = (*IoHereDocument)(nil)
	_ Node = (*ExtendedTestExprCommand)(nil)
	_ Node = (*Word)(nil)
)
