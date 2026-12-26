/*
 * Copyright (c) 2007 Nicholas Marriott <nicholas.marriott@gmail.com>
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

// This file has commands and lists of them, from cmd.c of tmux (D107).

package cmdlang

import (
	"bytes"
	"errors"
	"strings"
)

// maxVector is the most arguments that UnpackVector takes.
const maxVector = 1000

// errVector is the error of a vector that is too large or not complete.
var errVector = errors.New("invalid argument vector")

// Command is one command with its arguments.
type Command struct {
	entry *Entry
	args  *Args

	file  string
	line  int
	flags ParseFlags
	// first is set on the first command of a sequence.
	first bool
}

// NewCommand looks up a command and parses its arguments. The first value is
// its name.
func NewCommand(values []Value, file string, line int, flags ParseFlags) (*Command, error) {
	if len(values) == 0 || values[0].Kind != KindString {
		return nil, errNoCommand
	}
	entry, err := Find(values[0].Text)
	if err != nil {
		return nil, err
	}
	args, err := ParseArgs(&entry.Args, values)
	if errors.Is(err, ErrUsage) {
		return nil, errors.New("usage: " + entry.Name + " " + entry.Usage)
	}
	if err != nil {
		return nil, errors.New("command " + entry.Name + ": " + err.Error())
	}
	return &Command{entry: entry, args: args, file: file, line: line, flags: flags}, nil
}

// Entry returns the entry of the command in the table.
func (c *Command) Entry() *Entry {
	return c.entry
}

// Args returns the arguments.
func (c *Command) Args() *Args {
	return c.args
}

// Source returns the file and the line of the command. The line of a command
// with an argument in braces is the last line of commands in it.
func (c *Command) Source() (file string, line int) {
	return c.file, c.line
}

// ParseFlags returns the flags that the parser had.
func (c *Command) ParseFlags() ParseFlags {
	return c.flags
}

// StartsSequence reports whether the command is the first of a sequence. An
// error in a command skips the rest of its sequence.
func (c *Command) StartsSequence() bool {
	return c.first
}

// Copy returns a copy in which argv replaces the places of a template. The
// copy has no parse flags.
func (c *Command) Copy(argv []string) *Command {
	return &Command{entry: c.entry, args: c.args.Copy(argv), file: c.file, line: c.line, first: c.first}
}

// String returns the command as the parser can read it.
func (c *Command) String() string {
	if s := c.args.String(); s != "" {
		return c.entry.Name + " " + s
	}
	return c.entry.Name
}

// PrintFlags change how a list prints.
type PrintFlags uint8

// The flags of List.Print.
const (
	// PrintEscaped puts a backslash before each semicolon between commands.
	PrintEscaped PrintFlags = 1 << iota
	// PrintOneSequence puts one semicolon between sequences and not two.
	PrintOneSequence
)

// List is a list of commands in one or more sequences. The zero value is an
// empty list.
type List struct {
	commands []*Command
}

// Commands returns the commands. The caller must not change them.
func (l *List) Commands() []*Command {
	return l.commands
}

// Append adds a command to the last sequence.
func (l *List) Append(c *Command) {
	l.commands = append(l.commands, c)
}

// AppendAll moves the commands of from to the last sequence, and leaves from
// empty.
func (l *List) AppendAll(from *List) {
	for _, c := range from.commands {
		c.first = false
	}
	l.take(from)
}

// Move moves the commands of from to a new sequence, and leaves from empty.
func (l *List) Move(from *List) {
	if len(from.commands) != 0 {
		from.commands[0].first = true
	}
	l.take(from)
}

func (l *List) take(from *List) {
	commands := from.commands
	from.commands = nil
	l.commands = append(l.commands, commands...)
}

// Copy returns a copy in which argv replaces the places of a template.
func (l *List) Copy(argv []string) *List {
	n := &List{commands: make([]*Command, len(l.commands))}
	for i, c := range l.commands {
		n.commands[i] = c.Copy(argv)
	}
	return n
}

// Print returns the list as the parser can read it. Two semicolons separate
// sequences.
func (l *List) Print(flags PrintFlags) string {
	single, double := " ; ", " ;; "
	if flags&PrintEscaped != 0 {
		single, double = ` \; `, ` \;\; `
	}
	if flags&PrintOneSequence != 0 {
		double = single
	}
	var b strings.Builder
	for i, c := range l.commands {
		switch {
		case i == 0:
		case c.first:
			b.WriteString(double)
		default:
			b.WriteString(single)
		}
		b.WriteString(c.String())
	}
	return b.String()
}

// String returns Print without flags.
func (l *List) String() string {
	return l.Print(0)
}

// AllHave reports whether every command has all the flags.
func (l *List) AllHave(flags CommandFlags) bool {
	for _, c := range l.commands {
		if c.entry.Flags&flags != flags {
			return false
		}
	}
	return true
}

// AnyHave reports whether one of the commands has one of the flags.
func (l *List) AnyHave(flags CommandFlags) bool {
	for _, c := range l.commands {
		if c.entry.Flags&flags != 0 {
			return true
		}
	}
	return false
}

// Find returns the command with a name or an alias. The start of a name is
// enough when only one command has it.
func Find(name string) (*Entry, error) {
	var found *Entry
	ambiguous := false
	for i := range table {
		e := &table[i]
		if e.Alias != "" && e.Alias == name {
			return e, nil
		}
		if !strings.HasPrefix(e.Name, name) {
			continue
		}
		ambiguous = found != nil
		found = e
		if e.Name == name {
			break
		}
	}
	if ambiguous {
		return nil, ambiguousError(name)
	}
	if found == nil {
		return nil, errors.New("unknown command: " + name)
	}
	return found, nil
}

func ambiguousError(name string) error {
	var names []string
	for i := range table {
		if strings.HasPrefix(table[i].Name, name) {
			names = append(names, table[i].Name)
		}
	}
	return errors.New("ambiguous command: " + name + ", could be: " + strings.Join(names, ", "))
}

// ReplaceTemplate puts s into a template, at each %N where N is index, and at
// the first %%. The place %% is for single quotes, so a single quote in s is
// escaped. The places %%% and %N% are for double quotes, so the characters
// that are special there are escaped. The place %N escapes nothing.
func ReplaceTemplate(template, s string, index int) string {
	var b strings.Builder
	replaced := false
	for {
		before, after, ok := strings.Cut(template, "%")
		b.WriteString(before)
		if !ok {
			return b.String()
		}
		template = after

		numbered := after != "" && after[0] >= '1' && after[0] <= '9' && int(after[0]-'0') == index
		if !numbered && (replaced || !strings.HasPrefix(after, "%")) {
			b.WriteByte('%')
			continue
		}
		template = after[1:]
		rest, double := strings.CutPrefix(template, "%")
		switch {
		case double:
			template = rest
			for i := range len(s) {
				if strings.IndexByte(`"\$;~`, s[i]) >= 0 {
					b.WriteByte('\\')
				}
				b.WriteByte(s[i])
			}
		case numbered:
			b.WriteString(s)
		default:
			b.WriteString(strings.ReplaceAll(s, "'", `'\''`))
		}
		replaced = replaced || !numbered
	}
}

// JoinVector returns the arguments as one text that the parser can read.
func JoinVector(argv []string) string {
	escaped := make([]string, len(argv))
	for i, s := range argv {
		escaped[i] = Escape(s)
	}
	return strings.Join(escaped, " ")
}

// PackVector returns the arguments with a NUL after each, for a message to
// the server. It fails when they need more than size bytes.
func PackVector(argv []string, size int) ([]byte, error) {
	var b []byte
	for _, s := range argv {
		s, _, _ = strings.Cut(s, "\x00")
		if len(s) >= size-len(b) {
			return nil, errVector
		}
		b = append(append(b, s...), 0)
	}
	return b, nil
}

// UnpackVector returns the first count arguments that PackVector packed. The
// last byte counts as a NUL.
func UnpackVector(b []byte, count int) ([]string, error) {
	if count == 0 {
		return nil, nil
	}
	if count < 0 || count > maxVector || len(b) == 0 {
		return nil, errVector
	}
	b = b[:len(b)-1]
	argv := make([]string, 0, count)
	for ended := false; len(argv) < count; {
		if ended {
			return nil, errVector
		}
		arg, after, ok := bytes.Cut(b, []byte{0})
		argv = append(argv, string(arg))
		b, ended = after, !ok
	}
	return argv, nil
}
