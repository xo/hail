/*
 * Copyright (c) 2008 Nicholas Marriott <nicholas.marriott@gmail.com>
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

package options

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/xo/hail/guests/tmux/internal/cmdlang"
	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/fnmatch"
	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/key"
	"github.com/xo/hail/guests/tmux/internal/style"
)

// currentName returns the name that an option has now.
func currentName(name string) string {
	for i := range otherNames {
		if otherNames[i].from == name {
			return otherNames[i].to
		}
	}
	return name
}

// ParseName splits a text such as status-format[1] into the name of an option
// and the key of an item. The key is empty when there is none. It reports false
// for a text that is not a name.
func ParseName(s string) (name, key string, ok bool) {
	if s == "" {
		return "", "", false
	}
	name, rest, found := strings.Cut(s, "[")
	if !found {
		return s, "", true
	}
	inside, after, found := strings.Cut(rest, "]")
	if !found || after != "" {
		return "", "", false
	}
	k, ok := parseKey(inside)
	if !ok {
		return "", "", false
	}
	return name, k.text, true
}

// Find returns the option that a text such as status-format[1] names in full,
// and the key in it. With local, it looks only in the set itself. The option is
// nil when there is none.
func (s *Set) Find(text string, local bool) (o *Entry, key string) {
	name, key, ok := ParseName(text)
	if !ok {
		return nil, ""
	}
	if local {
		o = s.Local(name)
	} else {
		o = s.Get(name)
	}
	if o == nil {
		return nil, ""
	}
	return o, key
}

// NameError is the error of a text that does not name one option.
type NameError struct {
	Name string
	// Ambiguous says that the text is the start of more than one name.
	Ambiguous bool
}

// Error returns the text that tmux prints.
func (e *NameError) Error() string {
	if e.Ambiguous {
		return "ambiguous option: " + e.Name
	}
	return "invalid option: " + e.Name
}

// Match returns the full name of the option of the table that a text such as
// status-form[1] names, and the key in it. The start of a name is enough when
// only one option has it. An option of the user keeps its name, and need not
// exist. An error is a [NameError].
func Match(s string) (name, key string, err error) {
	name, key, ok := ParseName(s)
	if !ok {
		return "", "", &NameError{Name: s}
	}
	if strings.HasPrefix(name, "@") {
		return name, key, nil
	}
	name = currentName(name)
	found := ""
	for i := range table {
		// The order matters: with two names that start with the text before
		// it, tmux does not find a full name.
		if table[i].Name == name {
			return name, key, nil
		}
		if strings.HasPrefix(table[i].Name, name) {
			if found != "" {
				return "", "", &NameError{Name: s, Ambiguous: true}
			}
			found = table[i].Name
		}
	}
	if found == "" {
		return "", "", &NameError{Name: s}
	}
	return found, key, nil
}

// Choice returns the number of a choice.
func (d *Definition) Choice(name string) (int64, error) {
	for i, choice := range d.Choices {
		if choice == name {
			return int64(i), nil
		}
	}
	return 0, fmt.Errorf("unknown value: %s", name)
}

// DefaultString returns the default value as an option shows it. For an array
// it is the text before it is split.
func (d *Definition) DefaultString() string {
	if d.Type == TypeString || d.Type == TypeCommand {
		return d.Default
	}
	return d.format(d.DefaultNumber, false, noChars{})
}

// format returns the text of a value that is a number.
func (d *Definition) format(n int64, numeric bool, chars key.Chars) string {
	switch d.Type {
	case TypeKey:
		return key.Code(n).Text(chars, false)
	case TypeColour:
		return colour.Colour(n).String()
	case TypeFlag:
		switch {
		case numeric:
		case n != 0:
			return "on"
		default:
			return "off"
		}
	case TypeChoice:
		if n < 0 || n >= int64(len(d.Choices)) {
			return ""
		}
		return d.Choices[n]
	}
	return strconv.FormatInt(n, 10)
}

func (o *Entry) format(v *Value, numeric bool) string {
	switch {
	case o.IsText():
		return v.Text
	case o.def.Type == TypeCommand:
		return v.commands().Print(0)
	}
	return o.def.format(v.Number, numeric, o.set.host.chars())
}

// Format returns the value of the option, or of an item of an array when the
// key is not empty. Without a key, an array has a space between its items. The
// result is empty when there is no such item. With numeric, a flag is 0 or 1, as
// a format shows it, and not off or on.
func (o *Entry) Format(key string, numeric bool) string {
	if !o.IsArray() {
		return o.format(&o.value, numeric)
	}
	if key != "" {
		v, ok := o.Item(key)
		if !ok {
			return ""
		}
		return o.format(&v, numeric)
	}
	texts := make([]string, len(o.items))
	for i := range o.items {
		texts[i] = o.format(&o.items[i].value, numeric)
	}
	return strings.Join(texts, " ")
}

// Changed reports whether the value of the option, or of an item of an array,
// differs from the default. An option of the user and one with a monitor always
// do.
func (o *Entry) Changed(key string) bool {
	if o.def == nil || o.monitor != nil {
		return true
	}
	if !o.IsArray() {
		return o.Format("", false) != o.def.DefaultString()
	}
	first := New(o.set.host).AddDefault(o.def)
	if key != "" {
		_, now := o.Item(key)
		_, before := first.Item(key)
		if !now || !before {
			return now != before
		}
	}
	return o.Format(key, false) != first.Format(key, false)
}

// Parse sets an option of the set from the text of a user. The definition is
// the one of the option, or nil for an option of the user. Without a value,
// which is not the same as an empty one, a flag and a choice change to another
// value. With add, a text goes to the end of the value. An array has functions
// of its own, [Entry.Assign] and [Entry.SetItem].
func (s *Set) Parse(def *Definition, name, value string, hasValue, add bool) error {
	switch {
	case def == nil && !strings.HasPrefix(name, "@"):
		return errors.New("bad option name")
	case !hasValue && (def == nil || def.Type != TypeFlag && def.Type != TypeChoice):
		return errors.New("empty value")
	case def == nil:
		s.SetText(name, value, add)
		return nil
	case def.Flags&IsArray != 0:
		return errors.New("wrong array type")
	}

	if !hasValue {
		value = ""
	}
	switch def.Type {
	case TypeString:
		return s.parseText(def, name, value, add)
	case TypeNumber:
		n, err := cmdlang.ParseNumber(value, def.Minimum, def.Maximum)
		if err != nil {
			return fmt.Errorf("value is %w: %s", err, value)
		}
		s.SetNumber(name, n)
	case TypeKey:
		k := key.Parse(value, s.host.chars())
		if k == key.Unknown {
			return fmt.Errorf("bad key: %s", value)
		}
		s.SetNumber(name, int64(k))
	case TypeColour:
		c, ok := colour.Parse(value)
		if !ok {
			return fmt.Errorf("bad colour: %s", value)
		}
		s.SetNumber(name, int64(c))
	case TypeFlag:
		n, err := s.parseFlag(name, value)
		if err != nil {
			return err
		}
		s.SetNumber(name, n)
	case TypeChoice:
		var n int64
		if hasValue {
			var err error
			if n, err = def.Choice(value); err != nil {
				return err
			}
		} else if n = s.Number(name); n < 2 {
			n = 1 - n
		}
		s.SetNumber(name, n)
	case TypeCommand:
		list, err := s.host.parse(value)
		if err != nil {
			return err
		}
		s.SetCommands(name, list)
	}
	return nil
}

func (s *Set) parseText(def *Definition, name, value string, add bool) error {
	old := s.Text(name)
	o := s.SetText(name, value, add)
	if err := s.check(def, o.value.Text); err != nil {
		// As in C tmux, a set that did not have the option now has the value
		// of its parent.
		s.SetText(name, old, false)
		return err
	}
	return nil
}

// check tests a new text for an option.
func (s *Set) check(def *Definition, value string) error {
	if def.Name == "default-shell" && s.host.CheckShell != nil && !s.host.CheckShell(value) {
		return fmt.Errorf("not a suitable shell: %s", value)
	}
	if def.Pattern != "" && !fnmatch.Match(def.Pattern, value, false) {
		return fmt.Errorf("value is invalid: %s", value)
	}
	if hasFormat(value) {
		return nil
	}
	base := grid.DefaultCell()
	sy := style.New(&base)
	if def.Flags&IsStyle != 0 && !sy.Parse(&base, value) {
		return fmt.Errorf("invalid style: %s", value)
	}
	if def.Flags&IsColour != 0 && !sy.ParseColour(&base, value) {
		return fmt.Errorf("invalid colour: %s", value)
	}
	return nil
}

// hasFormat reports whether a style depends on a format.
func hasFormat(s string) bool {
	return strings.Contains(s, "#{")
}

func (s *Set) parseFlag(name, value string) (int64, error) {
	switch {
	case value == "":
		if s.Flag(name) {
			return 0, nil
		}
		return 1, nil
	case value == "1" || equalFold(value, "on") || equalFold(value, "yes"):
		return 1, nil
	case value == "0" || equalFold(value, "off") || equalFold(value, "no"):
		return 0, nil
	}
	return 0, fmt.Errorf("bad value: %s", value)
}

// equalFold reports whether s is the word, which is in lower case. Unlike
// strings.EqualFold, it changes only the letters of ASCII.
func equalFold(s, word string) bool {
	if len(s) != len(word) {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != word[i] {
			return false
		}
	}
	return true
}

// Style returns the value of an option as a style on top of the default cell.
// A function expand expands a format in the value first. When it is nil, the
// style is read from the value as it is. The result is nil when there is no
// such option or when it is not a valid style. The caller must not change it,
// and must not keep it after a change of the option.
func (s *Set) Style(name string, expand func(string) string) *style.Style {
	o := s.Get(name)
	if o == nil || !o.isText() {
		return nil
	}
	if o.cached {
		return &o.style
	}
	value := o.value.Text
	// tmux keeps the result before it knows that the value is valid. So a value
	// that is not valid is nil here only the first time, and is then the
	// default style.
	o.cached = !hasFormat(value)
	if !o.cached && expand != nil {
		value = expand(value)
	}
	base := grid.DefaultCell()
	o.style = style.New(&base)
	parse := o.style.Parse
	if o.def != nil && o.def.Flags&IsColour != 0 {
		parse = o.style.ParseColour
	}
	if !parse(&base, value) {
		return nil
	}
	return &o.style
}

// AddStyle puts the style of an option on a cell, and returns the style. When
// it is not valid, that is the default style.
func (s *Set) AddStyle(c *grid.Cell, name string, expand func(string) string) *style.Style {
	sy := s.Style(name, expand)
	if sy == nil {
		d := style.NewDefault()
		sy = &d
	}
	sy.AddTo(c)
	return sy
}

// StyleCell returns the default cell with the style of an option.
func (s *Set) StyleCell(name string, expand func(string) string) grid.Cell {
	c := grid.DefaultCell()
	s.AddStyle(&c, name, expand)
	return c
}

// ScrollbarStyle returns the style of the scrollbar of a pane with these
// options.
func (s *Set) ScrollbarStyle(expand func(string) string) style.Style {
	o := s.mustGet("pane-scrollbars-style")
	fallback, value := o.def.Default, o.Text()
	if expand != nil {
		fallback, value = expand(fallback), expand(value)
	}
	return style.Scrollbar(fallback, value)
}
