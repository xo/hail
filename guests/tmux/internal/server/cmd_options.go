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
	"slices"
	"strconv"

	"github.com/xo/hail/guests/tmux/internal/char"
	"github.com/xo/hail/guests/tmux/internal/cmdlang"
	"github.com/xo/hail/guests/tmux/internal/options"
)

// optionTarget says where the flags of a command look for an option.
func (it *item) optionTarget(args *cmdlang.Args, window bool) *options.Target {
	o := &options.Target{
		Global: args.Has('g'), Server: args.Has('s'), Window: args.Has('w'), Pane: args.Has('p'), WindowCommand: window,
	}
	o.Name, o.HasName = args.Get('t')
	t := it.target
	if t.session != nil {
		o.SessionSet = t.session.options
	}
	if t.link != nil {
		o.WindowSet = t.link.window.options
	}
	if t.pane != nil {
		o.PaneSet = t.pane.options
	}
	return o
}

func (it *item) cmdSetOption(args *cmdlang.Args) result       { return it.setOption(args, false) }
func (it *item) cmdSetWindowOption(args *cmdlang.Args) result { return it.setOption(args, true) }

func (it *item) cmdSetHook(args *cmdlang.Args) result {
	switch {
	case args.Has('E'):
		return it.fireUserEvent(args)
	case args.Has('B'):
		return it.setMonitor(args)
	case args.Has('R') && args.Len() > 0:
		text, _ := args.Text(0)
		it.srv.runHook(it, it.expand(text))
		return resultNormal
	}
	return it.setOption(args, false)
}

// fireUserEvent fires an event of the user, set-hook -E.
func (it *item) fireUserEvent(args *cmdlang.Args) result {
	switch {
	case args.Len() == 0:
		return it.fail("missing argument")
	case args.Len() != 1:
		return it.fail("too many arguments")
	}
	text, _ := args.Text(0)
	name := it.expand(text)
	if name == "" || name[0] != '@' {
		return it.fail("event name must start with @")
	}
	t := it.target
	p := &payload{}
	p.setTarget(t)
	if it.client != nil {
		p.setClient("client", it.client)
	}
	if t.session != nil {
		p.setSession("session", t.session)
	}
	if t.window != nil {
		p.setWindow("window", t.window)
	}
	if t.link != nil {
		p.setInt("window_index", t.link.index)
	} else if t.index != -1 {
		p.setInt("window_index", t.index)
	}
	if t.pane != nil {
		p.setPane("pane", t.pane)
	}
	it.srv.fire(name, p)
	return resultNormal
}

// setMonitor adds or removes a hook that watches a format, set-hook -B.
func (it *item) setMonitor(args *cmdlang.Args) result {
	s := it.srv
	if args.Len() > 1 {
		return it.fail("too many arguments")
	}
	text, _ := args.Get('B')
	sub, ok := parseSubscription(text)
	if !ok {
		if !args.Has('u') {
			return it.fail("invalid subscription: %s", text)
		}
		sub.name = text
	}
	if sub.name == "" || sub.name[0] != '@' {
		return it.fail("monitor hook name must start with @")
	}
	_, set, err := s.globals.ScopeByName(sub.name, it.optionTarget(args, false))
	if err != nil {
		return it.fail("%v", err)
	}
	if args.Has('u') {
		s.dropMonitor(set, sub.name)
		return resultNormal
	}
	if value, ok := args.Text(0); ok {
		if args.Has('F') {
			value = it.expand(value)
		}
		old := set.Local(sub.name)
		if !args.Has('o') || old == nil {
			if args.Has('a') && old != nil {
				value = set.Text(sub.name) + value
			}
			set.SetText(sub.name, value, false)
			s.optionChanged(set, sub.name)
		}
	}
	var ses *session
	if set != s.options && set != s.sessionOptions && set != s.windowOptions {
		ses = it.target.session
	}
	sub.onlyTrue = args.Has('T')
	s.addMonitor(set, sub, it.target, ses)
	return resultNormal
}

func (it *item) setOption(args *cmdlang.Args, window bool) result {
	s := it.srv
	text, ok := args.Text(0)
	if !ok {
		return it.fail("missing argument")
	}
	text = it.expand(text)
	quiet := func(format string, values ...any) result {
		if args.Has('q') {
			return resultNormal
		}
		return it.fail(format, values...)
	}
	name, key, err := options.Match(text)
	if err != nil {
		return quiet("%v", err)
	}
	value, hasValue := args.Text(1)
	if hasValue && args.Has('F') {
		value = it.expand(value)
	}
	scope, set, err := s.globals.ScopeByName(name, it.optionTarget(args, window))
	if err != nil {
		return quiet("%v", err)
	}
	user := name[0] == '@'
	o, parent := set.Local(name), set.Get(name)
	if key != "" && (user || !parent.IsArray()) {
		return it.fail("not an array: %s", text)
	}
	unset := args.Has('u') || args.Has('U')
	if args.Has('o') && !args.Has('u') && o != nil {
		has := true
		if key != "" {
			_, has = o.Item(key)
		}
		if has {
			return quiet("already set: %s", text)
		}
	}

	before := optionText(parent)
	var silence int64
	if name == "monitor-silence" {
		silence = set.Number(name)
	}
	paneChanged := false
	if w := it.target.window; args.Has('U') && scope == options.ScopeWindow && w != nil {
		if paneChanged, err = w.unsetInPanes(name, key); err != nil {
			return it.fail("%v", err)
		}
	}
	switch {
	case unset:
		if o == nil && !paneChanged {
			return resultNormal
		}
		if o != nil {
			if err = o.Remove(key); set.Local(name) == nil {
				s.dropMonitor(set, name)
			}
		}
	case user:
		if !hasValue {
			return it.fail("empty value")
		}
		set.SetText(name, value, args.Has('a'))
		if it.command.Entry().Name == "set-hook" {
			s.addHook(name)
		}
	case key == "" && !parent.IsArray():
		def := parent.Definition()
		err = set.Parse(def, def.Name, value, hasValue, args.Has('a'))
	default:
		if !hasValue {
			return it.fail("empty value")
		}
		if o == nil {
			o = set.AddEmpty(parent.Definition())
		}
		if key == "" {
			if !args.Has('a') {
				o.Clear()
			}
			err = o.Assign(value)
		} else {
			err = o.SetItem(key, value, args.Has('a'))
		}
	}
	if err != nil {
		return it.fail("%v", err)
	}
	changed := true
	if user {
		changed = optionText(set.Get(name)) != before
	} else if name == "monitor-silence" {
		changed = set.Number(name) != silence
	}
	if changed || paneChanged {
		s.optionChanged(set, name)
	}
	return resultNormal
}

// userText is the value of an option of the user, which can be missing.
type userText struct {
	text string
	ok   bool
}

func optionText(o *options.Entry) userText {
	if o == nil || o.Definition() != nil {
		return userText{}
	}
	return userText{o.Text(), true}
}

// unsetInPanes removes an option from the panes of a window. It returns true
// when an option of the user changed.
func (w *window) unsetInPanes(name, key string) (changed bool, err error) {
	value := optionText(w.options.Get(name))
	for _, p := range w.panes {
		o := p.options.Local(name)
		if o == nil {
			continue
		}
		if name[0] == '@' && optionText(o) != value {
			changed = true
		}
		if err := o.Remove(key); err != nil {
			return changed, err //nolint:wrapcheck // the user reads its text
		}
		if p.options.Local(name) == nil {
			w.srv.dropMonitor(p.options, name)
		}
	}
	return changed, nil
}

// optionChanged does what follows from the change of an option.
func (s *server) optionChanged(set *options.Set, name string) {
	e := options.EffectsOf(name)
	s.updateTerminalOptions()
	if e&options.UpdateTheme != 0 {
		for _, c := range s.clients {
			c.updateThemeColours()
			if c.tty.isOpen() {
				c.tty.invalidate()
			}
			c.redraw()
		}
	}
	for _, w := range s.windows {
		if e&options.Rename != 0 && w.active != nil && w.options.Flag("automatic-rename") {
			w.active.flags |= paneChanged
		}
	}
	s.updateScreens()
	if e&options.UpdateWidths != 0 {
		s.updateWidths()
	}
	s.clientOptionChanged(e)
	if e&options.InvalidateScenes != 0 {
		for _, w := range s.windows {
			w.invalidateScene()
		}
	}
	for _, w := range slices.Clone(s.windows) {
		w.optionChanged(set, e)
	}
	for _, p := range slices.Clone(s.panes) {
		p.optionChanged(e)
	}
	// The options of the layout can come from any of the sets.
	for _, w := range slices.Clone(s.windows) {
		w.layoutChanged(e)
	}
	if e&options.HideScrollbars != 0 {
		for _, p := range s.panes {
			p.hideScrollbar()
		}
	}
	if e&options.UpdateHistory != 0 {
		for _, ses := range s.sessions {
			ses.updateHistory()
		}
	}
	for _, ses := range s.sessions {
		ses.updateStatusCache()
	}
	s.recalculateSizes()
	for _, c := range s.clients {
		if c.session != nil {
			c.redraw()
		}
	}
}

// updateScreens gives the screens the options that they follow.
func (s *server) updateScreens() {
	s.screens.ExtendedKeysAlways = s.options.Number("extended-keys") == 2
	s.screens.VariationWide = s.options.Flag("variation-selector-always-wide")
}

func (s *server) updateWidths() {
	width := 1
	if s.options.Number("ambiguous-width") == 2 {
		width = 2
	}
	s.chars.Configure(char.Settings{
		AmbiguousWide: width == 2, Cluster: char.ClusterWidth(s.options.Number("unicode-cluster-width")), //nolint:gosec // a choice
		Widths: s.options.Texts("codepoint-widths"),
	})
}

func (s *server) clientOptionChanged(e options.Effects) {
	for _, c := range s.clients {
		if e&options.ResetKeyTable != 0 {
			c.setTable("")
		}
		if e&options.BuildKeys != 0 && c.tty.isOpen() {
			c.tty.buildKeys()
		}
		if e&options.StartStatusTimers != 0 {
			c.startStatusTimer()
		}
	}
}

func (w *window) optionChanged(set *options.Set, e options.Effects) {
	if e&(options.UpdateFill|options.UpdateWidths) != 0 {
		w.setFillCells()
	}
	if e&options.ResetSilence != 0 &&
		(w.options == set || set == w.srv.windowOptions && w.options.Local("monitor-silence") == nil) {
		w.resetAlerts()
	}
}

func (p *pane) optionChanged(e options.Effects) {
	if e&options.UpdateCursor != 0 {
		p.updateCursor()
	}
	if e&options.UpdateUtmp != 0 {
		if p.srv().options.Flag("utmp") {
			p.addUtmp()
		} else {
			p.removeUtmp()
		}
	}
	if e&options.ChangeTheme != 0 {
		p.flags |= paneStyleChanged | paneThemeChanged
	}
	if e&options.ChangeStyle != 0 {
		p.flags |= paneStyleChanged
	}
	if e&options.UpdatePalette != 0 {
		p.palette.SetDefaults(p.options.Colours("pane-colours"))
	}
	if e&options.UpdateScrollbars != 0 {
		p.scrollbarStyle = p.options.ScrollbarStyle(p.srv().expandSimple)
	}
}

func (w *window) layoutChanged(e options.Effects) {
	if e&(options.FixPanes|options.FitScrollbars) != 0 {
		w.scrollbars = int(w.options.Number("pane-scrollbars"))
		w.scrollbarsPosition = int(w.options.Number("pane-scrollbars-position"))
	}
	w.layout.Settings = w.layoutSettings()
	if e&options.FixPanes != 0 && w.layout.FixPanes() {
		w.srv.fireWindow("window-layout-changed", w)
	}
	if e&(options.FitScrollbars|options.UpdateScrollbars) != 0 {
		w.fitLayout()
	}
}

// fitLayout makes the window as large as its layout needs.
func (w *window) fitLayout() {
	root := w.layout.FullRoot()
	if root == nil {
		return
	}
	changed := w.layout.Fit()
	if g := root.Geometry(); (root.IsTiled() || root.HasTiled()) && (g.Width > w.width || g.Height > w.height) {
		w.resizeAll(windowSize{g.Width, g.Height, -1, -1})
	} else if w.layout.FixPanes() || changed {
		w.srv.fireWindow("window-layout-changed", w)
	}
}

func (it *item) cmdShowOptions(args *cmdlang.Args) result       { return it.showOptions(args, false) }
func (it *item) cmdShowWindowOptions(args *cmdlang.Args) result { return it.showOptions(args, true) }
func (it *item) cmdShowHooks(args *cmdlang.Args) result         { return it.showOptions(args, false) }

func (it *item) showsHooks() bool { return it.command.Entry().Name == "show-hooks" }

func (it *item) showOptions(args *cmdlang.Args, window bool) result {
	s := it.srv
	quiet := func(format string, values ...any) result {
		if args.Has('q') {
			return resultNormal
		}
		return it.fail(format, values...)
	}
	monitors := it.showsHooks() && args.Has('B')
	text, ok := args.Text(0)
	if !ok {
		scope, set, err := s.globals.ScopeByFlags(it.optionTarget(args, window))
		if err != nil {
			return quiet("%v", err)
		}
		if monitors {
			for o := range set.Entries() {
				it.showMonitor(args, o)
			}
		} else {
			it.showAllOptions(args, scope, set)
		}
		return resultNormal
	}
	text = it.expand(text)
	name, key, err := options.Match(text)
	if err != nil {
		return quiet("%v", err)
	}
	_, set, err := s.globals.ScopeByName(name, it.optionTarget(args, window))
	if err != nil {
		return quiet("%v", err)
	}
	o := set.Local(name)
	parent := o == nil && args.Has('A')
	if parent {
		o = set.Get(name)
	}
	switch {
	case o == nil && name[0] == '@':
		return quiet("invalid option: %s", text)
	case o == nil:
	case monitors:
		it.showMonitor(args, o)
	default:
		it.showOption(args, o, key, parent && (key != "" || !o.IsArray() || o.Len() > 0))
	}
	return resultNormal
}

func (it *item) showAllOptions(args *cmdlang.Args, scope options.Scope, set *options.Set) {
	hooks := it.showsHooks()
	for o := range set.Entries() {
		if o.Definition() != nil {
			continue
		}
		isHook := it.srv.hooks[o.Name()] || it.srv.hookMonitors[monitorKey{set, o.Name()}] != nil
		if hooks && isHook || !hooks && (!isHook || args.Has('H')) {
			it.showOption(args, o, "", false)
		}
	}
	for def := range options.Definitions() {
		isHook := def.Flags&options.IsHook != 0
		if def.Scope&scope == 0 || isHook != hooks && (hooks || !args.Has('H')) {
			continue
		}
		o := set.Local(def.Name)
		parent := o == nil && args.Has('A')
		if parent {
			o = set.Get(def.Name)
		}
		if o != nil {
			it.showOption(args, o, "", parent)
		}
	}
}

func (it *item) showOption(args *cmdlang.Args, o *options.Entry, key string, parent bool) {
	hasValue := true
	if key == "" && o.IsArray() {
		if o.Len() > 0 {
			for k := range o.Items() {
				it.showOption(args, o, k, parent)
			}
			return
		}
		if !args.Has('F') && args.Has('v') {
			return
		}
		hasValue = false
	}
	format, ok := args.Get('F')
	if !ok {
		format = "#{?option_value_only,#{option_value},#{option_name}#{?option_has_array_key,[#{option_array_key}],}" +
			"#{?option_is_parent,*,}#{?option_has_value, #{?option_is_string,#{q/a:option_value},#{option_value}},}}"
	}
	def := o.Definition()
	value := ""
	if hasValue {
		value = o.Format(key, false)
	}
	ft := it.targetFormats(0)
	ft.add("option_name", o.Name())
	ft.add("option_value", value)
	for _, f := range []struct {
		name string
		is   bool
	}{
		{"option_value_only", args.Has('v')},
		{"option_is_parent", parent},
		{"option_is_array", o.IsArray()},
		{"option_is_string", o.IsText()},
		{"option_is_hook", def != nil && def.Flags&options.IsHook != 0},
		{"option_is_user", def == nil},
		{"option_has_value", hasValue},
		{"option_has_array_key", key != ""},
	} {
		ft.add(f.name, flagText(f.is))
	}
	ft.add("option_array_key", key)
	if it.showsHooks() {
		ft.addFired(o)
	}
	it.printf("%s", ft.expand(format))
}

func (ft *formats) addFired(o *options.Entry) {
	count, last := o.Fired()
	ft.add("hook_fire_count", strconv.FormatUint(uint64(count), 10))
	if !last.IsZero() {
		ft.addTime("hook_fire_time", last)
	}
}

func (it *item) showMonitor(args *cmdlang.Args, o *options.Entry) {
	m := it.srv.hookMonitors[monitorKey{o.Owner(), o.Name()}]
	if m == nil {
		return
	}
	format, ok := args.Get('F')
	if !ok {
		format = "#{option_name}:#{hook_monitor_target}:#{hook_monitor_format}"
	}
	ft := it.targetFormats(0)
	ft.add("option_name", o.Name())
	ft.add("option_value", o.Name()+":"+m.String())
	for _, name := range []string{"option_value_only", "option_is_parent", "option_is_array", "option_has_array_key"} {
		ft.add(name, "0")
	}
	for _, name := range []string{"option_is_string", "option_is_hook", "option_is_user", "option_has_value"} {
		ft.add(name, "1")
	}
	ft.add("option_array_key", "")
	ft.add("hook_monitor_target", m.kind.what(m.id))
	ft.add("hook_monitor_format", m.format)
	count, last := m.fired()
	ft.add("hook_fire_count", strconv.FormatUint(uint64(count), 10))
	if !last.IsZero() {
		ft.addTime("hook_fire_time", last)
	}
	it.printf("%s", ft.expand(format))
}
