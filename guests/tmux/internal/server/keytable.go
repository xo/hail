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

package server

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/xo/hail/guests/tmux/internal/cmdlang"
	"github.com/xo/hail/guests/tmux/internal/key"
)

// binding is a key with the commands that it runs.
type binding struct {
	key      key.Code
	table    string
	note     string
	hasNote  bool
	repeat   bool
	commands *cmdlang.List
}

// keyTable is a set of bindings.
type keyTable struct {
	name string
	// activity is when a client last changed to the table.
	activity time.Time
	// bindings are in the order of the key, as are defaults, which are the
	// ones from the start of the server.
	bindings, defaults []*binding
}

func searchBinding(list []*binding, k key.Code) (int, bool) {
	return slices.BinarySearchFunc(list, k&^key.MaskFlags, func(b *binding, k key.Code) int { return cmp.Compare(b.key, k) })
}

// find returns the binding of a key, or nil.
func (t *keyTable) find(k key.Code) *binding {
	if i, ok := searchBinding(t.bindings, k); ok {
		return t.bindings[i]
	}
	return nil
}

func (s *server) searchTable(name string) (int, bool) {
	return slices.BinarySearchFunc(s.tables, name, func(t *keyTable, name string) int { return strings.Compare(t.name, name) })
}

// keyTable returns the table with a name. Without create it can return nil.
func (s *server) keyTable(name string, create bool) *keyTable {
	i, ok := s.searchTable(name)
	if !ok {
		if !create {
			return nil
		}
		s.tables = slices.Insert(s.tables, i, &keyTable{name: name})
	}
	return s.tables[i]
}

// bind adds a binding. Without commands it changes the note and the repeat of
// one that exists.
func (s *server) bind(b binding) {
	t := s.keyTable(b.table, true)
	b.key &^= key.MaskFlags
	i, ok := searchBinding(t.bindings, b.key)
	if b.commands == nil {
		if ok {
			old := *t.bindings[i]
			if b.hasNote {
				old.note, old.hasNote = b.note, true
			}
			old.repeat = old.repeat || b.repeat
			t.bindings[i] = &old
		}
		return
	}
	if ok {
		t.bindings[i] = &b
	} else {
		t.bindings = slices.Insert(t.bindings, i, &b)
	}
}

func (s *server) unbind(table string, k key.Code) {
	t := s.keyTable(table, false)
	if t == nil {
		return
	}
	i, ok := searchBinding(t.bindings, k)
	if !ok {
		return
	}
	t.bindings = slices.Delete(slices.Clone(t.bindings), i, i+1)
	if len(t.bindings) == 0 && len(t.defaults) == 0 {
		s.dropTable(t)
	}
}

func (s *server) dropTable(t *keyTable) {
	s.tables = slices.DeleteFunc(s.tables, func(o *keyTable) bool { return o == t })
}

// resetKey gives a key its first binding again.
func (s *server) resetKey(table string, k key.Code) {
	t := s.keyTable(table, false)
	if t == nil {
		return
	}
	i, ok := searchBinding(t.bindings, k)
	if !ok {
		return
	}
	if j, ok := searchBinding(t.defaults, k); ok {
		t.bindings[i] = t.defaults[j]
	} else {
		s.unbind(table, k)
	}
}

func (s *server) removeTable(name string) {
	t := s.keyTable(name, false)
	if t == nil {
		return
	}
	s.dropTable(t)
	for _, c := range s.clients {
		if c.table == t {
			c.setTable("")
		}
	}
}

// startKeys queues the commands that make the first bindings.
func (s *server) startKeys() error {
	for _, text := range defaultKeys() {
		list, err := s.parser(nil).String(nil, text)
		if err != nil {
			return err //nolint:wrapcheck // a test runs all of them
		}
		s.queue.append(s.commandItems(list, nil))
	}
	s.queue.append(s.callback("default keys", func(*item) result {
		for _, t := range s.tables {
			t.defaults = slices.Clone(t.bindings)
		}
		return resultNormal
	}))
	return nil
}
