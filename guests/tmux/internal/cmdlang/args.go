/*
 * Copyright (c) 2010 Nicholas Marriott <nicholas.marriott@gmail.com>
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

// This file has the arguments of a command, from arguments.c of tmux (D107).

package cmdlang

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Kind is the kind of an argument.
type Kind uint8

// The kinds of an argument.
const (
	KindNone Kind = iota
	KindString
	KindCommands
)

// Value is an argument, or the value of a flag.
type Value struct {
	Kind Kind
	// Text is the value of KindString.
	Text string
	// List is the value of KindCommands. Several values can share it.
	List *List
}

// StringValue returns the value of a text.
func StringValue(s string) Value {
	return Value{Kind: KindString, Text: s}
}

// CommandsValue returns the value of commands in braces.
func CommandsValue(l *List) Value {
	return Value{Kind: KindCommands, List: l}
}

// StringValues returns the values of a vector of texts.
func StringValues(argv []string) []Value {
	values := make([]Value, len(argv))
	for i, s := range argv {
		values[i] = StringValue(s)
	}
	return values
}

// String returns the text of the value. The text of commands has no braces.
func (v Value) String() string {
	if v.Kind == KindCommands {
		return v.List.String()
	}
	return v.Text
}

// expand returns a copy of the value in which argv replaces the places of a
// template.
func (v Value) expand(argv []string) Value {
	switch v.Kind {
	case KindString:
		for i, s := range argv {
			v.Text = ReplaceTemplate(v.Text, s, i+1)
		}
	case KindCommands:
		v.List = v.List.Copy(argv)
	}
	return v
}

// print returns the value as an argument of a command.
func (v Value) print() string {
	switch v.Kind {
	case KindString:
		return Escape(v.Text)
	case KindCommands:
		return "{ " + v.List.String() + " }"
	}
	return ""
}

// Accept says which kinds of argument a command takes at one place.
type Accept uint8

// The kinds that a command can take.
const (
	AcceptString Accept = iota
	AcceptCommandsOrString
	AcceptCommands
)

// ArgSpec describes the arguments of a command.
type ArgSpec struct {
	// Flags holds the flags. A colon after a flag means that it takes a
	// value, and two mean that it can do without.
	Flags string
	// Min and Max limit the number of the other arguments. -1 is no limit.
	Min, Max int
	// Accept returns what the argument at index can be, from the arguments
	// before it. A nil Accept takes only strings.
	Accept func(args *Args, index int) Accept
}

// The errors of a value that is not a number in its limits.
var (
	ErrMissing  = errors.New("missing")
	ErrEmpty    = errors.New("empty")
	ErrInvalid  = errors.New("invalid")
	ErrTooSmall = errors.New("too small")
	ErrTooLarge = errors.New("too large")

	// ErrUsage is the error of the flag -?, which asks for the usage.
	ErrUsage = errors.New("usage")
)

// flag is a flag that was given, with its values.
type flag struct {
	name   byte
	count  int
	values []Value
	// bare is set when the first use had no value although it can have one.
	bare bool
}

// Args are the arguments of a command. The zero value has none.
type Args struct {
	// flags is in the order of the names.
	flags  []flag
	values []Value
}

// ParseArgs parses the arguments of a command. The first value is the name of
// the command.
func ParseArgs(spec *ArgSpec, values []Value) (*Args, error) {
	args := new(Args)
	if len(values) == 0 {
		return args, nil
	}
	rest := values[1:]
	for len(rest) != 0 {
		var done bool
		var err error
		if rest, done, err = args.parseFlags(spec, rest); err != nil {
			return nil, err
		}
		if done {
			break
		}
	}

	for i, v := range rest {
		accept := AcceptString
		if spec.Accept != nil {
			accept = spec.Accept(args, i)
		}
		switch {
		case accept == AcceptString && v.Kind != KindString:
			return nil, fmt.Errorf(`argument %d must be "string"`, i+1)
		case accept == AcceptCommands && v.Kind != KindCommands:
			return nil, fmt.Errorf("argument %d must be { commands }", i+1)
		}
		args.values = append(args.values, v)
	}

	if spec.Min != -1 && len(args.values) < spec.Min {
		return nil, fmt.Errorf("too few arguments (need at least %d)", spec.Min)
	}
	if spec.Max != -1 && len(args.values) > spec.Max {
		return nil, fmt.Errorf("too many arguments (need at most %d)", spec.Max)
	}
	return args, nil
}

// parseFlags parses the flags in the first value. It returns the values that
// are left, and whether the flags end there.
func (a *Args) parseFlags(spec *ArgSpec, values []Value) ([]Value, bool, error) {
	if values[0].Kind != KindString {
		return values, true, nil
	}
	s, ok := strings.CutPrefix(values[0].Text, "-")
	if !ok || s == "" {
		return values, true, nil
	}
	values = values[1:]
	if s == "-" {
		return values, true, nil
	}
	for i := range len(s) {
		name := s[i]
		if name == '?' {
			return nil, false, ErrUsage
		}
		if !isAlpha(int(name)) && (name < '0' || name > '9') {
			return nil, false, errors.New("invalid flag -" + s[i:i+1])
		}
		_, after, ok := strings.Cut(spec.Flags, s[i:i+1])
		if !ok {
			return nil, false, errors.New("unknown flag -" + s[i:i+1])
		}
		if !strings.HasPrefix(after, ":") {
			a.set(name, Value{}, false)
			continue
		}
		left, err := a.parseFlagValue(name, s[i+1:], values, strings.HasPrefix(after, "::"))
		return left, false, err
	}
	return values, false, nil
}

// parseFlagValue finds the value of a flag, in the text after it or in the
// next value.
func (a *Args) parseFlagValue(name byte, s string, values []Value, optional bool) ([]Value, error) {
	if s != "" {
		a.set(name, StringValue(s), false)
		return values, nil
	}
	if len(values) == 0 {
		if !optional {
			return nil, errors.New("-" + string(rune(name)) + " expects an argument")
		}
		a.set(name, Value{}, true)
		return values, nil
	}
	v := values[0]
	if v.Kind != KindString {
		return nil, errors.New("-" + string(rune(name)) + " argument must be a string")
	}
	if optional && len(v.Text) > 1 && v.Text[0] == '-' && (v.Text[1] == '-' || isAlpha(int(v.Text[1]))) {
		a.set(name, Value{}, true)
		return values, nil
	}
	a.set(name, v, false)
	return values[1:], nil
}

func compareFlag(f flag, name byte) int {
	return cmp.Compare(f.name, name)
}

func (a *Args) find(name byte) *flag {
	if i, ok := slices.BinarySearchFunc(a.flags, name, compareFlag); ok {
		return &a.flags[i]
	}
	return nil
}

func (a *Args) set(name byte, v Value, bare bool) {
	i, ok := slices.BinarySearchFunc(a.flags, name, compareFlag)
	if !ok {
		a.flags = slices.Insert(a.flags, i, flag{name: name, bare: bare})
	}
	f := &a.flags[i]
	f.count++
	if v.Kind != KindNone {
		f.values = append(f.values, v)
	}
}

// Set gives a flag one more time, with a value unless its kind is KindNone.
func (a *Args) Set(name byte, v Value) {
	a.set(name, v, false)
}

// Copy returns a copy in which argv replaces the places of a template, as
// ReplaceTemplate does.
func (a *Args) Copy(argv []string) *Args {
	c := new(Args)
	for _, f := range a.flags {
		if len(f.values) == 0 {
			// The copy of a flag without its optional value is a flag that
			// takes none. C does the same.
			c.flags = append(c.flags, flag{name: f.name, count: f.count})
			continue
		}
		for _, v := range f.values {
			c.set(f.name, v.expand(argv), false)
		}
	}
	for _, v := range a.values {
		c.values = append(c.values, v.expand(argv))
	}
	return c
}

// Has reports whether a flag was given.
func (a *Args) Has(name byte) bool {
	return a.find(name) != nil
}

// Count returns how many times a flag was given.
func (a *Args) Count(name byte) int {
	if f := a.find(name); f != nil {
		return f.count
	}
	return 0
}

// Get returns the last value of a flag, and whether it has one.
func (a *Args) Get(name byte) (string, bool) {
	if f := a.find(name); f != nil && len(f.values) != 0 {
		return f.values[len(f.values)-1].Text, true
	}
	return "", false
}

// FlagValues returns all values of a flag. The caller must not change them.
func (a *Args) FlagValues(name byte) []Value {
	if f := a.find(name); f != nil {
		return f.values
	}
	return nil
}

// Flags returns the names of the flags that were given, in order.
func (a *Args) Flags() []byte {
	names := make([]byte, len(a.flags))
	for i, f := range a.flags {
		names[i] = f.name
	}
	return names
}

// Len returns the number of arguments that are not flags.
func (a *Args) Len() int {
	return len(a.values)
}

// Values returns the arguments that are not flags. The caller must not change
// them.
func (a *Args) Values() []Value {
	return a.values
}

// Text returns the text of an argument, and whether there is one at index.
func (a *Args) Text(index int) (string, bool) {
	if index < 0 || index >= len(a.values) {
		return "", false
	}
	return a.values[index].String(), true
}

// Vector returns the texts of the arguments that are not flags.
func (a *Args) Vector() []string {
	argv := make([]string, len(a.values))
	for i, v := range a.values {
		argv[i] = v.String()
	}
	return argv
}

// String returns the arguments as a command has them: first the flags without
// a value, then those with one, and then the other arguments.
func (a *Args) String() string {
	var b strings.Builder
	add := func(s string) {
		if b.Len() != 0 {
			b.WriteByte(' ')
		}
		b.WriteString(s)
	}
	for _, f := range a.flags {
		if f.bare || len(f.values) != 0 {
			continue
		}
		if b.Len() == 0 {
			b.WriteByte('-')
		}
		for range f.count {
			b.WriteByte(f.name)
		}
	}
	// A flag at the end that can take a value needs a -- after it.
	open := false
	for _, f := range a.flags {
		name := "-" + string(rune(f.name))
		if f.bare {
			add(name)
			open = true
			continue
		}
		for _, v := range f.values {
			add(name)
			add(v.print())
			open = false
		}
	}
	if open {
		add("--")
	}
	for _, v := range a.values {
		add(v.print())
	}
	return b.String()
}

// Number returns the last value of a flag as a number from lowest to highest.
// A function expand changes the text first, and can be nil.
func (a *Args) Number(name byte, lowest, highest int64, expand func(string) string) (int64, error) {
	s, ok := a.Get(name)
	if !ok {
		return 0, ErrMissing
	}
	if expand != nil {
		s = expand(s)
	}
	return ParseNumber(s, lowest, highest)
}

// Percentage returns the last value of a flag, which ParsePercentage reads.
func (a *Args) Percentage(name byte, lowest, highest, current int64, expand func(string) string) (int64, error) {
	if !a.Has(name) {
		return 0, ErrMissing
	}
	// An empty value and no value have the same error.
	s, _ := a.Get(name)
	return ParsePercentage(s, lowest, highest, current, expand)
}

// ParsePercentage returns a number from lowest to highest. A percent sign at
// the end makes it a part of current. A function expand changes the text
// without that sign first, and can be nil.
func ParsePercentage(s string, lowest, highest, current int64, expand func(string) string) (int64, error) {
	if s == "" {
		return 0, ErrEmpty
	}
	s, percent := strings.CutSuffix(s, "%")
	if expand != nil {
		s = expand(s)
	}
	if !percent {
		return ParseNumber(s, lowest, highest)
	}
	n, err := ParseNumber(s, 0, 1000)
	if err != nil {
		return 0, err
	}
	n = current * n / 100
	switch {
	case n < lowest:
		return 0, ErrTooSmall
	case n > highest:
		return 0, ErrTooLarge
	}
	return n, nil
}

// ParseNumber returns the number in s, as strtonum(3) does. Spaces can be
// before the number, and nothing can be after it.
func ParseNumber(s string, lowest, highest int64) (int64, error) {
	if lowest > highest {
		return 0, ErrInvalid
	}
	s = strings.TrimLeft(s, " \t\n\v\f\r")
	// ParseInt does not look at what follows a number that is too large.
	after := strings.TrimLeft(s, "0123456789")
	if s != "" && (s[0] == '-' || s[0] == '+') {
		after = strings.TrimLeft(s[1:], "0123456789")
	}
	if after != "" {
		return 0, ErrInvalid
	}
	n, err := strconv.ParseInt(s, 10, 64)
	outside := errors.Is(err, strconv.ErrRange)
	switch {
	case err != nil && !outside:
		return 0, ErrInvalid
	case outside && n < 0 || n < lowest:
		return 0, ErrTooSmall
	case outside || n > highest:
		return 0, ErrTooLarge
	}
	return n, nil
}

// Prepared is an argument that holds commands, for a caller that runs them
// later and more than once.
type Prepared struct {
	list *List
	text string
	in   Input
}

// Prepare prepares the argument at index of a command. fallback is its value
// when the command does not have it. A function expand changes a text first,
// and can be nil.
func (c *Command) Prepare(index int, fallback string, expand func(string) string) *Prepared {
	p := &Prepared{text: fallback, in: Input{File: c.file, Line: c.line}}
	if index >= 0 && index < len(c.args.values) {
		v := c.args.values[index]
		if v.Kind == KindCommands {
			return &Prepared{list: v.List}
		}
		p.text = v.Text
	}
	if expand != nil {
		p.text = expand(p.text)
	}
	return p
}

// Commands returns the commands, in which argv replaces the places of a
// template.
func (p *Prepared) Commands(parser *Parser, argv []string) (*List, error) {
	if p.list != nil {
		if len(argv) == 0 {
			return p.list, nil
		}
		return p.list.Copy(argv), nil
	}
	text := p.text
	for i, s := range argv {
		text = ReplaceTemplate(text, s, i+1)
	}
	return parser.String(&p.in, text)
}

// Name returns the name of the first command.
func (p *Prepared) Name() string {
	if p.list == nil {
		if i := strings.IndexAny(p.text, " ,"); i >= 0 {
			return p.text[:i]
		}
		return p.text
	}
	if len(p.list.commands) == 0 {
		return ""
	}
	return p.list.commands[0].entry.Name
}
