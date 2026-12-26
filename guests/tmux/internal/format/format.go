/*
 * Copyright (c) 2011 Nicholas Marriott <nicholas.marriott@gmail.com>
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

// This file translates the parts of format.c of tmux that keep the variables
// of a format (D107).

// Package format expands the formats of tmux, such as
// #{?window_active,*,}#{=5:window_name}.
//
// A Tree holds what one format can read: the variables that a caller added, and
// a Source for the objects of the server. The Source gives the variables of
// tmux, the options, the environments and the objects of a loop, so this
// package knows no session, no window and no pane.
//
// Everything here runs on the goroutine that owns the server (D102). A text is
// expanded for at most 100 milliseconds and to a depth of 100.
package format

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/guests/tmux/internal/char"
)

// Flags change how a tree expands a format.
type Flags uint8

// The flags of a tree.
const (
	// Status is for a status line. A job redraws it when it has new output, and
	// an animation runs.
	Status Flags = 1 << iota
	// Force runs each job again, also when it ran a moment ago.
	Force
	// NoJobs makes #() empty.
	NoJobs
	// Verbose gives each step to [Tree.Print].
	Verbose
)

// The tags of a tree. A job belongs to a tag, so that the same command can run
// once for each window or pane. The number of the window or the pane goes into
// the low bits.
const (
	TagNone   uint32 = 0
	TagPane   uint32 = 0x80000000
	TagWindow uint32 = 0x40000000
)

// Engine is what all trees of a server share.
type Engine struct {
	// Chars has the options that change the width of a character.
	Chars *char.Table
	// Now is the clock. Without it, the clock is time.Now. A time that a format
	// shows is in the zone of the result.
	Now func() time.Time
	// Debug gets each step of each format for the log of the server. It is nil
	// when there is no log.
	Debug func(line string)
}

func (e *Engine) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

// Tree is what a format can read. Engine.New makes one.
type Tree struct {
	// Source gives the objects of the tree. The caller can change what it
	// answers until the tree expands a format.
	Source Source
	Flags  Flags
	Tag    uint32

	// Jobs are the commands of #() that the client of the tree runs, or the
	// ones of the server when it has no client. Without it, #() is empty.
	Jobs *Jobs
	// Print shows a line to the user who asked for the steps.
	Print func(line string)
	// Animate redraws the status line of the client in 100 milliseconds, unless
	// that is planned already. It is nil when the tree has no client.
	Animate func()

	engine  *Engine
	entries map[string]*entry
}

// entry is a variable that a caller added.
type entry struct {
	value Value
	// lazy makes the value when a format first reads it.
	lazy func() Value
}

func (e *entry) get() Value {
	if e.lazy != nil {
		e.value = e.lazy()
		if e.value.kind == kindNone {
			e.value = Text("")
		}
		e.lazy = nil
	}
	return e.value
}

// New returns a tree without variables. A nil source has no objects.
func (e *Engine) New(source Source, flags Flags) *Tree {
	if source == nil {
		source = NoSource{}
	}
	return &Tree{Source: source, Flags: flags, engine: e, entries: map[string]*entry{}}
}

// Add sets a variable. A variable or an option of tmux with the same name wins.
func (t *Tree) Add(name, value string) {
	t.entries[name] = &entry{value: Text(value)}
}

// AddTime sets a variable that is a time.
func (t *Tree) AddTime(name string, value time.Time) {
	t.entries[name] = &entry{value: Time(value)}
}

// AddFunc sets a variable whose value is made when a format first reads it.
func (t *Tree) AddFunc(name string, value func() Value) {
	t.entries[name] = &entry{lazy: value}
}

// Merge adds the variables of another tree. It leaves out a time, and a
// variable of AddFunc that no format read yet, as tmux does.
func (t *Tree) Merge(from *Tree) {
	for name, e := range from.entries {
		if e.lazy == nil && e.value.kind == kindText {
			t.entries[name] = &entry{value: e.value}
		}
	}
}

// Each calls f for every variable of tmux that has a value, in the order of
// [Source.Names], and then for the variables of the tree in the order of their
// names.
func (t *Tree) Each(f func(name, value string)) {
	for _, name := range t.Source.Names() {
		if v, _ := t.Source.Variable(name); v.kind != kindNone {
			f(name, v.String())
		}
	}
	names := make([]string, 0, len(t.entries))
	for name := range t.entries {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		f(name, t.entries[name].get().String())
	}
}

// Log writes every variable to the log of the server.
func (t *Tree) Log(prefix string) {
	if t.engine.Debug == nil {
		return
	}
	t.Each(func(name, value string) {
		t.engine.Debug(prefix + ": " + name + "=" + value)
	})
}

// Expand returns the text that a format gives.
func (t *Tree) Expand(format string) string {
	s := state{tree: t, start: t.engine.now()}
	return s.expand(format)
}

// ExpandTime is Expand, but it first replaces the conversions of strftime, such
// as %H, with the time of now.
func (t *Tree) ExpandTime(format string) string {
	s := state{tree: t, start: t.engine.now(), flags: withTime}
	return s.expand(format)
}

// True reports whether a value counts as true: it is not empty and not 0.
func True(value string) bool { return value != "" && value != "0" }

type kind uint8

const (
	kindNone kind = iota
	kindText
	kindTime
)

// Value is the value of a variable. The zero value stands for no value.
type Value struct {
	kind kind
	text string
	// seconds is a time in seconds of Unix.
	seconds int64
}

// Text returns a value that is a text.
func Text(s string) Value { return Value{kind: kindText, text: s} }

// Number returns a value that is a number.
func Number[T ~int | ~int32 | ~int64 | ~uint | ~uint32 | ~uint64](n T) Value {
	if n < 0 {
		return Text(strconv.FormatInt(int64(n), 10))
	}
	return Text(strconv.FormatUint(uint64(n), 10))
}

// Flag returns the value 1 or 0.
func Flag(b bool) Value { return Text(flag(b)) }

// Time returns a value that is a time. A format shows it as a number of
// seconds, or in another way with the modifier t.
func Time(t time.Time) Value { return Value{kind: kindTime, seconds: t.Unix()} }

// String returns the value as a format shows it.
func (v Value) String() string {
	if v.kind == kindTime {
		return strconv.FormatInt(v.seconds, 10)
	}
	return v.text
}

func flag(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

// cut returns s up to its first zero byte, where a text of C ends.
func cut(s string) string {
	if i := strings.IndexByte(s, 0); i >= 0 {
		return s[:i]
	}
	return s
}
