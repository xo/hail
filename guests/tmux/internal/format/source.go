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

// This file describes what format.c of tmux reads from the server (D107).

package format

import (
	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/environ"
	"github.com/xo/hail/guests/tmux/internal/options"
)

// Source gives a tree the objects of the server that it is about. An embedded
// [NoSource] gives the methods that a source does not need.
type Source interface {
	Variables
	Settings
	Objects
	Target
}

// Variables are the variables of tmux itself, such as session_name.
type Variables interface {
	// Names returns the names of all variables in the order of the table of
	// tmux.
	Names() []string
	// Variable returns the value of a variable. It reports false for a name that
	// is not in the table. A variable without a value, because the tree has no
	// such object, is the zero Value and true.
	Variable(name string) (Value, bool)
}

// Settings are the options and the environments that a tree reads.
type Settings interface {
	// Options returns a set of options, or nil when the tree has no such object.
	Options(which OptionSet) *options.Set
	// Environ returns an environment, or nil when the tree has no such object.
	Environ(which EnvironSet) *environ.Env
}

// Objects are the objects that a format counts and walks.
type Objects interface {
	// HasSession reports whether a session has this name.
	HasSession(name string) bool
	// HasWindow reports whether a window of the session has this name. ok is
	// false when the tree has no session.
	HasWindow(name string) (found, ok bool)
	// Children returns the objects of a loop in order. ok is false when the tree
	// has no session for its windows, or no window for its panes.
	Children(kind Kind, sort Sort) (children []Child, ok bool)
	// Same returns a new tree about the same objects. It makes the tree, calls
	// setup, and only then gives the tree its objects, because the mode of a
	// pane can add variables that win over the ones of setup.
	Same(setup func(*Tree)) *Tree
}

// Target is what a tree asks of its pane and of the terminal of its client.
type Target interface {
	// Pane returns the pane, or nil.
	Pane() Pane
	// Terminal returns the terminal of the client, or nil when there is no
	// client or it is not attached.
	Terminal() Terminal
	// Output says which colours the client can show. It is nil without a client.
	Output() *colour.Output
}

// Pane is a pane that a format can search.
type Pane interface {
	// ID is the number of the pane.
	ID() uint32
	// Search returns the line of the screen that has the text, counted from 1,
	// or 0. The text is a pattern of fnmatch, or a regular expression.
	Search(text string, regex, ignoreCase bool) uint
}

// Terminal is the terminal of a client.
type Terminal interface {
	// HasCapability reports whether the terminal has a capability of terminfo.
	HasCapability(name string) bool
	// HasFeature reports whether the terminal has a feature of tmux.
	HasFeature(name string) bool
}

// Kind is a kind of objects in a loop.
type Kind uint8

// The kinds of objects.
const (
	Sessions Kind = iota
	Windows
	Panes
	Clients
)

// SortOrder is an order of the objects in a loop.
type SortOrder uint8

// The orders. ByOrder is the order in which tmux keeps the objects, and ByZ is
// the one in which panes cover each other.
const (
	ByOrder SortOrder = iota
	ByActivity
	ByCreation
	ByIndex
	ByName
	ByZ
)

// Sort says how to sort the objects of a loop.
type Sort struct {
	Order    SortOrder
	Reversed bool
}

// Child is an object in a loop.
type Child struct {
	// Name stands for the object in the steps that a user can see: $1 for a
	// session, 2 @3 for the window 3 at the index 2, %4 for a pane, or the name
	// of a client.
	Name string
	// Current is true for the session of the client, for the current window of
	// the session and for the active pane of the window.
	Current bool
	// Tree returns a new tree about the object, as [Objects.Same] does.
	Tree func(setup func(*Tree)) *Tree
	// Neighbour calls add for each variable that the windows before and after
	// this one can read with the prefix next_ or prev_. tmux gives them
	// window_index, window_active and the options of the user that the window
	// itself has. Only a window needs it.
	Neighbour func(add func(name, value string))
}

// OptionSet names a set of options.
type OptionSet uint8

// The sets of options that a tree can read.
const (
	ServerOptions OptionSet = iota
	SessionOptions
	WindowOptions
	PaneOptions
	GlobalSessionOptions
	GlobalWindowOptions
)

// EnvironSet names an environment.
type EnvironSet uint8

// The environments that a tree can read. A tree has two clients: the one that
// runs the command, and the one that the format is about.
const (
	GlobalEnviron EnvironSet = iota
	SessionEnviron
	CommandClientEnviron
	ClientEnviron
)

// NoSource is a source without objects.
type NoSource struct{}

// Names returns nothing.
func (NoSource) Names() []string { return nil }

// Variable reports false.
func (NoSource) Variable(string) (Value, bool) { return Value{}, false }

// Options returns nil.
func (NoSource) Options(OptionSet) *options.Set { return nil }

// Environ returns nil.
func (NoSource) Environ(EnvironSet) *environ.Env { return nil }

// HasSession reports false.
func (NoSource) HasSession(string) bool { return false }

// HasWindow reports that there is no session.
func (NoSource) HasWindow(string) (found, ok bool) { return false, false }

// Children returns nothing.
func (NoSource) Children(Kind, Sort) ([]Child, bool) { return nil, false }

// Same returns nil, which stands for a tree with the variables of setup alone.
func (NoSource) Same(func(*Tree)) *Tree { return nil }

// Pane returns nil.
func (NoSource) Pane() Pane { return nil }

// Terminal returns nil.
func (NoSource) Terminal() Terminal { return nil }

// Output returns nil.
func (NoSource) Output() *colour.Output { return nil }
