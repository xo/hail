package syntax

// This file ports print_cmd.c of bash 5.3. It prints a command as bash
// prints it: in declare -f and type, in the value of an exported function,
// and for --pretty-print. The String methods of ast_string.go print the text
// of brush-parser instead, and the tests of the parser compare that text
// with brush.
//
// bash prints a tree of commands that its grammar builds: each list is a
// chain of connections, and a pipeline is a chain of connections with "|".
// The printer builds the same chain from the tree of hail (printNode), and
// then ports the functions of print_cmd.c one for one, with the same state.

import (
	"strconv"
	"strings"
)

// printIndent is indentation_amount of bash: the spaces of one level.
const printIndent = 4

// FunctionText returns the text of the function name with the body, as
// named_function_string of bash returns it. When multiline is true, it is
// the text of declare -f and type, on more than one line. When it is false,
// it is the value of the variable of an exported function, and name is "".
// The options of the parser read each command substitution again, as bash
// prints the text that it read again.
func FunctionText(name string, body *FunctionBody, multiline bool, options ParserOptions) string {
	p := newPrinter(options)
	return p.namedFunction(name, body, multiline)
}

// WordText returns the text of the word as bash keeps it after it reads
// it, which bash prints for set -x where it prints a word that it has not
// expanded: the text of the script, with each $'...' in single quotes, and
// each command substitution printed again.
func WordText(word string, options ParserOptions) string {
	return newPrinter(options).word(word)
}

// SubstText returns the text of the command of a command substitution, as
// print_comsub of bash prints it after it reads the command substitution.
// bash runs that text, so the lines of the commands in it are the lines of
// that text. It returns false when the text does not parse.
func SubstText(text string, options ParserOptions) (string, bool) {
	return newPrinter(options).substText(text)
}

// CommandText returns the text of the command c, as make_command_string of
// bash returns it.
func CommandText(c Command, options ParserOptions) string {
	p := newPrinter(options)
	p.command(&printNode{cmd: c})
	return string(p.buf)
}

// ListText returns the text of the list l, as bash prints a command that it
// read, for --pretty-print. bash prints in the mode of POSIX there.
func ListText(l *CompoundList, options ParserOptions) string {
	p := newPrinter(options)
	p.posix = true
	p.command(p.listNode(l))
	return string(p.buf)
}

// printNode is a command of the tree that bash prints. A node with a
// connector joins two commands, as a connection of bash does. Any other node
// holds one command of hail.
type printNode struct {
	// connector is ";", "\n", "&", "|", "&&" or "||", or "" for a node
	// that holds a command.
	connector string
	// first and second are the commands that the connector joins. second
	// is nil after a "&" that ends a list.
	first, second *printNode
	// cmd is the command of a node without a connector.
	cmd Command
	// time, timePosix and invert are the flags of a pipeline: time, time
	// -p and !.
	time, timePosix, invert bool
}

// printer holds the state of print_cmd.c.
type printer struct {
	options ParserOptions
	// posix is posixly_correct of bash.
	posix bool

	buf                []byte
	indentation        int
	indentationAmount  int
	insideFunctionDef  int
	skipThisIndent     int
	wasHeredoc         bool
	printingConnection int
	printingComsub     int
	deferredHeredocs   []*IoRedirectHereDocument
}

// newPrinter returns a printer with the state of bash at its start.
func newPrinter(options ParserOptions) *printer {
	return &printer{options: options, posix: options.PosixMode, indentationAmount: printIndent}
}

// write adds s to the text.
func (p *printer) write(s string) { p.buf = append(p.buf, s...) }

// lastLine returns the line where the list item ends, or 0 when it is not
// known.
func lastLine(l *AndOrList) int {
	if span, ok := l.Location(); ok {
		return span.End.Line
	}
	return 0
}

// firstLine returns the line where the list item starts, or 0 when it is
// not known.
func firstLine(l *AndOrList) int {
	if span, ok := l.Location(); ok {
		return span.Start.Line
	}
	return 0
}

// listItem is an item of a list, and whether a new line comes after it.
type listItem struct {
	item    *CompoundListItem
	newline bool
}

// listNode returns the chain of connections of the list l.
func (p *printer) listNode(l *CompoundList) *printNode {
	items := make([]listItem, len(l.Items))
	for i := range l.Items {
		items[i].item = &l.Items[i]
		if i+1 < len(l.Items) {
			end, start := lastLine(&l.Items[i].AndOrList), firstLine(&l.Items[i+1].AndOrList)
			items[i].newline = end > 0 && start > end
		}
	}
	return p.chain(items)
}

// programNode returns the chain of connections of the program, with a new
// line between two complete commands.
func (p *printer) programNode(prog *Program) *printNode {
	var items []listItem
	for i := range prog.CompleteCommands {
		l := &prog.CompleteCommands[i]
		for j := range l.Items {
			newline := j == len(l.Items)-1
			if j+1 < len(l.Items) {
				end, start := lastLine(&l.Items[j].AndOrList), firstLine(&l.Items[j+1].AndOrList)
				newline = end > 0 && start > end
			}
			items = append(items, listItem{item: &l.Items[j], newline: newline})
		}
	}
	return p.chain(items)
}

// chain joins the items as the grammar of bash does: from the left, with a
// "&" bound to the command just before it (connect_async_list). A new line
// is a connector of its own only in a command substitution.
func (p *printer) chain(items []listItem) *printNode {
	var cur *printNode
	for i, it := range items {
		n := andOrNode(&it.item.AndOrList)
		switch {
		case i == 0:
			cur = n
		case items[i-1].item.Separator == SeparatorOperatorAsync:
			cur = connectAsync(cur, n)
		default:
			connector := ";"
			if p.printingComsub > 0 && items[i-1].newline {
				connector = "\n"
			}
			cur = &printNode{connector: connector, first: cur, second: n}
		}
	}
	if len(items) > 0 && items[len(items)-1].item.Separator == SeparatorOperatorAsync {
		cur = connectAsync(cur, nil)
	}
	return cur
}

// connectAsync joins c and c2 with "&". As connect_async_list of bash does,
// it binds the "&" to the last command of a chain of ";".
func connectAsync(c, c2 *printNode) *printNode {
	if c.connector != ";" || c.second == nil {
		return &printNode{connector: "&", first: c, second: c2}
	}
	t1, t := c, c.second
	for t.connector == ";" && t.second != nil {
		t1, t = t, t.second
	}
	t1.second = &printNode{connector: "&", first: t, second: c2}
	return c
}

// andOrNode returns the chain of the pipelines of l, joined from the left
// by "&&" and "||".
func andOrNode(l *AndOrList) *printNode {
	cur := pipelineNode(&l.First)
	for _, a := range l.Additional {
		switch a := a.(type) {
		case *AndOrAnd:
			cur = &printNode{connector: "&&", first: cur, second: pipelineNode(&a.Pipeline)}
		case *AndOrOr:
			cur = &printNode{connector: "||", first: cur, second: pipelineNode(&a.Pipeline)}
		}
	}
	return cur
}

// pipelineNode returns the chain of the commands of pl, joined from the
// right by "|", with the flags of the pipeline on the first node.
func pipelineNode(pl *Pipeline) *printNode {
	var cur *printNode
	for i := len(pl.Seq) - 1; i >= 0; i-- {
		n := &printNode{cmd: pl.Seq[i]}
		if cur == nil {
			cur = n
		} else {
			cur = &printNode{connector: "|", first: n, second: cur}
		}
	}
	if cur == nil {
		cur = &printNode{cmd: &CommandSimple{}}
	}
	if pl.Timed != nil {
		cur.time = true
		cur.timePosix = pl.Timed.IsPosixOutput()
	}
	cur.invert = pl.Bang
	return cur
}

// command ports make_command_string_internal.
func (p *printer) command(n *printNode) {
	if n == nil {
		return
	}
	if p.skipThisIndent > 0 {
		p.skipThisIndent--
	} else {
		p.indent(p.indentation)
	}
	if n.time {
		p.write("time ")
		if n.timePosix {
			p.write("-p ")
		}
	}
	if n.invert {
		p.write("! ")
	}
	if n.connector != "" {
		p.connection(n)
		return
	}
	switch c := n.cmd.(type) {
	case *CommandSimple:
		p.simple(&c.Command)
	case *CommandFunction:
		p.functionDef(&c.Definition)
	case *CommandCompound:
		p.compound(c.Command)
		if c.Redirects != nil && len(c.Redirects.Items) > 0 {
			p.write(" ")
			p.redirectionList(c.Redirects.Items)
		}
	}
}

// connection ports the part of make_command_string_internal that prints a
// connection.
func (p *printer) connection(n *printNode) {
	p.skipThisIndent++
	p.printingConnection++
	p.command(n.first)
	switch c := n.connector; c {
	case "&", "|":
		p.deferred(" " + c)
		if c != "&" || n.second != nil {
			p.write(" ")
			p.skipThisIndent++
		}
	case "&&", "||":
		p.deferred(" " + c + " ")
		if n.second != nil {
			p.skipThisIndent++
		}
	case ";", "\n":
		s := ";"
		if p.printingComsub > 0 {
			s = c
		}
		wasNewline := len(p.deferredHeredocs) == 0 && !p.wasHeredoc && c == "\n"
		switch {
		case len(p.deferredHeredocs) != 0 && p.insideFunctionDef > 0:
			p.deferred("")
		case len(p.deferredHeredocs) != 0:
			p.deferred(";")
		case p.wasHeredoc:
			p.wasHeredoc = false
		default:
			p.write(s)
		}
		switch {
		case p.insideFunctionDef > 0:
			p.write("\n")
		case p.printingComsub > 0 && c == "\n" && !wasNewline:
			p.write("\n")
		default:
			if c == ";" {
				p.write(" ")
			}
			if n.second != nil {
				p.skipThisIndent++
			}
		}
	}
	p.command(n.second)
	if p.printingConnection == 1 {
		p.printDeferred("")
	}
	p.printingConnection--
}

// compound prints a compound command, without its redirections.
func (p *printer) compound(cc CompoundCommand) {
	switch c := cc.(type) {
	case *CompoundCommandBraceGroup:
		p.group(&c.Command.List)
	case *CompoundCommandSubshell:
		p.write("( ")
		p.skipThisIndent++
		p.command(p.listNode(&c.Command.List))
		p.printDeferred("")
		p.write(" )")
		p.wasHeredoc = false
	case *CompoundCommandForClause:
		p.forCommand("for", &c.Command)
	case *CompoundCommandSelectClause:
		p.forCommand("select", &c.Command)
	case *CompoundCommandArithmeticForClause:
		p.arithFor(&c.Command)
	case *CompoundCommandCaseClause:
		p.caseCommand(&c.Command)
	case *CompoundCommandWhileClause:
		p.untilOrWhile("while", &c.Command)
	case *CompoundCommandUntilClause:
		p.untilOrWhile("until", &c.Command)
	case *CompoundCommandIfClause:
		p.ifCommand(&c.Command)
	case *CompoundCommandArithmetic:
		text := c.Command.Text
		if text == "" {
			text = c.Command.Expr.Value
		}
		p.write("((" + p.word(text) + "))")
	case *CompoundCommandCoprocess:
		p.write("coproc ")
		if _, simple := c.Command.Body.(*CommandSimple); !simple {
			name := "COPROC"
			if c.Command.Name != nil {
				name = c.Command.Name.Value
			}
			p.write(name + " ")
		}
		p.skipThisIndent++
		p.command(&printNode{cmd: c.Command.Body})
	case *CompoundCommandExtendedTest:
		p.write("[[ ")
		p.condNode(c.Command.Expr)
		p.write(" ]]")
	}
}

// forCommand ports print_for_command and print_select_command. A loop
// with no "in" runs over "$@", and bash prints that word.
func (p *printer) forCommand(keyword string, c *ForClauseCommand) {
	p.write(keyword + " " + c.VariableName + " in ")
	if c.Values == nil {
		p.write(`"$@"`)
	}
	for i := range c.Values {
		if i > 0 {
			p.write(" ")
		}
		p.write(p.word(c.Values[i].Value))
	}
	p.write(";")
	p.newline("do\n")
	p.body(&c.Body.List)
	p.newline("done")
}

// body prints the list of a loop, one level in, and the ";" after it.
func (p *printer) body(l *CompoundList) {
	p.indentation += p.indentationAmount
	p.command(p.listNode(l))
	p.printDeferred("")
	p.semicolon()
	p.indentation -= p.indentationAmount
}

// arithFor ports print_arith_for_command. bash keeps the three expressions
// of the header as the script wrote them, without the spaces before each
// one, and an empty expression is "1".
func (p *printer) arithFor(c *ArithmeticForClauseCommand) {
	parts := splitArithFor(c.Text)
	if parts == nil {
		parts = make([]string, 3)
		for i, e := range []*UnexpandedArithmeticExpr{c.Initializer, c.Condition, c.Updater} {
			if e != nil {
				parts[i] = e.Value
			}
		}
	}
	for i := range parts {
		parts[i] = p.word(strings.TrimLeft(parts[i], " \t\n"))
		if parts[i] == "" {
			parts[i] = "1"
		}
	}
	p.write("for ((" + parts[0] + "; " + parts[1] + "; " + parts[2] + "))")
	p.newline("do\n")
	p.body(&c.Body.List)
	p.newline("done")
}

// splitArithFor splits the text of the header of an arithmetic for loop at
// the two ";" that are not in parentheses or quotes. It returns nil when the
// text does not have three parts.
func splitArithFor(text string) []string {
	if text == "" {
		return nil
	}
	var parts []string
	depth, start := 0, 0
	var quote byte
	for i := 0; i < len(text); i++ {
		switch c := text[i]; {
		case quote != 0:
			if c == '\\' && quote == '"' {
				i++
			} else if c == quote {
				quote = 0
			}
		case c == '\\':
			i++
		case c == '\'' || c == '"' || c == '`':
			quote = c
		case c == '(':
			depth++
		case c == ')':
			depth--
		case c == ';' && depth == 0:
			parts = append(parts, text[start:i])
			start = i + 1
		}
	}
	parts = append(parts, text[start:])
	if len(parts) != 3 {
		return nil
	}
	return parts
}

// group ports print_group_command. In a function, a group is on more than
// one line.
func (p *printer) group(l *CompoundList) {
	p.write("{ ")
	if p.insideFunctionDef == 0 {
		p.skipThisIndent++
	} else {
		p.write("\n")
		p.indentation += p.indentationAmount
	}
	p.command(p.listNode(l))
	p.printDeferred("")
	if p.insideFunctionDef > 0 {
		p.write("\n")
		p.indentation -= p.indentationAmount
		p.indent(p.indentation)
	} else {
		p.semicolon()
		p.write(" ")
	}
	p.write("}")
	p.wasHeredoc = false
}

// caseCommand ports print_case_command and print_case_clauses.
func (p *printer) caseCommand(c *CaseClauseCommand) {
	p.write("case " + p.word(c.Value.Value) + " in ")
	p.indentation += p.indentationAmount
	for i := range c.Cases {
		item := &c.Cases[i]
		// In a command substitution, bash reads the text again, and a new
		// line after "in" could make it read a reserved word.
		if p.printingComsub == 0 || i > 0 {
			p.newline("")
		}
		if len(item.Patterns) > 0 && item.Patterns[0].Value == "esac" {
			p.write("(")
		}
		for j := range item.Patterns {
			if j > 0 {
				p.write(" | ")
			}
			p.write(p.word(item.Patterns[j].Value))
		}
		p.write(")\n")
		p.indentation += p.indentationAmount
		if item.Cmd != nil {
			p.command(p.listNode(item.Cmd))
		}
		p.indentation -= p.indentationAmount
		p.printDeferred("")
		p.newline(item.PostAction.String())
	}
	p.indentation -= p.indentationAmount
	p.newline("esac")
}

// untilOrWhile ports print_until_or_while.
func (p *printer) untilOrWhile(keyword string, c *WhileOrUntilClauseCommand) {
	p.write(keyword + " ")
	p.skipThisIndent++
	p.command(p.listNode(&c.Condition))
	p.printDeferred("")
	p.semicolon()
	if p.wasHeredoc {
		p.indent(p.indentation)
		p.write("do\n")
		p.wasHeredoc = false
	} else {
		p.write(" do\n")
	}
	p.indentation += p.indentationAmount
	p.command(p.listNode(&c.Body.List))
	p.printDeferred("")
	p.indentation -= p.indentationAmount
	p.semicolon()
	p.newline("done")
}

// ifCommand ports print_if_command. bash reads elif as an if in the else
// part, and prints it so.
func (p *printer) ifCommand(c *IfClauseCommand) {
	p.write("if ")
	p.skipThisIndent++
	p.command(p.listNode(&c.Condition))
	p.printDeferred("")
	p.semicolon()
	if p.wasHeredoc {
		p.indent(p.indentationAmount)
		p.write("then\n")
		p.wasHeredoc = false
	} else {
		p.write(" then\n")
	}
	p.indentation += p.indentationAmount
	p.command(p.listNode(&c.Then))
	p.printDeferred("")
	p.indentation -= p.indentationAmount
	if len(c.Elses) > 0 {
		p.semicolon()
		p.newline("else\n")
		p.indentation += p.indentationAmount
		e := &c.Elses[0]
		if e.Condition != nil {
			elif := &CompoundCommandIfClause{Command: IfClauseCommand{Condition: *e.Condition, Then: e.Body, Elses: c.Elses[1:]}}
			p.command(&printNode{cmd: &CommandCompound{Command: elif}})
		} else {
			p.command(p.listNode(&e.Body))
		}
		p.printDeferred("")
		p.indentation -= p.indentationAmount
	}
	p.semicolon()
	p.newline("fi")
}

// condNode ports print_cond_node.
func (p *printer) condNode(e ExtendedTestExpr) {
	switch e := e.(type) {
	case *ExtendedTestExprNot:
		p.write("! ")
		p.condNode(e.Expr)
	case *ExtendedTestExprParenthesized:
		p.write("( ")
		p.condNode(e.Expr)
		p.write(" )")
	case *ExtendedTestExprAnd:
		p.condNode(e.Left)
		p.write(" && ")
		p.condNode(e.Right)
	case *ExtendedTestExprOr:
		p.condNode(e.Left)
		p.write(" || ")
		p.condNode(e.Right)
	case *ExtendedTestExprUnaryTest:
		p.write(e.Predicate.String() + " " + p.word(e.Operand.Value))
	case *ExtendedTestExprBinaryTest:
		p.write(p.word(e.Left.Value) + " " + e.Predicate.String() + " " + p.word(e.Right.Value))
	}
}

// simple ports print_simple_command. bash prints the words first, and then
// the redirections, in the order of the script.
func (p *printer) simple(c *SimpleCommand) {
	var words []string
	var redirects []IoRedirect
	add := func(items []CommandPrefixOrSuffixItem) {
		for _, item := range items {
			switch item := item.(type) {
			case *CommandPrefixOrSuffixItemIoRedirect:
				redirects = append(redirects, item.Redirect)
			case *CommandPrefixOrSuffixItemWord:
				words = append(words, p.word(item.Word.Value))
			case *CommandPrefixOrSuffixItemAssignmentWord:
				words = append(words, p.assignment(item))
			case *CommandPrefixOrSuffixItemProcessSubstitution:
				words = append(words, p.processSubstitution(item.Kind, &item.Command.List))
			}
		}
	}
	if c.Prefix != nil {
		add(c.Prefix.Items)
	}
	if c.WordOrName != nil {
		words = append(words, p.word(c.WordOrName.Value))
	}
	if c.Suffix != nil {
		add(c.Suffix.Items)
	}
	p.write(strings.Join(words, " "))
	if len(redirects) > 0 {
		if len(words) > 0 {
			p.write(" ")
		}
		p.redirectionList(redirects)
	}
}

// assignment returns the text of an assignment. bash reads the elements of
// an array again, and joins them with one space.
func (p *printer) assignment(item *CommandPrefixOrSuffixItemAssignmentWord) string {
	a := &item.Assignment
	arr, ok := a.Value.(*AssignmentValueArray)
	if !ok {
		return p.word(item.Word.Value)
	}
	var b strings.Builder
	b.WriteString(a.Name.String())
	if a.Append {
		b.WriteByte('+')
	}
	b.WriteString("=(")
	for i := range arr.Elements {
		e := &arr.Elements[i]
		if i > 0 {
			b.WriteByte(' ')
		}
		if e.Key != nil {
			b.WriteString("[" + p.word(e.Key.Value) + "]")
			if e.Append {
				b.WriteByte('+')
			}
			b.WriteByte('=')
		}
		b.WriteString(p.word(e.Value.Value))
	}
	b.WriteByte(')')
	return b.String()
}

// redirectionList ports print_redirection_list. It prints the bodies of the
// here-documents after the other redirections, or after the connector when
// the command is part of a connection.
func (p *printer) redirectionList(items []IoRedirect) {
	var heredocs []*IoRedirectHereDocument
	p.wasHeredoc = false
	for i, r := range items {
		if hd, ok := r.(*IoRedirectHereDocument); ok {
			p.heredocHeader(hd)
			heredocs = append(heredocs, hd)
		} else {
			p.redirection(r)
		}
		if i+1 < len(items) {
			p.write(" ")
		}
	}
	switch {
	case len(heredocs) > 0 && p.printingConnection > 0:
		p.deferredHeredocs = heredocs
	case len(heredocs) > 0:
		p.heredocBodies(heredocs)
	}
}

// heredocDelimiter returns the delimiter of the here-document after quote
// removal, and in single quotes when the script quoted it.
func heredocDelimiter(d *IoHereDocument) string {
	delim := removeQuotes(d.HereEnd.Value)
	if !d.RequiresExpansion {
		return "'" + strings.ReplaceAll(delim, "'", `'\''`) + "'"
	}
	return delim
}

// heredocHeader ports print_heredoc_header.
func (p *printer) heredocHeader(r *IoRedirectHereDocument) {
	switch {
	case r.FdVar != "":
		p.write("{" + r.FdVar + "}")
	case r.Fd != nil && *r.Fd != 0:
		p.write(strconv.Itoa(int(*r.Fd)))
	}
	p.write("<<")
	if r.Doc.RemoveTabs {
		p.write("-")
	}
	p.write(heredocDelimiter(&r.Doc))
}

// heredocBodies ports print_heredoc_bodies.
func (p *printer) heredocBodies(heredocs []*IoRedirectHereDocument) {
	p.write("\n")
	for _, r := range heredocs {
		body := r.Doc.Doc.Value
		if r.Doc.RemoveTabs {
			lines := strings.SplitAfter(body, "\n")
			for i := range lines {
				lines[i] = strings.TrimLeft(lines[i], "\t")
			}
			body = strings.Join(lines, "")
		}
		p.write(body + removeQuotes(r.Doc.HereEnd.Value) + "\n")
	}
	p.wasHeredoc = true
}

// deferred ports print_deferred_heredocs: it prints the connector cstring,
// and then the bodies of the here-documents that wait for it. bash does not
// print a connector ";".
func (p *printer) deferred(cstring string) {
	printConnector := cstring != "" && cstring != ";"
	if printConnector {
		p.write(cstring)
	}
	if len(p.deferredHeredocs) > 0 {
		p.heredocBodies(p.deferredHeredocs)
		if printConnector {
			p.write(" ")
		}
		p.wasHeredoc = true
	}
	p.deferredHeredocs = nil
}

// printDeferred is PRINT_DEFERRED_HEREDOCS of bash: deferred, only when a
// here-document waits.
func (p *printer) printDeferred(cstring string) {
	if len(p.deferredHeredocs) > 0 {
		p.deferred(cstring)
	}
}

// fdPrefix returns the number of the file descriptor fd, or "" when fd is
// nil or the descriptor that the operator takes by default.
func fdPrefix(fd *IoFd, def IoFd) string {
	if fd == nil || *fd == def {
		return ""
	}
	return strconv.Itoa(int(*fd))
}

// fdOr returns the number of fd, or def when fd is nil.
func fdOr(fd *IoFd, def IoFd) string {
	if fd == nil {
		return strconv.Itoa(int(def))
	}
	return strconv.Itoa(int(*fd))
}

// redirection ports print_redirection.
func (p *printer) redirection(r IoRedirect) {
	switch r := r.(type) {
	case *IoRedirectFile:
		var def IoFd = 1
		switch r.Kind {
		case IoFileRedirectKindRead, IoFileRedirectKindReadAndWrite, IoFileRedirectKindDuplicateInput:
			def = 0
		}
		if r.Kind == IoFileRedirectKindDuplicateInput || r.Kind == IoFileRedirectKindDuplicateOutput {
			p.duplication(r, def)
			return
		}
		p.write(varOr(r.FdVar, fdPrefix(r.Fd, def)) + r.Kind.String() + " " + p.target(r.Target))
	case *IoRedirectHereString:
		p.write(varOr(r.FdVar, fdPrefix(r.Fd, 0)) + "<<< " + p.word(r.Word.Value))
	case *IoRedirectOutputAndError:
		if r.Append {
			p.write("&>> " + p.word(r.Target.Value))
		} else {
			p.write("&> " + p.word(r.Target.Value))
		}
	case *IoRedirectHereDocument:
		p.heredocHeader(r)
		p.write("\n")
		p.write(r.Doc.Doc.Value + removeQuotes(r.Doc.HereEnd.Value))
	}
}

// duplication prints <& or >&. bash names the file descriptor of a
// duplication of a number, of a move and of a close even when it is the one
// that the operator takes by default, and prints a close as ">&-".
func (p *printer) duplication(r *IoRedirectFile, def IoFd) {
	op := r.Kind.String()
	var w string
	switch t := r.Target.(type) {
	case *IoFileRedirectTargetFd:
		p.write(varOr(r.FdVar, fdOr(r.Fd, def)) + op + strconv.Itoa(int(t.Fd)))
		return
	case *IoFileRedirectTargetDuplicate:
		w = t.Word.Value
	default:
		w = p.target(r.Target)
	}
	switch {
	case w == "-":
		p.write(varOr(r.FdVar, fdOr(r.Fd, def)) + ">&-")
	case allDigits(w) || strings.HasSuffix(w, "-"):
		p.write(varOr(r.FdVar, fdOr(r.Fd, def)) + op + p.word(w))
	default:
		p.write(varOr(r.FdVar, fdPrefix(r.Fd, def)) + op + p.word(w))
	}
}

// varOr returns the name in braces of a redirection that assigns its new
// descriptor to the variable name, as print_redirection of bash prints
// it, or fd when name is empty.
func varOr(name, fd string) string {
	if name != "" {
		return "{" + name + "}"
	}
	return fd
}

// allDigits reports whether s is not empty and holds digits only.
func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// target returns the text of the target of a redirection.
func (p *printer) target(t IoFileRedirectTarget) string {
	switch t := t.(type) {
	case *IoFileRedirectTargetFilename:
		return p.word(t.Word.Value)
	case *IoFileRedirectTargetFd:
		return strconv.Itoa(int(t.Fd))
	case *IoFileRedirectTargetDuplicate:
		return p.word(t.Word.Value)
	case *IoFileRedirectTargetProcessSubstitution:
		return p.processSubstitution(t.Kind, &t.Command.List)
	}
	return ""
}

// functionDef ports print_function_def, for a function that another
// command holds.
func (p *printer) functionDef(d *FunctionDefinition) {
	name := d.Name.Value
	if !p.posix || !validFunctionName(name) {
		p.write("function " + name + " () \n")
	} else {
		p.write(name + " () \n")
	}
	p.indent(p.indentation)
	p.write("{ \n")
	p.insideFunctionDef++
	p.indentation += p.indentationAmount
	redirects := p.functionBody(&d.Body)
	p.printDeferred("")
	p.indentation -= p.indentationAmount
	p.insideFunctionDef--
	p.functionEnd(redirects)
}

// functionBody prints the body of a function. When the body is a group, it
// prints the commands of the group, and returns the redirections of the
// group for the end of the function.
func (p *printer) functionBody(body *FunctionBody) []IoRedirect {
	if g, ok := body.Command.(*CompoundCommandBraceGroup); ok {
		p.command(p.listNode(&g.Command.List))
		if body.Redirects != nil {
			return body.Redirects.Items
		}
		return nil
	}
	p.command(&printNode{cmd: &CommandCompound{Command: body.Command, Redirects: body.Redirects}})
	return nil
}

// functionEnd prints the "}" that ends a function, and the redirections of
// the function.
func (p *printer) functionEnd(redirects []IoRedirect) {
	if len(redirects) > 0 {
		p.newline("} ")
		p.redirectionList(redirects)
		return
	}
	p.newline("}")
	p.wasHeredoc = false
}

// namedFunction ports named_function_string.
func (p *printer) namedFunction(name string, body *FunctionBody, multiline bool) string {
	if name != "" {
		if !validFunctionName(name) {
			p.write("function ")
		}
		p.write(name + " ")
	}
	p.write("() ")
	oldIndent, oldAmount := p.indentation, p.indentationAmount
	if multiline {
		p.write("\n")
		p.indentation += p.indentationAmount
		p.insideFunctionDef++
		p.write("{ \n")
	} else {
		p.indentation, p.indentationAmount = 1, 0
		p.insideFunctionDef++
		p.write("{ ")
	}
	redirects := p.functionBody(body)
	p.printDeferred("")
	p.indentation, p.indentationAmount = oldIndent, oldAmount
	p.insideFunctionDef--
	p.functionEnd(redirects)
	result := string(p.buf)
	if !multiline && len(result) > 2 && result[2] == '\n' {
		result = result[:2] + result[3:]
	}
	return result
}

// validFunctionName ports valid_function_name of bash, as bash builds it:
// a name is valid unless it reads as an assignment.
func validFunctionName(name string) bool {
	i := strings.IndexByte(name, '=')
	if i <= 0 {
		return true
	}
	lhs := strings.TrimSuffix(name[:i], "+")
	if j := strings.IndexByte(lhs, '['); j > 0 && strings.HasSuffix(lhs, "]") {
		lhs = lhs[:j]
	}
	return !isPrintIdentifier(lhs)
}

// isPrintIdentifier reports whether s is a name of a variable.
func isPrintIdentifier(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c != '_' && (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (i == 0 || c < '0' || c > '9') {
			return false
		}
	}
	return true
}

// newline ports newline of print_cmd.c.
func (p *printer) newline(s string) {
	p.write("\n")
	p.indent(p.indentation)
	p.write(s)
}

// indent writes amount spaces.
func (p *printer) indent(amount int) {
	for range amount {
		p.buf = append(p.buf, ' ')
	}
}

// semicolon writes ";", unless the text ends with a new line or with " &".
func (p *printer) semicolon() {
	n := len(p.buf)
	if n > 0 && p.buf[n-1] == '\n' || n > 1 && p.buf[n-1] == '&' && p.buf[n-2] == ' ' {
		return
	}
	p.write(";")
}

// removeQuotes returns s without its quotes and the backslashes that quote,
// as bash removes them from the delimiter of a here-document.
func removeQuotes(s string) string {
	if !strings.ContainsAny(s, `'"\`) {
		return s
	}
	var b strings.Builder
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote == '\'':
			if c == '\'' {
				quote = 0
			} else {
				b.WriteByte(c)
			}
		case c == '\\' && i+1 < len(s) && (quote == 0 || strings.IndexByte("$`\"\\\n", s[i+1]) >= 0):
			i++
			b.WriteByte(s[i])
		case c == '"':
			if quote == '"' {
				quote = 0
			} else {
				quote = '"'
			}
		case c == '\'' && quote == 0:
			quote = '\''
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// processSubstitution returns the text of a process substitution with the
// list l, as bash reads it again.
func (p *printer) processSubstitution(kind ProcessSubstitutionKind, l *CompoundList) string {
	q := newPrinter(p.options)
	q.printingComsub++
	q.command(q.listNode(l))
	return kind.String() + "(" + parenText(string(q.buf)) + ")"
}

// parenText returns the text of a command in "$(" and ")", with a space
// before it when it starts with "(", so that it does not read as an
// arithmetic expansion.
func parenText(text string) string {
	if strings.HasPrefix(text, "(") {
		return " " + text
	}
	return text
}

// substText returns the text of the command text, as print_comsub of bash
// prints it after it reads a command substitution. It returns false when
// the text does not parse.
func (p *printer) substText(text string) (string, bool) {
	prog, err := NewParser(strings.NewReader(text), p.options).ParseProgram()
	if err != nil {
		return "", false
	}
	q := newPrinter(p.options)
	q.printingComsub++
	q.command(q.programNode(prog))
	return string(q.buf), true
}

// word returns the text of a word as bash keeps it: the text of the script,
// with each command substitution, process substitution and ${ command; }
// printed again (parse_comsub). The bodies of here-documents and the
// commands in backquotes stay as the script wrote them.
func (p *printer) word(s string) string {
	if !strings.ContainsAny(s, "$<>") {
		return s
	}
	var b strings.Builder
	inDouble := false
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == '\\':
			end := min(i+2, len(s))
			b.WriteString(s[i:end])
			i = end
			continue
		case c == '\'' && !inDouble:
			end := strings.IndexByte(s[i+1:], '\'')
			if end < 0 {
				b.WriteString(s[i:])
				return b.String()
			}
			b.WriteString(s[i : i+end+2])
			i += end + 2
			continue
		case c == '"':
			inDouble = !inDouble
		case c == '`':
			end := closingQuote(s, i+1, '`')
			b.WriteString(s[i:end])
			i = end
			continue
		case c == '$' && i+1 < len(s) && s[i+1] == '\'' && !inDouble:
			// bash replaces $'...' with its value in single quotes when it
			// reads it.
			end, closed := closingQuoteAt(s, i+2, '\'')
			if closed {
				b.WriteString("'" + strings.ReplaceAll(ANSIC(s[i+2:end-1]), "'", `'\''`) + "'")
			} else {
				b.WriteString(s[i:end])
			}
			i = end
			continue
		case c == '$' && i+1 < len(s) && (s[i+1] == '(' || s[i+1] == '{'):
			if text, n, ok := p.substAt(s[i:], inDouble); ok {
				b.WriteString(text)
				i += n
				continue
			}
		case (c == '<' || c == '>') && !inDouble && i+1 < len(s) && s[i+1] == '(':
			// A process substitution ends where a command substitution
			// with the same text ends.
			if text, n, ok := p.substAt("$"+s[i+1:], false); ok && strings.HasPrefix(text, "$(") {
				b.WriteByte(c)
				b.WriteString(text[1:])
				i += n
				continue
			}
		}
		b.WriteByte(c)
		i++
	}
	return b.String()
}

// closingQuote returns the index after the quote q that closes the text
// that starts at from in s, with a backslash that quotes the character
// after it, or len(s) when no quote closes it.
func closingQuote(s string, from int, q byte) int {
	end, _ := closingQuoteAt(s, from, q)
	return end
}

// closingQuoteAt is closingQuote, and reports whether a quote closes the
// text.
func closingQuoteAt(s string, from int, q byte) (int, bool) {
	for i := from; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case q:
			return i + 1, true
		}
	}
	return len(s), false
}

// substAt reads the substitution at the start of s, which starts with "$(" or
// "${". It returns its text as bash prints it again, and its length in s.
// It returns false for any other expansion, such as $((1)) or ${x}, which
// stays as it is.
func (p *printer) substAt(s string, inDouble bool) (string, int, bool) {
	input, shift := s, 0
	if inDouble {
		// The rest of the text closes the quotes. A quote before it opens
		// them again.
		input, shift = `"`+s, 1
	}
	pieces, err := ParseWord(input, p.options)
	if err != nil || len(pieces) == 0 {
		return "", 0, false
	}
	first := pieces[0]
	if inDouble {
		seq, ok := first.Piece.(*WordPieceDoubleQuotedSequence)
		if !ok || len(seq.Pieces) == 0 {
			return "", 0, false
		}
		first = seq.Pieces[0]
	}
	if first.StartIndex != shift {
		return "", 0, false
	}
	n := first.EndIndex - shift
	switch piece := first.Piece.(type) {
	case *WordPieceCommandSubstitution:
		text, ok := p.substText(piece.Command)
		if !ok {
			return "", 0, false
		}
		return "$(" + parenText(text) + ")", n, true
	case *WordPieceFunctionSubstitution:
		text, ok := p.substText(piece.Command)
		if !ok {
			return "", 0, false
		}
		open := " "
		if piece.Value {
			open = "|"
		}
		if text == "" {
			return "${" + open + "}", n, true
		}
		end := ";"
		switch {
		case strings.HasSuffix(strings.TrimRight(piece.Command, " \t"), "\n"):
			end = "\n"
		case strings.HasSuffix(text, "\n") || strings.HasSuffix(text, ";") || strings.HasSuffix(text, "&"):
			end = ""
		}
		return "${" + open + text + end + " }", n, true
	}
	return "", 0, false
}
