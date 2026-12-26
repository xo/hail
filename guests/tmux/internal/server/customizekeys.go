/*
 * Copyright (c) 2020 Nicholas Marriott <nicholas.marriott@gmail.com>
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
	"bytes"
	"fmt"
	"strings"

	"github.com/xo/hail/guests/tmux/internal/key"
	"github.com/xo/hail/guests/tmux/internal/options"
)

// This file has the keys of the mode of customize-mode, which change what it
// shows.

func (m *customizeMode) choose(c *client, k key.Code) {
	if m.isFirstMode() {
		m.key(c, nil, nil, k, nil)
	}
}

func (m *customizeMode) key(c *client, _ *session, _ *link, k key.Code, ev *key.MouseEvent) {
	var ended bool
	if m.editor != nil {
		ended = endsEditor(k)
	} else {
		left := m.tree.handleKey(c, k, ev)
		if m.tree.dead {
			return
		}
		ended = left.ended
		m.act(c, left.code)
	}
	if ended {
		m.pane.resetMode()
		return
	}
	m.tree.show()
	m.pane.drawWaiting(m.editor)
}

func (m *customizeMode) act(c *client, k key.Code) {
	it := m.tree.selected()
	switch k {
	case 'e':
		m.edit(c, it)
	case 'a':
		m.askArrayKey(c, it)
	case '\r', 's':
		switch it.kind {
		case customTitle:
			m.askNew(c, m.tree.currentItem().name)
		case customKey:
			m.changeKey(c, it)
		case customEnviron:
			m.askEnviron(c, it, false)
		case customOption:
			m.changeOption(c, it, false, true)
		}
		m.tree.rebuild()
	case 'w':
		if it.kind == customOption {
			m.changeOption(c, it, false, false)
			m.tree.rebuild()
		}
	case 'S', 'W':
		switch it.kind {
		case customEnviron:
			m.askEnviron(c, it, true)
			m.tree.rebuild()
		case customOption:
			m.changeOption(c, it, true, false)
			m.tree.rebuild()
		}
	case 'd':
		if it.kind == customKey || it.kind == customOption && it.arrayKey == "" {
			m.confirm(c, fmt.Sprintf("Reset %s to default? ", it.name), false, m.reset)
		}
	case 'D':
		if n := m.tree.countTagged(); n > 0 {
			m.confirm(c, fmt.Sprintf("Reset %d tagged to default? ", n), true, m.reset)
		}
	case 'u':
		if it.kind != customTitle {
			m.confirm(c, fmt.Sprintf("Unset %s? ", it.fullName()), false, m.unset)
		}
	case 'U':
		if n := m.tree.countTagged(); n > 0 {
			m.confirm(c, fmt.Sprintf("Unset %d tagged? ", n), true, m.unset)
		}
	case 'H':
		m.hideGlobal = !m.hideGlobal
		m.tree.rebuild()
	case 'C':
		m.hideDefault = !m.hideDefault
		m.tree.rebuild()
	}
}

// fullName returns the name of an item, with the key of an array.
func (it *customItem) fullName() string {
	if it.arrayKey != "" {
		return it.name + "[" + it.arrayKey + "]"
	}
	return it.name
}

// complain tells the user why a value is not good.
func complain(c *client, format string, args ...any) {
	c.showMessage(message{delay: -1, ignoreStyles: true}, format, args...)
}

// confirm asks before it changes the current item, or all with a tag.
func (m *customizeMode) confirm(c *client, label string, tagged bool, change func(customItem)) {
	m.tree.confirm(c, label, m.accept, func(*client) {
		if tagged {
			m.tree.eachTagged(false, change)
		} else {
			change(m.tree.selected())
		}
		m.tree.refresh()
	})
}

// ask opens a prompt for a value. The function set returns false when there is
// nothing new to show.
func (m *customizeMode) ask(c *client, label, input string, set func(c *client, text string) bool) {
	m.tree.ask(c, label, input, promptCommand, promptNoFormat, func(c *client, text string) {
		if set(c, text) {
			m.tree.refresh()
		}
	})
}

// askNew asks for a new item in the list with a title.
func (m *customizeMode) askNew(c *client, title string) {
	t := m.about()
	if !t.valid() {
		return
	}
	add := func(scope customScope, hook bool) {
		m.askNewOption(c, customItem{kind: customOption, scope: scope, set: m.optionsOf(scope, &t), hook: hook})
	}
	switch title {
	case "Server Options":
		add(customServer, false)
	case "Session Options":
		add(customSession, false)
	case "Window & Pane Options":
		add(customPane, false)
	case "Session Hooks":
		add(customSession, true)
	case "Window & Pane Hooks":
		add(customPane, true)
	case "Global Environment":
		m.askNewEnviron(c, customItem{kind: customEnviron, scope: customGlobalEnviron, env: m.srv.environ})
	case "Session Environment":
		m.askNewEnviron(c, customItem{kind: customEnviron, scope: customSessionEnviron, env: t.session.environ})
	default:
		if table, ok := strings.CutPrefix(title, customKeyTable); ok {
			m.askNewKey(c, table)
		}
	}
}

// cutWord splits a text at the first blanks. It returns false when a part is
// missing.
func cutWord(text string) (word, rest string, ok bool) {
	i := strings.IndexAny(text, " \t")
	if i <= 0 {
		return "", "", false
	}
	rest = strings.TrimLeft(text[i:], " \t")
	return text[:i], rest, rest != ""
}

func (m *customizeMode) askNewOption(c *client, it customItem) {
	what := "option"
	if it.hook {
		what = "hook"
	}
	m.ask(c, "New user "+what+": ", "@", func(c *client, text string) bool {
		if _, ok := m.check(&it); !ok || text == "" {
			return false
		}
		word, value, ok := cutWord(text)
		if !ok {
			complain(c, "User option must be @name value")
			return false
		}
		name, arrayKey, err := options.Match(word)
		if err != nil || name[0] != '@' || arrayKey != "" {
			complain(c, "User %s name must start with @", what)
			return false
		}
		it.set.SetText(name, value, false)
		if it.hook {
			m.srv.addHook(name)
		}
		m.srv.optionChanged(it.set, name)
		return true
	})
}

func (m *customizeMode) askNewEnviron(c *client, it customItem) {
	m.ask(c, "New environment: ", "", func(c *client, text string) bool {
		if _, ok := m.check(&it); !ok || text == "" {
			return false
		}
		if name, ok := strings.CutPrefix(text, "-"); ok {
			if name == "" || strings.Contains(name, "=") {
				complain(c, "Bad environment variable: %s", text)
				return false
			}
			it.env.Clear(name)
			return true
		}
		name, value, ok := strings.Cut(text, "=")
		if !ok || name == "" {
			complain(c, "Environment variable must be NAME=value")
			return false
		}
		it.env.Set(name, 0, value)
		return true
	})
}

func (m *customizeMode) askNewKey(c *client, table string) {
	m.ask(c, "New key in "+table+": ", "", func(c *client, text string) bool {
		if text == "" {
			return false
		}
		word, command, ok := cutWord(text)
		if !ok {
			complain(c, "Key binding must be key command")
			return false
		}
		k, ok := m.srv.parseKey(word)
		if !ok {
			complain(c, "Unknown key: %s", word)
			return false
		}
		list, err := m.srv.parser(nil).String(nil, command)
		if err != nil {
			complain(c, "%s", upperFirst(err.Error()))
			return false
		}
		m.srv.bind(binding{table: table, key: k, commands: list})
		return true
	})
}

func (m *customizeMode) askEnviron(c *client, it customItem, global bool) {
	t, ok := m.check(&it)
	if !ok {
		return
	}
	v, ok := it.env.Find(it.name)
	if !ok {
		return
	}
	if global {
		it.scope, it.env = customGlobalEnviron, m.srv.environ
	}
	it.flags = v.Flags
	label := "(" + it.name + scopeLabel(it.scope, &t) + ") "
	m.ask(c, label, v.Value, func(_ *client, text string) bool {
		if _, ok := m.check(&it); !ok {
			return false
		}
		it.setEnviron(text)
		return true
	})
}

// setEnviron gives a variable a value. It keeps the flags.
func (it *customItem) setEnviron(value string) {
	flags := it.flags
	if v, ok := it.env.Find(it.name); ok {
		flags = v.Flags
	}
	it.env.Set(it.name, flags, value)
}

// scopeLabel returns the place of an option or a variable for a prompt.
func scopeLabel(scope customScope, t *target) string {
	if text := scopeText(scope, t); text != "" {
		return ", for " + text
	}
	if scope == customServer {
		return ""
	}
	return ", global"
}

// scopeFor returns the scope that a key changes, for an option that shows with
// a scope.
func scopeFor(scope customScope, global, pane bool) customScope {
	switch scope {
	case customGlobalSession, customSession:
		if global {
			return customGlobalSession
		}
		return customSession
	case customGlobalWindow, customWindow, customPane:
		switch {
		case global:
			return customGlobalWindow
		case pane:
			return customPane
		}
		return customWindow
	}
	return scope
}

// changeOption changes a flag or a choice to its next value, and asks for the
// value of another option.
func (m *customizeMode) changeOption(c *client, it customItem, global, pane bool) {
	o, t := m.option(&it)
	if o == nil {
		return
	}
	def, name := o.Definition(), it.name
	if def != nil && def.Scope&options.ScopePane == 0 {
		pane = false
	}
	if !o.IsArray() {
		if scope := scopeFor(it.scope, global, pane); scope != it.scope {
			it.scope, it.set = scope, m.optionsOf(scope, &t)
		}
	}
	if def != nil {
		switch n := it.set.Number; def.Type {
		case options.TypeFlag:
			it.set.SetNumber(name, 1-min(n(name), 1))
			m.srv.optionChanged(it.set, name)
			return
		case options.TypeChoice:
			it.set.SetNumber(name, (n(name)+1)%int64(len(def.Choices)))
			m.srv.optionChanged(it.set, name)
			return
		}
	}
	label := it.fullName()
	if o.IsArray() && it.arrayKey == "" {
		label += "[+]"
	}
	label = "(" + label + scopeLabel(it.scope, &t) + ") "
	m.ask(c, label, o.Format(it.arrayKey, false), func(c *client, text string) bool {
		if text == "" {
			return false
		}
		return m.setOption(c, &it, text)
	})
}

// setOption gives an option a value from a text. A client gets a message when
// the value is not good. It returns false when nothing changed.
func (m *customizeMode) setOption(c *client, it *customItem, text string) bool {
	o, _ := m.option(it)
	if o == nil {
		return false
	}
	var err error
	if o.IsArray() {
		k := it.arrayKey
		if k == "" {
			k = o.FreeKey()
		}
		err = o.SetItem(k, text, false)
	} else {
		err = it.set.Parse(o.Definition(), it.name, text, true, false)
	}
	if err != nil {
		if c != nil {
			complain(c, "%s", upperFirst(err.Error()))
		}
		return false
	}
	if it.hook && it.name[0] == '@' {
		m.srv.addHook(it.name)
	}
	m.srv.optionChanged(it.set, it.name)
	return true
}

func (m *customizeMode) askArrayKey(c *client, it customItem) {
	if it.kind != customOption || it.arrayKey == "" {
		return
	}
	if _, ok := m.check(&it); !ok {
		return
	}
	m.ask(c, "("+it.fullName()+") ", it.arrayKey, func(c *client, text string) bool {
		o, _ := m.option(&it)
		if o == nil || text == "" {
			return false
		}
		if _, ok := o.Item(text); ok {
			return false
		}
		if err := o.SetItem(text, o.Format(it.arrayKey, false), false); err != nil {
			complain(c, "%s", upperFirst(err.Error()))
			return false
		}
		_ = o.RemoveItem(it.arrayKey) // C tmux ignores the error too
		m.srv.optionChanged(it.set, it.name)
		return true
	})
}

// updateBinding changes a key. The binding is a new one, because the table can
// share the old one with its defaults.
func (m *customizeMode) updateBinding(it *customItem, change func(b *binding)) bool {
	t, b := m.binding(it)
	if b == nil {
		return false
	}
	b2 := *b
	change(&b2)
	i, _ := searchBinding(t.bindings, b.key)
	t.bindings[i] = &b2
	return true
}

// changeKey changes the part of a key that the current line shows.
func (m *customizeMode) changeKey(c *client, it customItem) {
	_, b := m.binding(&it)
	if b == nil {
		return
	}
	label := "(" + it.name + ") "
	switch m.tree.currentItem().name {
	case "Repeat":
		m.updateBinding(&it, func(b *binding) { b.repeat = !b.repeat })
	case "Command":
		m.ask(c, label, b.commandText(), func(c *client, text string) bool {
			return text != "" && m.setCommand(c, &it, text)
		})
	case "Note":
		m.ask(c, label, b.note, func(_ *client, text string) bool {
			return text != "" && m.updateBinding(&it, func(b *binding) { b.note, b.hasNote = text, true })
		})
	}
}

// setCommand gives a key its commands from a text. A client gets a message when
// the text is not good.
func (m *customizeMode) setCommand(c *client, it *customItem, text string) bool {
	if _, b := m.binding(it); b == nil {
		return false
	}
	list, err := m.srv.parser(nil).String(nil, text)
	if err != nil {
		if c != nil {
			complain(c, "%s", upperFirst(err.Error()))
		}
		return false
	}
	return m.updateBinding(it, func(b *binding) { b.commands = list })
}

// leave moves the cursor up when an item goes away at the cursor.
func (m *customizeMode) leave(it customItem) {
	if m.tree.isSelected(it) {
		m.tree.up(false)
	}
}

// unset removes an item. An option of a global set takes its default.
func (m *customizeMode) unset(it customItem) {
	switch it.kind {
	case customKey:
		if t, b := m.binding(&it); b != nil {
			m.leave(it)
			m.srv.unbind(t.name, b.key)
		}
	case customEnviron:
		if _, ok := m.check(&it); !ok {
			return
		}
		if _, ok := it.env.Find(it.name); ok {
			m.leave(it)
			it.env.Unset(it.name)
		}
	case customOption:
		o, _ := m.option(&it)
		if o == nil {
			return
		}
		if it.arrayKey != "" {
			m.leave(it)
		}
		set := o.Owner()
		if m.removeOption(o, it.arrayKey) {
			m.srv.optionChanged(set, it.name)
		}
	}
}

// removeOption removes an option with its monitor, or an item of an array.
func (m *customizeMode) removeOption(o *options.Entry, arrayKey string) bool {
	set, name := o.Owner(), o.Name()
	if o.Remove(arrayKey) != nil {
		return false
	}
	if set.Local(name) == nil {
		m.srv.dropMonitor(set, name)
	}
	return true
}

// reset gives an item its default. An option goes away in the sets of the
// session, the window and the pane.
func (m *customizeMode) reset(it customItem) {
	switch it.kind {
	case customKey:
		t, b := m.binding(&it)
		if b == nil {
			return
		}
		i, ok := searchBinding(t.defaults, b.key)
		// A key with the commands of the default keeps its own note, as in C
		// tmux.
		if ok && t.defaults[i].commands == b.commands {
			return
		}
		if !ok {
			m.leave(it)
		}
		m.srv.resetKey(t.name, b.key)
	case customOption:
		if _, ok := m.check(&it); !ok || it.arrayKey != "" {
			return
		}
		var changed *options.Set
		for set := it.set; set != nil; set = set.Parent() {
			if o := set.Local(it.name); o != nil {
				m.removeOption(o, "")
				changed = set
			}
		}
		if changed != nil {
			m.srv.optionChanged(changed, it.name)
		}
	}
}

// canEdit reports whether an editor can change an option.
func canEdit(o *options.Entry) bool {
	def := o.Definition()
	return def == nil || def.Type != options.TypeFlag && def.Type != options.TypeChoice
}

// edit opens an editor with the value of an item.
func (m *customizeMode) edit(c *client, it customItem) {
	var value string
	var set func(text string) bool
	switch it.kind {
	case customOption:
		o, _ := m.option(&it)
		if o == nil || !canEdit(o) {
			return
		}
		value = o.Format(it.arrayKey, false)
		set = func(text string) bool {
			// An option that cannot change now is no fault.
			if o, _ := m.option(&it); o == nil || !canEdit(o) {
				return true
			}
			return m.setOption(nil, &it, text)
		}
	case customKey:
		_, b := m.binding(&it)
		if b == nil {
			return
		}
		switch m.tree.currentItem().name {
		case "Command":
			value = b.commandText()
			set = func(text string) bool { return m.setCommand(nil, &it, text) }
		case "Note":
			value = b.note
			set = func(text string) bool {
				return m.updateBinding(&it, func(b *binding) { b.note, b.hasNote = text, text != "" })
			}
		default:
			return
		}
	case customEnviron:
		if _, ok := m.check(&it); !ok {
			return
		}
		v, ok := it.env.Find(it.name)
		if !ok || v.Cleared {
			return
		}
		value = v.Value
		set = func(text string) bool {
			if _, ok := m.check(&it); !ok {
				return false
			}
			it.setEnviron(text)
			return true
		}
	default:
		return
	}
	if value == "" {
		value = "\n"
	}
	m.editor = c.startEditor([]byte(value), "", func(text []byte, _ bool) {
		m.editor = nil
		if len(text) == 0 || !m.isFirstMode() {
			return
		}
		text, _, _ = bytes.Cut(bytes.TrimSuffix(text, []byte{'\n'}), []byte{0})
		if set(string(text)) {
			m.tree.refresh()
		}
	})
}
