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
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/xo/hail/guests/tmux/internal/cmdlang"
	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/environ"
	"github.com/xo/hail/guests/tmux/internal/format"
	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/key"
	"github.com/xo/hail/guests/tmux/internal/options"
	"github.com/xo/hail/guests/tmux/internal/screen"
)

const (
	customModeName = "options-mode"

	customDefaultFormat = "#{?is_option," +
		"#{?option_is_global,,#[reverse](#{option_scope})#[default] }" +
		"#[fg=themelightgrey]#[ignore]#{option_value}" +
		"#{?option_unit, #{option_unit},}" +
		"," +
		"#{?is_environment," +
		"#[fg=themelightgrey]#[ignore]#{environment_value}" +
		"," +
		"#{key}" +
		"}" +
		"}"

	customValueStyle = "#[fg=themelightgrey]#[ignore]"
	customKeyTable   = "Key Table - "
)

// customKind is the kind of an item. A title has the kind customTitle.
type customKind uint8

const (
	customTitle customKind = iota
	customOption
	customKey
	customEnviron
)

// customScope is the place of an option or of a variable.
type customScope uint8

const (
	customNone customScope = iota
	customServer
	customGlobalSession
	customSession
	customGlobalWindow
	customWindow
	customPane
	customGlobalEnviron
	customSessionEnviron
)

// customItem names an option, an item of an array, a key or a variable. The
// zero value stands for a title.
type customItem struct {
	kind  customKind
	scope customScope
	// hook is set for an option in one of the lists of hooks.
	hook bool
	// name is the name of the option, the variable or the key.
	name string
	// set and arrayKey are for an option, env and flags for a variable, and
	// table and key for a key.
	set      *options.Set
	arrayKey string
	env      *environ.Env
	flags    environ.Flags
	table    string
	key      key.Code
}

// customTag finds an item again. An option of the table has the same tag in
// each scope, so set is only for the others. part is the number of the line
// below a key.
type customTag struct {
	kind     customKind
	set      *options.Set
	env      *environ.Env
	name     string
	arrayKey string
	key      key.Code
	part     int
}

// customizeMode shows the options, the hooks, the environment and the keys, and
// changes them.
type customizeMode struct {
	modeBase
	srv  *server
	tree *tree[customItem]
	from target

	format                  string
	hideGlobal, hideDefault bool
	accept                  bool

	// editor changes a value while the mode waits, or is nil.
	editor *editor
}

func (it *item) cmdCustomizeMode(args *cmdlang.Args) result {
	return it.openListMode(it.target.pane, &customizeMode{modeBase: modeBase{name: customModeName}}, args)
}

func customMenu() []menuItem {
	return []menuItem{
		{name: "Select", key: '\r'},
		{name: "Edit", key: 'e'},
		{name: "Expand", key: key.Right},
		{},
		{name: "Tag", key: 't'},
		{name: "Tag All", key: key.C0DC4}, // it does nothing, as in treeMenu
		{name: "Tag None", key: 'T'},
		{},
		{name: "Changed Only", key: 'C'},
		{},
		{name: "Cancel", key: 'q'},
	}
}

func customHelp() []treeHelp {
	return []treeHelp{
		{"Enter, s", "Set %1 value"},
		{"S", "Set global %1 value"},
		{"w", "Set window %1 value"},
		{"d", "Set to default value"},
		{"D", "Set tagged %1s to default value"},
		{"u", "Unset an %1"},
		{"U", "Unset tagged %1s"},
		{"a", "Change array key"},
		{"e", "Open %1 value in editor"},
		{"f", "Enter a filter"},
		{"C", "Toggle only changed items"},
		{"v", "Toggle information"},
	}
}

func (m *customizeMode) start(_ *item, t *target, args *cmdlang.Args) *screen.Screen {
	m.srv, m.from = m.pane.srv(), noTarget(0).copyOf(*t)
	m.format = flagOr(args, 'F', customDefaultFormat)
	m.accept = args.Has('y')
	m.tree = newTree(m.pane, treeConfig[customItem]{
		args: args, build: m.build, draw: m.drawPreview, choose: m.choose,
		menu: customMenu(), help: customHelp(), helpWidth: 52, noun: "item", previewHeight: 12,
	})
	m.tree.start()
	return m.tree.screen
}

func (m *customizeMode) free() {
	m.editor.cancel()
	m.tree.free()
}

func (m *customizeMode) resize(width, height int) { m.tree.resize(width, height) }
func (m *customizeMode) update()                  { m.pane.drawWaiting(m.editor) }

// about returns the target that the mode shows the options of.
func (m *customizeMode) about() target {
	if m.from.valid() {
		return m.from
	}
	return targetOfPane(m.pane, 0)
}

func (m *customizeMode) optionsOf(scope customScope, t *target) *options.Set {
	switch scope {
	case customServer:
		return m.srv.options
	case customGlobalSession:
		return m.srv.sessionOptions
	case customSession:
		return t.session.options
	case customGlobalWindow:
		return m.srv.windowOptions
	case customWindow:
		return t.window.options
	case customPane:
		return t.pane.options
	}
	return nil
}

func (m *customizeMode) environOf(scope customScope, t *target) *environ.Env {
	switch scope {
	case customGlobalEnviron:
		return m.srv.environ
	case customSessionEnviron:
		return t.session.environ
	}
	return nil
}

// check reports whether the set or the environment of an item is still one of
// the target, which it returns.
func (m *customizeMode) check(it *customItem) (target, bool) {
	t := m.about()
	if !t.valid() {
		return t, false
	}
	if it.kind == customEnviron {
		return t, it.env == m.environOf(it.scope, &t)
	}
	return t, it.set == m.optionsOf(it.scope, &t)
}

// option returns the option of an item, or nil when it is gone.
func (m *customizeMode) option(it *customItem) (*options.Entry, target) {
	if t, ok := m.check(it); ok && it.kind == customOption {
		return it.set.Get(it.name), t
	}
	return nil, noTarget(0)
}

func (m *customizeMode) binding(it *customItem) (*keyTable, *binding) {
	if t := m.srv.keyTable(it.table, false); t != nil {
		if b := t.find(it.key); b != nil {
			return t, b
		}
	}
	return nil, nil
}

func scopeText(scope customScope, t *target) string {
	switch scope {
	case customPane:
		return fmt.Sprintf("pane %d", t.pane.index())
	case customSession, customSessionEnviron:
		return "session " + t.session.name
	case customWindow:
		return fmt.Sprintf("window %d", t.link.index)
	}
	return ""
}

func isGlobalScope(scope customScope) bool {
	return scope == customServer || scope == customGlobalSession || scope == customGlobalWindow
}

// hookKind says what kind of hook an option is.
type hookKind struct{ table, monitor, user bool }

func (h hookKind) any() bool { return h.table || h.monitor || h.user }

func (s *server) monitorOf(o *options.Entry) *hookMonitor {
	return s.hookMonitors[monitorKey{o.Owner(), o.Name()}]
}

func (s *server) hookKindOf(o *options.Entry) hookKind {
	def, name := o.Definition(), o.Name()
	return hookKind{
		table:   def != nil && def.Flags&options.IsHook != 0,
		monitor: s.monitorOf(o) != nil,
		user:    name[0] == '@' && s.hooks[name],
	}
}

// customSource is a set of options with its scope.
type customSource struct {
	scope customScope
	set   *options.Set
}

func (m *customizeMode) newFormats(t *target) *formats {
	ft := m.srv.newFormats(nil, nil, 0)
	ft.defaults(nil, t.session, t.link, t.pane)
	return ft
}

func (m *customizeMode) build() any {
	t, s := m.about(), m.srv
	if !t.valid() {
		return nil
	}
	ft := m.newFormats(&t)
	ft.add("is_option", "1")
	ft.add("is_key", "0")
	ft.add("is_environment", "0")
	server := []customSource{{customServer, s.options}}
	session := []customSource{{customGlobalSession, s.sessionOptions}, {customSession, t.session.options}}
	window := []customSource{
		{customGlobalWindow, s.windowOptions}, {customWindow, t.window.options}, {customPane, t.pane.options},
	}
	m.buildOptions("Server Options", server, false, ft, &t)
	m.buildOptions("Session Options", session, false, ft, &t)
	m.buildOptions("Window & Pane Options", window, false, ft, &t)
	m.buildOptions("Session Hooks", session, true, ft, &t)
	m.buildOptions("Window & Pane Hooks", window, true, ft, &t)
	m.buildEnviron("Global Environment", customGlobalEnviron, ft, &t)
	m.buildEnviron("Session Environment", customSessionEnviron, ft, &t)
	for _, table := range s.tables {
		if len(table.bindings) > 0 {
			m.buildKeys(table, &t)
		}
	}
	return nil
}

func (m *customizeMode) addTitle(name string) *treeItem[customItem] {
	top := m.tree.add(nil, customItem{}, customTag{name: name}, name, false)
	top.noTag = true
	return top
}

// buildOptions adds a list of options. The names come from the first source,
// and the values from the last that has them. Each source can have options of
// the user, and these come first.
func (m *customizeMode) buildOptions(title string, from []customSource, hooks bool, ft *formats, t *target) {
	top, count := m.addTitle(title), 0
	add := func(name string) {
		o := from[len(from)-1].set.Get(name)
		if o == nil {
			return
		}
		it := customItem{kind: customOption, hook: hooks, scope: from[0].scope, set: o.Owner(), name: name}
		for _, src := range from {
			if src.set == it.set {
				it.scope = src.scope
			}
		}
		if m.addOption(top, it, o, ft, t) {
			count++
		}
	}
	var names []string
	for _, src := range from {
		for o := range src.set.Entries() {
			if name := o.Name(); name[0] == '@' && !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
	}
	for o := range from[0].set.Entries() {
		if name := o.Name(); name[0] != '@' {
			names = append(names, name)
		}
	}
	for _, name := range names {
		add(name)
	}
	if m.hideDefault && count == 0 {
		m.tree.remove(top)
	}
}

func (m *customizeMode) isChanged(o *options.Entry, arrayKey string) bool {
	return m.srv.hookKindOf(o).monitor || o.Changed(arrayKey)
}

func (m *customizeMode) addOption(top *treeItem[customItem], it customItem, o *options.Entry, ft *formats, t *target) bool {
	kind, global := m.srv.hookKindOf(o), isGlobalScope(it.scope)
	if kind.any() != it.hook || m.hideGlobal && global || m.hideDefault && !m.isChanged(o, "") {
		return false
	}
	def, array := o.Definition(), o.IsArray()
	ft.add("option_name", it.name)
	ft.add("option_is_global", flagText(global))
	ft.add("option_is_array", flagText(array))
	ft.add("option_is_hook", flagText(kind.table))
	ft.add("option_is_monitor", flagText(kind.monitor))
	ft.add("option_scope", scopeText(it.scope, t))
	unit, monitor := "", ""
	if def != nil {
		unit = def.Unit
	}
	if kind.monitor {
		monitor = m.srv.monitorText(o)
	}
	ft.add("option_unit", unit)
	ft.add("option_monitor", monitor)
	if !array {
		ft.add("option_value", o.Format("", false))
	}
	if !m.tree.keeps(ft) {
		return false
	}
	tag := customTag{kind: customOption, name: it.name}
	if def == nil {
		tag.set = it.set
	}
	row := m.tree.add(top, it, tag, it.name, false)
	if !array {
		row.setText(ft.expand(m.format))
		return true
	}
	for k := range o.Items() {
		if m.hideDefault && !m.isChanged(o, k) {
			continue
		}
		name := it.name + "[" + k + "]"
		ft.add("option_name", name)
		ft.add("option_value", o.Format(k, false))
		child := it
		child.arrayKey = k
		tag := customTag{kind: customOption, set: it.set, name: it.name, arrayKey: k}
		m.tree.add(row, child, tag, name, true).setText(ft.expand(m.format))
	}
	return true
}

// monitorText returns what a hook watches, with its name.
func (s *server) monitorText(o *options.Entry) string {
	return o.Name() + ":" + s.monitorOf(o).String()
}

func (b *binding) commandText() string { return b.commands.Print(0) }

func isBindingChanged(t *keyTable, b *binding) bool {
	i, ok := searchBinding(t.defaults, b.key)
	if !ok {
		return true
	}
	d := t.defaults[i]
	return b.repeat != d.repeat || b.hasNote != d.hasNote || b.note != d.note || b.commandText() != d.commandText()
}

func (m *customizeMode) buildKeys(table *keyTable, t *target) {
	top, count := m.addTitle(customKeyTable+table.name), 0
	ft := m.newFormats(t)
	ft.add("is_option", "0")
	ft.add("is_key", "1")
	ft.add("is_environment", "0")
	for _, b := range table.bindings {
		if m.hideDefault && !isBindingChanged(table, b) {
			continue
		}
		it := customItem{kind: customKey, table: table.name, key: b.key, name: b.key.Text(keyChars{m.srv.chars}, false)}
		ft.add("key", it.name)
		if b.hasNote {
			// A key without a note keeps the one of the key before, as in C
			// tmux.
			ft.add("key_note", b.note)
		}
		if !m.tree.keeps(ft) {
			continue
		}
		tag := customTag{kind: customKey, name: table.name, key: b.key}
		row := m.tree.add(top, it, tag, ft.expand(m.format), false)
		line := func(name, text string) {
			tag.part++
			child := m.tree.add(row, it, tag, name, true)
			child.setText(text)
			child.asParent, child.noTag = true, true
		}
		note := ""
		if b.hasNote {
			note = customValueStyle + b.note
		}
		line("Command", customValueStyle+b.commandText())
		line("Note", note)
		line("Repeat", customValueStyle+onOff(b.repeat))
		count++
	}
	if m.hideDefault && count == 0 {
		m.tree.remove(top)
	}
}

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

func (m *customizeMode) buildEnviron(title string, scope customScope, ft *formats, t *target) {
	if m.hideDefault {
		return
	}
	top, env := m.addTitle(title), m.environOf(scope, t)
	ft.add("is_option", "0")
	ft.add("is_key", "0")
	ft.add("is_environment", "1")
	ft.add("environment_is_global", flagText(scope == customGlobalEnviron))
	ft.add("environment_scope", scopeText(scope, t))
	for v := range env.All() {
		ft.add("environment_name", v.Name)
		ft.add("environment_hidden", flagText(v.Flags&environ.Hidden != 0))
		ft.add("environment_removed", flagText(v.Cleared))
		ft.add("environment_value", v.Value)
		if !m.tree.keeps(ft) {
			continue
		}
		it := customItem{kind: customEnviron, scope: scope, env: env, flags: v.Flags, name: v.Name}
		tag := customTag{kind: customEnviron, env: env, name: v.Name}
		if v.Cleared {
			m.tree.add(top, it, tag, "-"+v.Name, false)
		} else {
			m.tree.add(top, it, tag, v.Name, false).setText(ft.expand(m.format))
		}
	}
}

// customText writes the preview of an item: texts one below the other, until
// the area is full.
type customText struct {
	w                   *screen.Writer
	x, y, width, height int
	full                bool
}

func (d *customText) left() int { return d.height - (d.w.Screen().Y - d.y) }

func (d *customText) put(c *grid.Cell, more bool, text string) {
	if !d.full {
		d.full = !d.w.Text(d.x, d.width, d.left(), more, c, text)
	}
}

func (d *customText) text(format string, args ...any) {
	c := grid.DefaultCell()
	d.put(&c, false, fmt.Sprintf(format, args...))
}

func (d *customText) value(label, value string) {
	if d.left() <= 0 {
		d.full = true
	}
	c := grid.DefaultCell()
	d.put(&c, true, label)
	if d.left() <= 0 {
		d.full = true
	}
	c.FG = colour.ThemeLightGrey | colour.FlagTheme
	d.put(&c, false, value)
}

// example writes a word in the style of an option.
func (d *customText) example(label string, c grid.Cell) {
	base := grid.DefaultCell()
	d.put(&base, true, label)
	d.put(&c, false, "EXAMPLE")
}

// skip leaves a line empty. The area is full when less than least lines are
// left then.
func (d *customText) skip(least int) {
	if !d.full {
		d.w.MoveCursor(d.x, d.w.Screen().Y+1, false)
		d.full = d.left() < least
	}
}

func (m *customizeMode) drawPreview(w *screen.Writer, it customItem, width, height int) {
	d := &customText{w: w, x: w.Screen().X, y: w.Screen().Y, width: width, height: height}
	switch it.kind {
	case customKey:
		m.drawKey(d, &it)
	case customEnviron:
		m.drawEnviron(d, &it)
	case customOption:
		m.drawOption(d, &it)
	}
}

func (m *customizeMode) drawKey(d *customText, it *customItem) {
	t, b := m.binding(it)
	if b == nil {
		return
	}
	note := b.note
	if !b.hasNote {
		note = "There is no note for this key."
	}
	if note != "" && !strings.HasSuffix(note, ".") {
		note += "."
	}
	d.text("%s", note)
	d.skip(2)
	d.text("This key is in the %s table.", t.name)
	d.value("Repeat: ", onOff(b.repeat))
	d.skip(2)
	command := b.commandText()
	d.value("Command: ", command)
	if i, ok := searchBinding(t.defaults, b.key); ok {
		if text := t.defaults[i].commandText(); text != command {
			d.value("The default is: ", text)
		}
	}
}

func (m *customizeMode) drawEnviron(d *customText, it *customItem) {
	if _, ok := m.check(it); !ok {
		return
	}
	v, ok := it.env.Find(it.name)
	if !ok {
		return
	}
	where := "session"
	if it.scope == customGlobalEnviron {
		where = "global"
	}
	d.text("This is a %s environment variable.", where)
	if v.Flags&environ.Hidden != 0 {
		d.text("This variable is hidden.")
	}
	d.skip(2)
	if v.Cleared {
		d.text("Variable is removed.")
	} else {
		d.value("Variable value: ", v.Value)
	}
	if it.scope != customSessionEnviron {
		return
	}
	switch v, ok := m.srv.environ.Find(it.name); {
	case !ok:
	case v.Cleared:
		d.text("Global variable is removed.")
	default:
		d.value("Global value: ", v.Value)
	}
}

func optionAbout(def *options.Definition, kind hookKind) string {
	switch {
	case def != nil && def.Text != "":
		return def.Text
	case kind.monitor:
		return "This hook runs when a monitor changes."
	case kind.user:
		return "This hook doesn't have a description."
	}
	return "This option doesn't have a description."
}

func optionPlace(def *options.Definition, kind hookKind) string {
	const both = options.ScopeWindow | options.ScopePane
	where := "server"
	switch {
	case def == nil:
		where = "user"
	case def.Scope&both == both:
		where = "window and pane"
	case def.Scope&options.ScopeWindow != 0:
		where = "window"
	case def.Scope&options.ScopeSession != 0:
		where = "session"
	}
	switch {
	case kind.monitor:
		return "This is a monitor hook."
	case kind.user:
		return "This is a user hook."
	case kind.table:
		return "This is a " + where + " hook."
	}
	return "This is a " + where + " option."
}

func (m *customizeMode) drawOption(d *customText, it *customItem) {
	o, t := m.option(it)
	if o == nil {
		return
	}
	def, kind := o.Definition(), m.srv.hookKindOf(o)
	d.text("%s", optionAbout(def, kind))
	d.skip(2)
	d.text("%s", optionPlace(def, kind))
	if kind.monitor {
		d.value("Monitor: ", m.srv.monitorText(o))
	}
	if o.IsArray() {
		switch {
		case kind.table && it.arrayKey == "":
			d.text("This is an array hook.")
			m.drawFired(d, o)
		case kind.table:
		case it.arrayKey != "":
			d.text("This is an array option, key %s.", it.arrayKey)
		default:
			d.text("This is an array option.")
		}
		if it.arrayKey == "" {
			return
		}
	}
	d.skip(2)
	m.drawValue(d, it, o, kind, &t)
	if d.skip(1); !o.IsArray() {
		m.drawParents(d, it, o, &t)
	}
}

// drawFired writes how often a hook ran.
func (m *customizeMode) drawFired(d *customText, o *options.Entry) {
	n, last := o.Fired()
	count := int(n)
	if monitor := m.srv.monitorOf(o); monitor != nil {
		count, last = monitor.fired()
	}
	if last.IsZero() {
		d.text("This hook has been fired %d times.", count)
	} else {
		d.text("This hook has been fired %d times, last %s.", count, format.PrettyTime(last.Unix(), time.Now(), false))
	}
}

// withUnit puts the unit of an option behind a value.
func withUnit(def *options.Definition, value string) string {
	if def != nil && def.Unit != "" {
		value += " " + def.Unit
	}
	return value
}

func (m *customizeMode) drawValue(d *customText, it *customItem, o *options.Entry, kind hookKind, t *target) {
	def, value := o.Definition(), o.Format(it.arrayKey, false)
	if kind.any() {
		d.value("Hook command: ", withUnit(def, value))
		m.drawFired(d, o)
	} else {
		d.value("Option value: ", withUnit(def, value))
	}
	ft := m.newFormats(t)
	if def == nil || def.Type == options.TypeString {
		if text := ft.expand(value); text != value {
			d.value("This expands to: ", text)
		}
	}
	if def == nil {
		return
	}
	switch def.Type {
	case options.TypeChoice:
		d.value("Available values are: ", choiceText(def.Choices))
	case options.TypeColour:
		c := grid.DefaultCell()
		c.FG = colour.Colour(it.set.Number(it.name)) //nolint:gosec // the option is a colour
		d.example("This is a colour option: ", c)
	}
	if def.Flags&options.IsColour != 0 {
		d.example("This is a colour option: ", it.set.StyleCell(it.name, ft.expand))
	}
	if def.Flags&options.IsStyle != 0 {
		d.example("This is a style option: ", it.set.StyleCell(it.name, ft.expand))
	}
	if it.arrayKey == "" {
		if text := def.DefaultString(); text != value {
			d.value("The default is: ", withUnit(def, text))
		}
	}
}

// choiceText returns the choices of an option. C tmux has room for 255 bytes,
// and takes the last two away.
func choiceText(choices []string) string {
	text := strings.Join(choices, ", ") + ", "
	text = text[:min(len(text), 255)]
	return text[:len(text)-2]
}

// drawParents writes the values that an option has in the sets above.
func (m *customizeMode) drawParents(d *customText, it *customItem, o *options.Entry, t *target) {
	var window, global *options.Set
	switch it.scope {
	case customPane:
		window = it.set.Parent()
		global = window.Parent()
	case customWindow, customSession:
		global = it.set.Parent()
	}
	show := func(set *options.Set, label string) {
		if set == nil || o.Owner() == set {
			return
		}
		if up := set.Local(it.name); up != nil {
			d.value(label, withUnit(o.Definition(), up.Format("", false)))
		}
	}
	show(window, fmt.Sprintf("Window value (from window %d): ", t.link.index))
	show(global, "Global value: ")
}
