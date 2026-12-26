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

// This file translates the loops of format.c of tmux (D107).

package format

import (
	"strconv"
	"strings"

	"github.com/xo/hail/guests/tmux/internal/environ"
	"github.com/xo/hail/guests/tmux/internal/options"
)

// inside expands a text with the variables of another tree.
func (s *state) inside(t *Tree, text string) string {
	next := *s
	next.tree = t
	return next.expand(text)
}

// child gives a new tree its variables and the flags of this one.
func (s *state) child(open func(func(*Tree)) *Tree, setup func(*Tree)) *Tree {
	t := open(setup)
	if t == nil {
		t = s.tree.engine.New(nil, 0)
		t.Print = s.tree.Print
		setup(t)
	}
	t.Flags |= s.tree.Flags
	return t
}

// loopObjects expands a text for each object of a kind. After a comma, the text
// can have another part for the current object.
func (s *state) loopObjects(kind Kind, sort Sort, text string) (string, bool) {
	children, ok := s.tree.Source.Children(kind, sort)
	name := [...]string{Sessions: "session", Windows: "window", Panes: "pane", Clients: "client"}[kind]
	if !ok && kind == Windows {
		s.log("window loop but no session")
		return "", false
	}
	if !ok && kind == Panes {
		s.log("pane loop but no window")
		return "", false
	}

	all, current := text, text
	if kind != Clients {
		if left, right, ok := s.choose(text); ok {
			all, current = left, right
		}
	}
	var out []byte
	for i := range children {
		c := &children[i]
		s.log("%s loop: %s", name, c.Name)
		use := all
		if c.Current {
			use = current
		}
		t := s.child(c.Tree, func(t *Tree) {
			t.Add("loop_index", strconv.Itoa(i))
			t.Add("loop_last_flag", flag(i == len(children)-1))
			if kind == Windows {
				addNeighbours(t, children, i)
			}
		})
		out = append(out, s.inside(t, use)...)
	}
	return string(out), true
}

// addNeighbours adds what a window can read about the ones before and after it.
func addNeighbours(t *Tree, children []Child, i int) {
	t.Add("window_after_active", flag(i > 0 && children[i-1].Current))
	t.Add("window_before_active", flag(i+1 < len(children) && children[i+1].Current))
	add := func(i int, prefix string) {
		if i >= 0 && i < len(children) && children[i].Neighbour != nil {
			children[i].Neighbour(func(name, value string) { t.Add(prefix+name, value) })
		}
	}
	add(i+1, "next_")
	add(i-1, "prev_")
}

// optionSet returns the set that the letters of the modifier O name.
func (s *state) optionSet(letters string) *options.Set {
	if letters == "" {
		letters = "s"
	}
	has := func(c string) bool { return strings.Contains(letters, c) }
	source, global := s.tree.Source, has("g")
	switch {
	case has("v"):
		return source.Options(ServerOptions)
	case has("w") && global:
		return source.Options(GlobalWindowOptions)
	case has("w"):
		return source.Options(WindowOptions)
	case has("s") && !global:
		return source.Options(SessionOptions)
	case has("s"):
		return source.Options(GlobalSessionOptions)
	case has("p") && global:
		// There are no global options of a pane.
		return nil
	case has("p"):
		return source.Options(PaneOptions)
	case global:
		return source.Options(GlobalSessionOptions)
	}
	return nil
}

// loopOptions expands a text for each option of a set, and for each item of an
// array.
func (s *state) loopOptions(text, letters string) string {
	set := s.optionSet(letters)
	if set == nil {
		return ""
	}
	type item struct {
		option      *options.Entry
		key         string
		first, last bool
		count       int
	}
	var items []item
	for o := range set.Entries() {
		start := len(items)
		if !o.IsArray() || o.Len() == 0 {
			// An array without items is one item, and C calls it both the first
			// and the last.
			items = append(items, item{option: o, first: o.IsArray(), last: o.IsArray()})
			continue
		}
		for key := range o.Items() {
			items = append(items, item{option: o, key: key, first: len(items) == start, count: o.Len()})
		}
		items[len(items)-1].last = true
	}

	var out []byte
	for i, it := range items {
		def, name := it.option.Definition(), it.option.Name()
		if it.count > 0 {
			s.log("option loop: %s[%s]", name, it.key)
		} else {
			s.log("option loop: %s", name)
		}
		t := s.child(s.tree.Source.Same, func(t *Tree) {
			t.Add("option_name", name)
			t.Add("option_value", it.option.Format(it.key, false))
			t.Add("option_is_array", flag(it.option.IsArray()))
			t.Add("option_array_key", it.key)
			t.Add("option_array_index", it.key)
			t.Add("option_array_first", flag(it.first))
			t.Add("option_array_last", flag(it.last))
			t.Add("option_array_count", strconv.Itoa(it.count))
			t.Add("option_is_hook", flag(def != nil && def.Flags&options.IsHook != 0))
			t.Add("option_is_user", flag(def == nil))
			t.Add("loop_last_flag", flag(i == len(items)-1))
			t.Add("loop_index", strconv.Itoa(i))
		})
		out = append(out, s.inside(t, text)...)
	}
	return string(out)
}

// loopEnviron expands a text for each variable of an environment.
func (s *state) loopEnviron(text, letters string) string {
	var env *environ.Env
	switch letters {
	case "", "s":
		env = s.tree.Source.Environ(SessionEnviron)
	case "g":
		env = s.tree.Source.Environ(GlobalEnviron)
	case "c":
		env = s.tree.Source.Environ(CommandClientEnviron)
	}
	if env == nil {
		return ""
	}
	var out []byte
	i := 0
	for e := range env.All() {
		s.log("environment loop: %s", e.Name)
		t := s.child(s.tree.Source.Same, func(t *Tree) {
			t.Add("environ_name", e.Name)
			t.Add("environ_value", e.Value)
			t.Add("environ_hidden", flag(e.Flags&environ.Hidden != 0))
			t.Add("environ_removed", flag(e.Cleared))
			t.Add("loop_last_flag", flag(i == env.Len()-1))
			t.Add("loop_index", strconv.Itoa(i))
		})
		out = append(out, s.inside(t, text)...)
		i++
	}
	return string(out)
}
