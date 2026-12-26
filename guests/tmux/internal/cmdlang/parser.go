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

// This file makes commands from what the grammar gives, and has the entry
// points of the parser, from cmd-parse.y of tmux (D107).

// Package cmdlang is the command language of tmux: its words and its grammar,
// the table of the commands, and their arguments. It runs no command.
//
// A Parser turns a text into a List of commands. The functions of the Parser
// connect the language to a server, which has the variables, the aliases and
// the formats.
package cmdlang

import (
	"errors"
	"strconv"
	"strings"
)

// ParseFlags change how a parser reads its input.
type ParseFlags uint8

// The flags of a parser.
const (
	// ParseQuiet is for the caller, which then ignores a file that is
	// missing.
	ParseQuiet ParseFlags = 1 << iota
	// ParseOnly makes no change to the variables.
	ParseOnly
	// ParseNoAlias expands no alias.
	ParseNoAlias
	// ParseVerbose gives each line of commands to Parser.Print.
	ParseVerbose
	// ParseOneSequence puts the commands of all lines into one sequence, so
	// that an error in one stops the rest.
	ParseOneSequence
)

// Input describes the input of a parser. The parser moves Line, and String
// sets ParseOneSequence.
type Input struct {
	Flags ParseFlags
	// File is the name in an error. An error names no line when it is empty.
	File string
	// Line is the number of the first line.
	Line int
}

// error returns an error at the current line.
func (in *Input) error(message string) error {
	return &Error{File: in.File, Line: in.Line, Message: message}
}

// Error is an error in a command, with its place.
type Error struct {
	File    string
	Line    int
	Message string
}

// Error returns the text that tmux prints.
func (e *Error) Error() string {
	if e.File == "" {
		return e.Message
	}
	return e.File + ":" + strconv.Itoa(e.Line) + ": " + e.Message
}

// Environ holds the global variables of a server.
type Environ interface {
	// Getenv returns the value of a variable, and whether it has one.
	Getenv(name string) (string, bool)
	// Setenv sets a variable. tmux gives a hidden one to no program.
	Setenv(name, value string, hidden bool)
}

// Parser parses commands. Its fields connect it to a server, and each of them
// can be nil. A Parser has no state of its own.
type Parser struct {
	// Environ has the variables for $NAME, ~ and NAME=value.
	Environ Environ
	// Home returns the home directory of a user. An empty name is the user
	// that runs the server, for a server without the variable HOME.
	Home func(user string) (string, bool)
	// Expand expands the format of a condition. It must run no job. Without
	// it, a format stands for itself.
	Expand func(format string) string
	// Aliases returns the items of the option command-alias, in order. Each
	// is NAME=COMMANDS.
	Aliases func() []string
	// Print gets the text of each line of commands, with ParseVerbose.
	Print func(line string)
}

func (p *Parser) getenv(name string) (string, bool) {
	if p.Environ == nil {
		return "", false
	}
	return p.Environ.Getenv(name)
}

func (p *Parser) setenv(assignment string, hidden bool) {
	if p.Environ == nil {
		return
	}
	name, value, _ := strings.Cut(assignment, "=")
	p.Environ.Setenv(name, value, hidden)
}

func (p *Parser) home(user string) (string, bool) {
	if user == "" {
		if home, _ := p.getenv("HOME"); home != "" {
			return home, true
		}
	}
	if p.Home == nil {
		return "", false
	}
	return p.Home(user)
}

func (p *Parser) expand(format string) string {
	if p.Expand == nil {
		return format
	}
	return p.Expand(format)
}

// alias returns the commands of an alias.
func (p *Parser) alias(name string) (string, bool) {
	if p.Aliases == nil {
		return "", false
	}
	for _, a := range p.Aliases() {
		if before, after, ok := strings.Cut(a, "="); ok && before == name {
			return after, true
		}
	}
	return "", false
}

// File parses the content of a file. In a nil in, all fields are zero. A File
// and a Buffer differ only for the byte 0xff and for a few uses of a
// backslash before the end of a line.
func (p *Parser) File(in *Input, data []byte) (*List, error) {
	return p.run(in, data, true)
}

// Buffer parses the bytes that a client sent.
func (p *Parser) Buffer(in *Input, data []byte) (*List, error) {
	return p.run(in, data, false)
}

// String parses a text as one sequence, so that a line feed is the same as a
// semicolon. It ends at the first NUL.
func (p *Parser) String(in *Input, s string) (*List, error) {
	if in == nil {
		in = new(Input)
	}
	in.Flags |= ParseOneSequence
	s, _, _ = strings.Cut(s, "\x00")
	return p.run(in, []byte(s), false)
}

func (p *Parser) run(in *Input, data []byte, file bool) (*List, error) {
	if in == nil {
		in = new(Input)
	}
	commands, err := p.parse(in, data, file)
	if err != nil {
		return nil, err
	}
	return p.buildAll(in, commands)
}

// Arguments parses commands that are split into arguments already. A
// semicolon at the end of an argument ends a command, unless a backslash is
// before it.
func (p *Parser) Arguments(in *Input, values []Value) (*List, error) {
	if in == nil {
		in = new(Input)
	}
	var commands []*parsedCommand
	c := &parsedCommand{line: in.Line}
	for _, v := range values {
		if v.Kind == KindCommands {
			c.arguments = append(c.arguments, parsedArgument{kind: KindCommands, list: v.List})
			continue
		}
		text, end := strings.CutSuffix(v.Text, ";")
		if before, ok := strings.CutSuffix(text, `\`); end && ok {
			text, end = before+";", false
		}
		if !end || text != "" {
			c.arguments = append(c.arguments, parsedArgument{kind: KindString, text: text})
		}
		if end {
			commands = append(commands, c)
			c = &parsedCommand{line: in.Line}
		}
	}
	if len(c.arguments) != 0 {
		commands = append(commands, c)
	}
	return p.buildAll(in, commands)
}

// buildAll looks up the commands, and starts a new sequence at each line.
func (p *Parser) buildAll(in *Input, commands []*parsedCommand) (*List, error) {
	result := new(List)
	var current *List
	finish := func() {
		if current != nil {
			p.print(in, current)
			result.Move(current)
		}
		current = new(List)
	}
	line := 0
	for i, c := range commands {
		if i == 0 || in.Flags&ParseOneSequence == 0 && c.line != line {
			finish()
		}
		line, in.Line = c.line, c.line
		list, err := p.build(in, c)
		if err != nil {
			return nil, err
		}
		current.AppendAll(list)
	}
	finish()
	return result, nil
}

func (p *Parser) print(in *Input, list *List) {
	if p.Print == nil || in.Flags&ParseVerbose == 0 {
		return
	}
	line := strconv.Itoa(in.Line) + ": " + list.String()
	if in.File != "" {
		line = in.File + ":" + line
	}
	p.Print(line)
}

// build looks up one command. An alias can give more than one.
func (p *Parser) build(in *Input, c *parsedCommand) (*List, error) {
	if in.Flags&ParseNoAlias == 0 {
		if len(c.arguments) == 0 || c.arguments[0].kind != KindString {
			return new(List), nil
		}
		if alias, ok := p.alias(c.arguments[0].text); ok {
			return p.buildAlias(in, alias, c.arguments[1:])
		}
	}

	values := make([]Value, 0, len(c.arguments))
	for _, a := range c.arguments {
		switch {
		case a.kind == KindString:
			values = append(values, StringValue(a.text))
		case a.list != nil:
			values = append(values, CommandsValue(a.list))
		default:
			list, err := p.buildAll(in, a.commands)
			if err != nil {
				return nil, err
			}
			values = append(values, CommandsValue(list))
		}
	}
	command, err := NewCommand(values, in.File, in.Line, in.Flags)
	if err != nil {
		return nil, in.error(err.Error())
	}
	list := new(List)
	list.Append(command)
	return list, nil
}

// buildAlias gives the arguments of a command to the last command of its
// alias. An alias in an alias does not expand.
func (p *Parser) buildAlias(in *Input, alias string, arguments []parsedArgument) (*List, error) {
	commands, err := p.parse(in, []byte(alias), false)
	if err != nil {
		return nil, err
	}
	if len(commands) == 0 {
		return new(List), nil
	}
	last := commands[len(commands)-1]
	last.arguments = append(last.arguments, arguments...)

	in.Flags |= ParseNoAlias
	defer func() { in.Flags &^= ParseNoAlias }()
	return p.buildAll(in, commands)
}

// errNoCommand is the error of an empty command.
var errNoCommand = errors.New("no command")
