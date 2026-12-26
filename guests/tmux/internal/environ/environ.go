/*
 * Copyright (c) 2009 Nicholas Marriott <nicholas.marriott@gmail.com>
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

// This file translates environ.c of tmux (D107).

// Package environ has the environments of tmux: sets of variables that a
// server keeps for itself, for a session and for a client.
//
// A variable can be there without a value. Such a variable takes the one of the
// same name away from the environment that a child gets.
package environ

import (
	"fmt"
	"iter"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/guests/tmux/internal/fnmatch"
)

// Flags is a set of properties of a variable.
type Flags uint8

// Hidden marks a variable that a child does not get.
const Hidden Flags = 0x1

// Entry is one variable.
type Entry struct {
	Name  string
	Value string
	// Cleared is true for a variable without a value.
	Cleared bool
	Flags   Flags
}

// Env is an environment. The zero value is empty and ready for use.
type Env struct {
	// entries is in the order of the names.
	entries []Entry
}

// search returns the place of the variable name, and whether it is there.
func (e *Env) search(name string) (int, bool) {
	return slices.BinarySearchFunc(e.entries, name, func(v Entry, name string) int {
		return strings.Compare(v.Name, name)
	})
}

// put adds the variable v, or replaces the one of the same name.
func (e *Env) put(v Entry) {
	i, ok := e.search(v.Name)
	if ok {
		e.entries[i] = v
		return
	}
	e.entries = slices.Insert(e.entries, i, v)
}

// Len returns the number of variables, with those that have no value.
func (e *Env) Len() int {
	return len(e.entries)
}

// All returns the variables in the order of their names. The loop must not
// change the environment.
func (e *Env) All() iter.Seq[Entry] {
	return slices.Values(e.entries)
}

// Find returns the variable name.
func (e *Env) Find(name string) (Entry, bool) {
	i, ok := e.search(name)
	if !ok {
		return Entry{}, false
	}
	return e.entries[i], true
}

// Set gives a variable a value and flags.
func (e *Env) Set(name string, flags Flags, value string) {
	e.put(Entry{Name: name, Value: value, Flags: flags})
}

// Setf is [Env.Set] with a value from a format of the package fmt.
func (e *Env) Setf(name string, flags Flags, format string, args ...any) {
	e.Set(name, flags, fmt.Sprintf(format, args...))
}

// Put sets a variable from the text NAME=VALUE. It ignores a text without an
// equals sign.
func (e *Env) Put(s string, flags Flags) {
	if name, value, ok := strings.Cut(s, "="); ok {
		e.Set(name, flags, value)
	}
}

// Clear takes the value of a variable away and keeps its flags. If there is no
// such variable, Clear adds one without a value.
func (e *Env) Clear(name string) {
	v, _ := e.Find(name)
	e.put(Entry{Name: name, Cleared: true, Flags: v.Flags})
}

// Unset removes a variable.
func (e *Env) Unset(name string) {
	if i, ok := e.search(name); ok {
		e.entries = slices.Delete(e.entries, i, i+1)
	}
}

// CopyTo sets each variable of e in dst, and clears those without a value.
func (e *Env) CopyTo(dst *Env) {
	for _, v := range e.entries {
		if v.Cleared {
			dst.Clear(v.Name)
		} else {
			dst.Set(v.Name, v.Flags, v.Value)
		}
	}
}

// Update sets in e the variables of src whose names match a pattern, as the
// option update-environment asks. A pattern that matches no variable is itself
// cleared in e. src must not be e.
func (e *Env) Update(src *Env, patterns []string) {
	for _, p := range patterns {
		found := false
		for _, v := range src.entries {
			if !fnmatch.Match(p, v.Name, false) {
				continue
			}
			found = true
			if v.Cleared {
				// C tmux prints a null pointer here.
				v.Value = "(null)"
			}
			e.Set(v.Name, 0, v.Value)
		}
		if !found {
			e.Clear(p)
		}
	}
}

// Environ returns the environment of a child, as texts of the form NAME=VALUE in
// the order of the names. It leaves out a variable that is hidden, that has no
// value, or whose name is not valid.
func (e *Env) Environ() []string {
	env := make([]string, 0, len(e.entries))
	for _, v := range e.entries {
		if !v.Cleared && v.Flags&Hidden == 0 && v.Name != "" && !strings.Contains(v.Name, "=") {
			env = append(env, v.Name+"="+v.Value)
		}
	}
	return env
}

// Log calls log with a line for each variable that has a name and a value. A
// line is the prefix and then NAME=VALUE.
func (e *Env) Log(prefix string, log func(line string)) {
	for _, v := range e.entries {
		if !v.Cleared && v.Name != "" {
			log(prefix + v.Name + "=" + v.Value)
		}
	}
}

// Child says what a new program in a pane or a job gets.
type Child struct {
	// Global is the environment of the server.
	Global *Env
	// Session is the environment of the session, or nil without a session.
	Session *Env
	// SessionID is the number of the session. It has no use without one.
	SessionID int

	// Systemd takes the variables of a socket from systemd away. C tmux does it
	// when it is built with systemd.
	Systemd bool
	// NoTerm leaves out the variables that describe the terminal.
	NoTerm bool
	// Term is the option default-terminal.
	Term string
	// Version is the version of tmux.
	Version string

	// Socket is the path of the socket of the server.
	Socket string
	// PID is the number of the process of the server.
	PID int
}

// Env returns the environment for the child.
func (c Child) Env() *Env {
	e := new(Env)
	c.Global.CopyTo(e)
	id := -1
	if c.Session != nil {
		c.Session.CopyTo(e)
		id = c.SessionID
	}
	if !c.NoTerm {
		e.Set("TERM", 0, c.Term)
		e.Set("TERM_PROGRAM", 0, "tmux")
		e.Set("TERM_PROGRAM_VERSION", 0, c.Version)
		e.Set("COLORTERM", 0, "truecolor")
	}
	if c.Systemd {
		for _, name := range [...]string{"LISTEN_PID", "LISTEN_FDS", "LISTEN_FDNAMES"} {
			e.Clear(name)
		}
	}
	e.Set("TMUX", 0, c.Socket+","+strconv.Itoa(c.PID)+","+strconv.Itoa(id))
	return e
}
