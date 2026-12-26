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

// This file and the other ones without a table translate options.c of tmux
// (D107).

// Package options holds the options of tmux: the table that describes them, and
// the sets of values of a server, a session, a window and a pane.
//
// A [Set] looks for an option that it does not have in its parent. The parent
// of a pane is its window, and [Globals] has the sets at the top. An option
// whose name starts with @ belongs to the user. It is always a text and has no
// [Definition].
//
// The package changes nothing but the sets. [EffectsOf] says what a server does
// after a change. One goroutine uses all the sets of a server (D102).
//
// Some functions panic for a name that no set has, or for an option of another
// type. C tmux ends there too. The names in such a call come from the program
// and never from the user, whose names go through [Match] and
// [Globals.ScopeByName] first.
package options

import (
	"iter"
	"slices"
	"strings"
	"time"

	"github.com/xo/hail/guests/tmux/internal/cmdlang"
	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/key"
	"github.com/xo/hail/guests/tmux/internal/style"
)

// Host connects the options to their server. Each field can be nil.
type Host struct {
	// Parser parses the value of an option that holds commands.
	Parser *cmdlang.Parser
	// Chars packs the character of a key. Without it, a key is ASCII.
	Chars key.Chars
	// CheckShell reports whether a path is good for default-shell. Without
	// it, every path is.
	CheckShell func(path string) bool
}

func (h *Host) parse(s string) (*cmdlang.List, error) {
	p := h.Parser
	if p == nil {
		p = new(cmdlang.Parser)
	}
	return p.String(nil, s)
}

func (h *Host) chars() key.Chars {
	if h.Chars == nil {
		return noChars{}
	}
	return h.Chars
}

// noChars is a table that takes no character.
type noChars struct{}

func (noChars) Pack(string) (uint32, bool) { return 0, false }
func (noChars) Unpack(uint32) string       { return " " }

// Set is a set of options with their values.
type Set struct {
	host   *Host
	parent *Set
	// entries are in the order of their names.
	entries []*Entry
}

// New returns an empty set without a parent. Such a set is a global one: an
// option of the table that is removed from it takes its default value. A nil
// host has no functions.
func New(host *Host) *Set {
	if host == nil {
		host = new(Host)
	}
	return &Set{host: host}
}

// NewChild returns an empty set whose parent is s.
func (s *Set) NewChild() *Set {
	return &Set{host: s.host, parent: s}
}

// Parent returns the parent, or nil for a global set.
func (s *Set) Parent() *Set {
	return s.parent
}

// SetParent changes the parent, for a pane that moves to another window.
func (s *Set) SetParent(parent *Set) {
	s.parent = parent
}

// Entries returns the options that the set itself has, in the order of their
// names. The loop must not add or remove an option.
func (s *Set) Entries() iter.Seq[*Entry] {
	return slices.Values(s.entries)
}

func (s *Set) search(name string) (int, bool) {
	return slices.BinarySearchFunc(s.entries, name, func(o *Entry, name string) int {
		return strings.Compare(o.name, name)
	})
}

// Local returns an option of the set itself, or nil. The name can be an old
// one.
func (s *Set) Local(name string) *Entry {
	for _, name := range [...]string{name, currentName(name)} {
		if i, ok := s.search(name); ok {
			return s.entries[i]
		}
	}
	return nil
}

// Get returns an option of the set or of the nearest parent that has it, or
// nil. The name can be an old one.
func (s *Set) Get(name string) *Entry {
	for ; s != nil; s = s.parent {
		if o := s.Local(name); o != nil {
			return o
		}
	}
	return nil
}

// add puts a new option in the set, in the place of one with the same name.
func (s *Set) add(name string, def *Definition) *Entry {
	if o := s.Local(name); o != nil {
		s.remove(o)
	}
	o := &Entry{set: s, name: name, def: def}
	i, _ := s.search(name)
	s.entries = slices.Insert(s.entries, i, o)
	return o
}

func (s *Set) remove(o *Entry) {
	o.stopMonitor()
	if i, ok := s.search(o.name); ok && s.entries[i] == o {
		s.entries = slices.Delete(s.entries, i, i+1)
	}
}

// AddEmpty adds an option of the table without a value, in the place of the one
// that the set has. It is for an array that gets its items next.
func (s *Set) AddEmpty(def *Definition) *Entry {
	return s.add(def.Name, def)
}

// AddDefault adds an option of the table with its default value, in the place
// of the one that the set has.
func (s *Set) AddDefault(def *Definition) *Entry {
	o := s.AddEmpty(def)
	switch {
	case def.Flags&IsArray != 0 && def.DefaultArray != nil:
		for i, item := range def.DefaultArray {
			// A default that is not valid has no effect, here and below.
			_ = o.SetItem(numberKey(uint32(i)), item, false)
		}
	case def.Flags&IsArray != 0:
		_ = o.Assign(def.Default)
	case def.Type == TypeString:
		o.value.Text = def.Default
	case def.Type == TypeCommand:
		if list, err := s.host.parse(def.Default); err == nil {
			o.value.Commands = list
		}
	default:
		o.value.Number = def.DefaultNumber
	}
	return o
}

// ensure returns the option of the set itself. When the set does not have it,
// ensure adds it with its default value.
func (s *Set) ensure(name string) *Entry {
	if o := s.Local(name); o != nil {
		return o
	}
	if strings.HasPrefix(name, "@") {
		return s.add(name, nil)
	}
	if s.parent == nil {
		panic("no parent options for " + name)
	}
	o := s.parent.Get(name)
	if o == nil {
		panic(name + " not in parent options")
	}
	return s.AddDefault(o.def)
}

// SetText sets an option that is a text, and returns it. With add, the text
// goes to the end of the value that the set itself has.
func (s *Set) SetText(name, text string, add bool) *Entry {
	if o := s.Local(name); o != nil && add && o.isText() {
		separator := ""
		if o.def != nil {
			separator = o.def.Separator
		}
		text = o.value.Text + separator + text
	}
	o := s.ensure(name)
	if !o.isText() {
		panic("option " + name + " is not a string")
	}
	o.value.Text = text
	o.cached = false
	return o
}

// SetNumber sets an option that is a number, a key, a colour, a flag or a
// choice, and returns it.
func (s *Set) SetNumber(name string, n int64) *Entry {
	o := s.ensureTyped(name)
	if !o.isNumber() {
		panic("option " + name + " is not a number")
	}
	o.value.Number = n
	return o
}

// SetCommands sets an option that holds commands, and returns it.
func (s *Set) SetCommands(name string, list *cmdlang.List) *Entry {
	o := s.ensureTyped(name)
	if !o.isCommand() {
		panic("option " + name + " is not a command")
	}
	o.value.Commands = list
	return o
}

func (s *Set) ensureTyped(name string) *Entry {
	if strings.HasPrefix(name, "@") {
		panic("user option " + name + " must be a string")
	}
	return s.ensure(name)
}

func (s *Set) mustGet(name string) *Entry {
	o := s.Get(name)
	if o == nil {
		panic("missing option " + name)
	}
	return o
}

// Text returns the value of an option that is a text.
func (s *Set) Text(name string) string {
	return s.mustGet(name).Text()
}

// Number returns the value of an option that is a number, a key, a colour, a
// flag or a choice.
func (s *Set) Number(name string) int64 {
	o := s.mustGet(name)
	if !o.isNumber() {
		panic("option " + name + " is not a number")
	}
	return o.value.Number
}

// Flag reports whether the number of an option is not 0.
func (s *Set) Flag(name string) bool {
	return s.Number(name) != 0
}

// Commands returns the value of an option that holds commands. The result is
// never nil, and the caller must not change it.
func (s *Set) Commands(name string) *cmdlang.List {
	o := s.mustGet(name)
	if !o.isCommand() {
		panic("option " + name + " is not a command")
	}
	return o.value.commands()
}

// Texts returns the items of an array of texts in order, such as the ones of
// command-alias.
func (s *Set) Texts(name string) []string {
	o := s.mustGet(name)
	texts := make([]string, len(o.items))
	for i := range o.items {
		texts[i] = o.items[i].value.Text
	}
	return texts
}

// Colours returns the items of an array of colours that have a number from 0
// to 255 as their key, as [colour.Palette.SetDefaults] takes them. The result is
// nil when the array is empty.
func (s *Set) Colours(name string) map[int]colour.Colour {
	o := s.mustGet(name)
	if len(o.items) == 0 {
		return nil
	}
	colours := make(map[int]colour.Colour)
	for _, item := range o.items {
		if item.key.isNumber && item.key.number <= 255 {
			colours[int(item.key.number)] = colour.Colour(item.value.Number)
		}
	}
	return colours
}

// StopMonitors stops the monitor of each option of the set itself. The owner
// of a set calls it before it drops the set.
func (s *Set) StopMonitors() {
	for _, o := range s.entries {
		o.stopMonitor()
	}
}

// Value is the value of an option or of an item of an array. The type of the
// option says which field it uses.
type Value struct {
	Text     string
	Number   int64
	Commands *cmdlang.List
}

func (v *Value) commands() *cmdlang.List {
	if v.Commands == nil {
		return new(cmdlang.List)
	}
	return v.Commands
}

// Monitor is what a hook of the user watches. Stop ends it.
type Monitor interface {
	Stop()
}

// Entry is an option in a set.
type Entry struct {
	set  *Set
	name string
	def  *Definition

	value Value
	// items are the items of an array, in the order of their keys.
	items []item

	// style is the value as a style. With cached, it is up to date.
	style  style.Style
	cached bool

	monitor   Monitor
	fireCount uint32
	fireTime  time.Time
}

// Name returns the name.
func (o *Entry) Name() string {
	return o.name
}

// Owner returns the set that has the option.
func (o *Entry) Owner() *Set {
	return o.set
}

// Definition returns the entry of the table, or nil for an option of the user.
func (o *Entry) Definition() *Definition {
	return o.def
}

// IsArray reports whether the option is an array.
func (o *Entry) IsArray() bool {
	return o.def != nil && o.def.Flags&IsArray != 0
}

// IsText reports whether the option is a text or an array of texts.
func (o *Entry) IsText() bool {
	return o.def == nil || o.def.Type == TypeString
}

// isText reports whether the option has one text as its value.
func (o *Entry) isText() bool {
	return o.IsText() && !o.IsArray()
}

func (o *Entry) isNumber() bool {
	return !o.IsText() && o.def.Type != TypeCommand && !o.IsArray()
}

func (o *Entry) isCommand() bool {
	return o.def != nil && o.def.Type == TypeCommand && !o.IsArray()
}

// Text returns the value of an option that is a text.
func (o *Entry) Text() string {
	if !o.isText() {
		panic("option " + o.name + " is not a string")
	}
	return o.value.Text
}

// Monitor returns the monitor that SetMonitor gave to the option, or nil.
func (o *Entry) Monitor() Monitor {
	return o.monitor
}

// SetMonitor gives the option a monitor, or none. It does not stop the one
// before. A monitor stops when its option goes away.
func (o *Entry) SetMonitor(m Monitor) {
	o.monitor = m
}

func (o *Entry) stopMonitor() {
	if o.monitor != nil {
		o.monitor.Stop()
		o.monitor = nil
	}
}

// Fire counts a run of the hook.
func (o *Entry) Fire(now time.Time) {
	o.fireCount++
	o.fireTime = now
}

// Fired returns how often the hook ran, and when it ran last. The time is zero
// for a hook that did not run.
func (o *Entry) Fired() (count uint32, last time.Time) {
	return o.fireCount, o.fireTime
}

// Remove removes an item of an array, or the whole option when the key is
// empty. In a global set, an option of the table does not go away and takes its
// default value.
func (o *Entry) Remove(key string) error {
	switch {
	case key != "":
		return o.RemoveItem(key)
	case o.def != nil && o.set.parent == nil:
		o.set.AddDefault(o.def)
	default:
		o.set.remove(o)
	}
	return nil
}
