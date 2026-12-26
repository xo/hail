/*
 * Copyright (c) 2019 Nicholas Marriott <nicholas.marriott@gmail.com>
 *
 * Permission to use, copy, modify, and distribute this software for any
 * purpose with or without fee is hereby granted, provided that the above
 * copyright notice and this permission notice appear in all copies.
 *
 * THE SOFTWARE IS PROVIDED "AS IS" AND THE AUTHOR DISCLAIMS ALL WARRANTIES
 * WITH REGARD TO THIS SOFTWARE INCLUDING ALL IMPLIED WARRANTIES OF
 * MERCHANTABILITY AND FITNESS. IN NO EVENT SHALL THE AUTHOR BE LIABLE FOR
 * ANY SPECIAL, DIRECT, INDIRECT, OR CONSEQUENTIAL DAMAGES OR ANY DAMAGES
 * WHATSOEVER RESULTING FROM LOSS OF MIND, USE, DATA OR PROFITS, WHETHER
 * IN AN ACTION OF CONTRACT, NEGLIGENCE OR OTHER TORTIOUS ACTION, ARISING
 * OUT OF OR IN CONNECTION WITH THE USE OR PERFORMANCE OF THIS SOFTWARE.
 */

// This file has the grammar of the command language, from cmd-parse.y of tmux
// (D107).

package cmdlang

import "slices"

// maxDepth is the most symbols that the parser of the reference holds at a
// time. That parser comes from bison, whose YYMAXDEPTH is 10000. The grammar
// functions count the symbols that it holds, so that a deep nesting, and a
// command with thousands of arguments, fail at the same place.
const maxDepth = 9999

// parsedArgument is an argument of a command before the command is looked up.
type parsedArgument struct {
	kind Kind
	text string
	// commands are the commands in braces. list has them when they are
	// complete already.
	commands []*parsedCommand
	list     *List
}

// parsedCommand is a command before it is looked up.
type parsedCommand struct {
	line      int
	arguments []parsedArgument
}

// scope is the state of a condition: whether its branch is active, and whether
// a branch was active before.
type scope struct {
	active, taken bool
}

// grammar parses one input. Each function for a symbol of the grammar leaves
// that symbol on the stack, whose size is depth. It returns false after an
// error.
type grammar struct {
	lexer

	peeked token
	depth  int
	scopes []scope
}

// parse returns the commands of the input. With file, the input follows the
// rules of a file.
func (p *Parser) parse(in *Input, data []byte, file bool) ([]*parsedCommand, error) {
	g := &grammar{lexer: lexer{host: p, in: in, data: data, file: file}}
	commands, ok := g.lines()
	if !ok {
		g.fail("syntax error")
		return nil, g.err
	}
	return commands, nil
}

// peek returns the next word and leaves it. The time of a peek matters,
// because reading a word moves the line and expands variables.
func (g *grammar) peek() token {
	if g.peeked == tokenNone {
		g.peeked = g.next()
	}
	return g.peeked
}

// push counts a new symbol.
func (g *grammar) push() bool {
	if g.depth++; g.depth >= maxDepth {
		g.fail("memory exhausted")
		return false
	}
	return true
}

// shift takes the next word when it is t.
func (g *grammar) shift(t token) bool {
	if g.peek() != t {
		return false
	}
	g.peeked = tokenNone
	return g.push()
}

// reduce replaces the symbols above base with one.
func (g *grammar) reduce(base int) bool {
	g.depth = base
	return g.push()
}

// enabled reports whether the innermost condition is active.
func (g *grammar) enabled() bool {
	return len(g.scopes) == 0 || g.scopes[len(g.scopes)-1].active
}

// startsStatement reports whether a statement can start with t.
func startsStatement(t token) bool {
	switch t {
	case tokenHidden, tokenIf, tokenEquals, tokenWord, tokenNewline:
		return true
	}
	return false
}

func (g *grammar) lines() ([]*parsedCommand, bool) {
	var commands []*parsedCommand
	if startsStatement(g.peek()) {
		var ok bool
		if commands, ok = g.statements(startsStatement); !ok {
			return nil, false
		}
	}
	return commands, g.peek() == tokenEOF
}

// statements parses one statement and its line feed, and then more of them
// while more reports that the next word belongs to one.
func (g *grammar) statements(more func(token) bool) ([]*parsedCommand, bool) {
	base := g.depth
	var all []*parsedCommand
	for {
		commands, ok := g.statement()
		if !ok || !g.shift(tokenNewline) || !g.reduce(base) {
			return nil, false
		}
		all = append(all, commands...)
		if !more(g.peek()) {
			return all, true
		}
	}
}

// braces parses the statements of an argument and the brace that closes it.
func (g *grammar) braces() ([]*parsedCommand, bool) {
	base := g.depth
	var all []*parsedCommand
	for {
		commands, ok := g.statement()
		if !ok {
			return nil, false
		}
		all = append(all, commands...)
		if g.peek() == tokenClose {
			return all, g.shift(tokenClose) && g.reduce(base)
		}
		if !g.shift(tokenNewline) || !g.reduce(base) {
			return nil, false
		}
	}
}

func (g *grammar) statement() ([]*parsedCommand, bool) {
	base := g.depth
	var commands []*parsedCommand
	var ok bool
	switch g.peek() {
	case tokenHidden:
		ok = g.shift(tokenHidden) && g.shift(tokenEquals) && g.assign(true) && g.reduce(base)
	case tokenIf:
		commands, ok = g.conditionStatement()
	case tokenEquals, tokenWord:
		commands, ok = g.commands()
	default:
		ok = g.push()
	}
	if !ok {
		return nil, false
	}
	if !g.enabled() {
		commands = nil
	}
	return commands, true
}

// conditionStatement parses a statement that starts with %if. A line feed
// after the format selects the form whose branches have lines of their own.
func (g *grammar) conditionStatement() ([]*parsedCommand, bool) {
	base := g.depth
	active, ok := g.open(tokenIf)
	if !ok {
		return nil, false
	}
	if g.peek() == tokenNewline {
		return g.blockCondition(base, active)
	}
	commands, ok := g.lineCondition(base, active)
	if !ok {
		return nil, false
	}
	return g.moreCommands(base, commands)
}

// open parses %if or %elif and its format, and returns whether the branch is
// active.
func (g *grammar) open(t token) (bool, bool) {
	base := g.depth
	if !g.shift(t) {
		return false, false
	}
	switch g.peek() {
	case tokenFormat, tokenWord:
	default:
		return false, false
	}
	format := g.text
	if !g.shift(g.peeked) {
		return false, false
	}
	expanded := g.host.expand(format)
	s := scope{active: expanded != "" && expanded != "0"}
	if t == tokenIf {
		s.taken = s.active
		g.scopes = append(g.scopes, s)
	} else {
		last := &g.scopes[len(g.scopes)-1]
		s.active = s.active && !last.taken
		s.taken = s.active || last.taken
		*last = s
	}
	return s.active, g.reduce(base)
}

// otherwise parses %else.
func (g *grammar) otherwise() bool {
	if !g.shift(tokenElse) {
		return false
	}
	last := &g.scopes[len(g.scopes)-1]
	*last = scope{active: !last.taken, taken: true}
	return true
}

// end parses %endif, which ends the condition that started at base.
func (g *grammar) end(base int) bool {
	if !g.shift(tokenEndif) {
		return false
	}
	g.scopes = g.scopes[:len(g.scopes)-1]
	return g.reduce(base)
}

// blockCondition parses the rest of a condition whose branches have lines of
// their own. The condition started at base.
func (g *grammar) blockCondition(base int, active bool) ([]*parsedCommand, bool) {
	inBranch := func(t token) bool {
		return t != tokenElse && t != tokenElif && t != tokenEndif
	}
	untilEnd := func(t token) bool { return t != tokenEndif }

	if !g.shift(tokenNewline) {
		return nil, false
	}
	first, ok := g.statements(inBranch)
	if !ok {
		return nil, false
	}
	var chosen []*parsedCommand
	if active {
		chosen = first
	}
	// Each %elif stays on the stack of the reference until the last one ends,
	// and all of them then become one symbol.
	elifs := g.depth
	for g.peek() == tokenElif {
		active, ok := g.open(tokenElif)
		if !ok || !g.shift(tokenNewline) {
			return nil, false
		}
		commands, ok := g.statements(startsStatement)
		if !ok {
			return nil, false
		}
		if active {
			chosen = commands
		}
	}
	if g.depth != elifs && !g.reduce(elifs) {
		return nil, false
	}
	if g.peek() == tokenElse {
		if !g.otherwise() {
			return nil, false
		}
		active := g.enabled()
		if !g.shift(tokenNewline) {
			return nil, false
		}
		commands, ok := g.statements(untilEnd)
		if !ok {
			return nil, false
		}
		if active {
			chosen = commands
		}
	}
	return chosen, g.end(base)
}

// lineCondition parses the rest of a condition on one line. The condition
// started at base.
func (g *grammar) lineCondition(base int, active bool) ([]*parsedCommand, bool) {
	first, ok := g.commands()
	if !ok {
		return nil, false
	}
	var chosen []*parsedCommand
	if active {
		chosen = first
	}
	elifs := g.depth
	for g.peek() == tokenElif {
		active, ok := g.open(tokenElif)
		if !ok {
			return nil, false
		}
		commands, ok := g.commands()
		if !ok {
			return nil, false
		}
		if active {
			chosen = commands
		}
	}
	if g.depth != elifs && !g.reduce(elifs) {
		return nil, false
	}
	if g.peek() == tokenElse {
		if !g.otherwise() {
			return nil, false
		}
		active := g.enabled()
		commands, ok := g.commands()
		if !ok {
			return nil, false
		}
		if active {
			chosen = commands
		}
	}
	return chosen, g.end(base)
}

// commands parses commands and conditions with semicolons between them.
func (g *grammar) commands() ([]*parsedCommand, bool) {
	base := g.depth
	commands, ok := g.element()
	if !ok {
		return nil, false
	}
	return g.moreCommands(base, commands)
}

// moreCommands parses the rest of a sequence that started at base with the
// given commands.
func (g *grammar) moreCommands(base int, commands []*parsedCommand) ([]*parsedCommand, bool) {
	// The commands of a condition can belong to another list.
	commands = slices.Clip(commands)
	for g.peek() == tokenSemicolon {
		if !g.shift(tokenSemicolon) {
			return nil, false
		}
		switch g.peek() {
		case tokenIf, tokenEquals, tokenWord:
			more, ok := g.element()
			if !ok {
				return nil, false
			}
			commands = append(commands, more...)
		}
		if !g.reduce(base) {
			return nil, false
		}
	}
	return commands, true
}

// element parses one command, or one condition on this line.
func (g *grammar) element() ([]*parsedCommand, bool) {
	base := g.depth
	if g.peek() == tokenIf {
		active, ok := g.open(tokenIf)
		if !ok {
			return nil, false
		}
		return g.lineCondition(base, active)
	}
	c, ok := g.command()
	if !ok {
		return nil, false
	}
	if len(c.arguments) == 0 || !g.enabled() {
		return nil, true
	}
	return []*parsedCommand{c}, true
}

// command parses a command. A command can have an assignment before it, and
// it can be only that assignment.
func (g *grammar) command() (*parsedCommand, bool) {
	base := g.depth
	if g.peek() == tokenEquals {
		if !g.shift(tokenEquals) || !g.assign(false) {
			return nil, false
		}
		if g.peek() != tokenWord {
			return &parsedCommand{line: g.in.Line}, true
		}
	} else if !g.push() {
		return nil, false
	}

	if g.peek() != tokenWord {
		return nil, false
	}
	arguments := []parsedArgument{{kind: KindString, text: g.text}}
	if !g.shift(tokenWord) {
		return nil, false
	}
	for {
		switch t := g.peek(); t {
		case tokenWord, tokenEquals:
			arguments = append(arguments, parsedArgument{kind: KindString, text: g.text})
			if !g.shift(t) {
				return nil, false
			}
		case tokenOpen:
			start := g.depth
			if !g.shift(tokenOpen) {
				return nil, false
			}
			commands, ok := g.braces()
			if !ok || !g.reduce(start) {
				return nil, false
			}
			arguments = append(arguments, parsedArgument{kind: KindCommands, commands: commands})
		default:
			return &parsedCommand{line: g.in.Line, arguments: arguments}, g.reduce(base)
		}
	}
}

// assign sets the variable of the assignment that was read last. It does so
// only when every condition around it is active.
func (g *grammar) assign(hidden bool) bool {
	if len(g.text) > maxAssignment {
		g.fail("environment variable is too long")
		return false
	}
	if g.in.Flags&ParseOnly != 0 {
		return true
	}
	for _, s := range g.scopes {
		if !s.active {
			return true
		}
	}
	g.host.setenv(g.text, hidden)
	return true
}
