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

import "errors"

// Globals are the sets at the top: the options of the server, and the ones that
// every session and every window start from.
type Globals struct {
	Server  *Set
	Session *Set
	Window  *Set
}

// NewGlobals returns the sets with the default values. It parses commands, so a
// function of host.Parser must work before NewGlobals returns.
func NewGlobals(host *Host) *Globals {
	g := &Globals{Server: New(host), Session: New(host), Window: New(host)}
	for def := range Definitions() {
		if def.Scope&ScopeServer != 0 {
			g.Server.AddDefault(def)
		}
		if def.Scope&ScopeSession != 0 {
			g.Session.AddDefault(def)
		}
		if def.Scope&ScopeWindow != 0 {
			g.Window.AddDefault(def)
		}
	}
	return g
}

// Target is what a command such as set-option says about the place of an
// option.
type Target struct {
	// Global, Server, Window and Pane are the flags -g, -s, -w and -p.
	Global, Server, Window, Pane bool
	// WindowCommand is for a command whose options belong to a window, such as
	// set-window-option.
	WindowCommand bool

	// Name is the value of the flag -t, if HasName is true.
	Name    string
	HasName bool

	// SessionSet, WindowSet and PaneSet are the sets of the target. One is nil
	// when the command did not find the target.
	SessionSet, WindowSet, PaneSet *Set
}

// pick returns the set of the target, or the error for a target of this kind.
func (t *Target) pick(s *Set, scope Scope, kind string) (Scope, *Set, error) {
	switch {
	case s != nil:
		return scope, s, nil
	case t.HasName:
		return ScopeNone, nil, errors.New("no such " + kind + ": " + t.Name)
	}
	return ScopeNone, nil, errors.New("no current " + kind)
}

func (g *Globals) pane(t *Target) (Scope, *Set, error) {
	return t.pick(t.PaneSet, ScopePane, "pane")
}

func (g *Globals) window(t *Target) (Scope, *Set, error) {
	if t.Global {
		return ScopeWindow, g.Window, nil
	}
	return t.pick(t.WindowSet, ScopeWindow, "window")
}

func (g *Globals) session(t *Target) (Scope, *Set, error) {
	if t.Global {
		return ScopeSession, g.Session, nil
	}
	return t.pick(t.SessionSet, ScopeSession, "session")
}

// ScopeByName returns the set that a command reads or changes for an option
// with this full name. The table decides, and the flags -s and -w do not
// matter. For an option of the user, only the flags decide.
func (g *Globals) ScopeByName(name string, t *Target) (Scope, *Set, error) {
	if name != "" && name[0] == '@' {
		return g.ScopeByFlags(t)
	}
	def := Lookup(name)
	if def == nil {
		return ScopeNone, nil, errors.New("unknown option: " + name)
	}
	switch {
	case def.Scope == ScopeServer:
		return ScopeServer, g.Server, nil
	case def.Scope == ScopeSession:
		return g.session(t)
	case def.Scope&ScopePane != 0 && t.Pane:
		return g.pane(t)
	}
	return g.window(t)
}

// ScopeByFlags returns the set that a command reads or changes when only its
// flags say which one.
func (g *Globals) ScopeByFlags(t *Target) (Scope, *Set, error) {
	switch {
	case t.Server:
		return ScopeServer, g.Server, nil
	case t.Pane:
		return g.pane(t)
	case t.Window || t.WindowCommand:
		return g.window(t)
	}
	return g.session(t)
}
