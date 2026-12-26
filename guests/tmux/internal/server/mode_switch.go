/*
 * Copyright (c) 2026 Nicholas Marriott <nicholas.marriott@gmail.com>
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
	"cmp"
	"fmt"
	"slices"

	"github.com/xo/hail/guests/tmux/internal/cmdlang"
	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/fuzzy"
	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/key"
	"github.com/xo/hail/guests/tmux/internal/screen"
	"github.com/xo/hail/guests/tmux/internal/style"
)

const switchModeName = "switch-mode"

const switchCommand = "switch-client -Zt '%%'"

const switchFormat = "#{?window_format," +
	"#{window_name} " +
	"#{?is_selected,,#[dim]}" +
	"#{session_name}:#{window_index}#{window_flags}#[default] " +
	"#{?is_selected,,#[dim]}#{pane_current_command}#[default] " +
	"#{?is_selected,,#[dim]}" +
	"#{?#{!=:#{pane_title},#{host_short}},#{pane_title},}" +
	"#[default]" +
	"#{?pane_program_state, #{?is_selected,,#[dim]}" +
	"#{q/e:pane_program_name} #{pane_program_state}" +
	"#{?pane_program_kind, (#{q/e:pane_program_kind}),}#[default],}" +
	"," +
	"#{session_name} " +
	"#{?is_selected,,#[dim]}" +
	"#{session_windows} windows#[default] " +
	"#{?session_attached,attached," +
	"#{?is_selected,,#[dim]}detached#[default]} " +
	"#{?is_selected,,#[dim]}#{window_name}#[default]" +
	"}"

const switchLabel = "(search) "

// switchKind is what the mode has a list of.
type switchKind uint8

const (
	switchSessions switchKind = iota
	switchWindows
	switchLines
)

// switchMode is a list that the user searches. The best match is at the top.
type switchMode struct {
	modeBase
	kind   switchKind
	by     sortCriteria
	unzoom bool

	format, command string
	// lines are the items from a file.
	lines []string

	prompt *prompt
	filter string
	// matches are the items that the filter lets through.
	matches []*switchItem
	// current is the selected match, and offset the first that shows.
	current, offset int
}

// switchItem is one line of the list.
type switchItem struct {
	// session and window are numbers, because the object can go away.
	session uint32
	window  int
	line    string

	// text is the line as it shows, and selected the same for the current line.
	text, selected string
	// columns are the places that the filter matched, or nil without a filter.
	columns      []bool
	score, order int
}

func (it *item) cmdSwitchMode(args *cmdlang.Args) result {
	if name, ok := args.Get('O'); ok && parseSortOrder(name) == sortNone {
		return it.fail("invalid sort order")
	}
	p := it.target.pane
	path, ok := args.Get('f')
	if !ok {
		p.setMode(newSwitchMode(), nil, it, &it.target, args)
		return resultNormal
	}
	it.srv.readFile(it.client, it.expand(path), nil, func(f *file, err error) {
		defer it.proceed()
		switch {
		case err != nil:
			it.errorf("%s: %s", fileError(err), f.path)
			return
		case bytes.IndexByte(f.data, 0) >= 0:
			it.errorf("%s: contains binary data", f.path)
			return
		case !it.target.valid():
			it.errorf("target pane no longer exists")
			return
		}
		old := slices.ContainsFunc(p.modes, func(m mode) bool { return m.base().name == switchModeName })
		m := newSwitchMode()
		if p.setMode(m, nil, it, &it.target, args) == modeStarted && !old {
			m.setLines(f.data)
		}
	})
	return resultWait
}

func newSwitchMode() *switchMode { return &switchMode{modeBase: modeBase{name: switchModeName}} }

func (m *switchMode) start(_ *item, t *target, args *cmdlang.Args) *screen.Screen {
	p := m.pane
	s, w := p.srv(), p.window
	order, _ := args.Get('O')
	if m.by = (sortCriteria{parseSortOrder(order), args.Has('r')}); m.by.order == sortNone {
		m.by.order = sortName
	}
	m.format = switchFormat
	switch {
	case args.Has('f'):
		m.kind, m.format = switchLines, "#{switch_item}"
	case args.Has('w'):
		m.kind = switchWindows
	}
	if text, ok := args.Get('F'); ok {
		m.format = text
	}
	m.command = switchCommand
	if text, ok := args.Text(0); ok {
		m.command = text
	}
	cfg := promptConfig{
		target: t, label: switchLabel, kind: promptSearch,
		flags:  promptIncremental | promptNoFormat | promptInMode | promptEditArrows,
		answer: m.search,
	}
	if t.session != nil {
		cfg.options = t.session.options
	}
	m.prompt = s.newPrompt(cfg)
	m.prompt.update(switchLabel, "")
	m.screen = s.screens.New(p.base.SX(), p.base.SY(), 0)
	if args.Has('Z') && w.flags&windowZoomed == 0 {
		m.unzoom = true
		if w.zoom(p) {
			w.redrawAll()
		}
	}
	m.build()
	m.prompt.startIncremental()
	m.draw()
	return m.screen
}

// setLines takes the items from the text of a file.
func (m *switchMode) setLines(text []byte) {
	for line := range bytes.SplitSeq(text, []byte("\n")) {
		if len(line) != 0 {
			m.lines = append(m.lines, string(line))
		}
	}
	m.build()
	m.selectItem(0)
	m.redraw()
}

func (m *switchMode) free() {
	if w := m.pane.window; m.unzoom && w.unzoom(true) {
		w.redrawAll()
		w.redrawStatus()
	}
	m.prompt.release()
	m.screen.Free()
}

func (m *switchMode) resize(width, height int) {
	m.screen.Resize(width, height, false)
	m.build()
	m.selectItem(m.current)
	m.draw()
}

func (m *switchMode) redraw() {
	m.draw()
	m.pane.flags |= paneRedraw
}

// addTexts expands the format for an item.
func (m *switchMode) addTexts(i *switchItem, ft *formats) *switchItem {
	ft.add("is_selected", "0")
	i.text = ft.expand(m.format)
	ft.add("is_selected", "1")
	i.selected = ft.expand(m.format)
	return i
}

// items returns the whole list.
func (m *switchMode) items() []*switchItem {
	s := m.pane.srv()
	var list []*switchItem
	switch m.kind {
	case switchSessions:
		for order, ses := range s.sortedSessions(m.by) {
			ft := s.newFormats(nil, nil, 0)
			ft.defaults(nil, ses, nil, nil)
			list = append(list, m.addTexts(&switchItem{session: ses.id, order: order}, ft))
		}
	case switchWindows:
		for order, l := range sortedLinks(s.allLinks(), m.by) {
			ft := s.newFormats(nil, nil, 0)
			ft.defaults(nil, l.session, l, nil)
			list = append(list, m.addTexts(&switchItem{session: l.session.id, window: l.index, order: order}, ft))
		}
	case switchLines:
		t := targetOfPane(m.pane, 0)
		ft := s.newFormats(nil, nil, 0)
		ft.defaults(nil, t.session, t.link, t.pane)
		for order, line := range m.lines {
			if m.by.reversed {
				order = len(m.lines) - order - 1
			}
			ft.add("switch_item", line)
			list = append(list, m.addTexts(&switchItem{line: line, order: order}, ft))
		}
	}
	return list
}

func (m *switchMode) match(text string) (fuzzy.Result, bool) {
	f := fuzzy.Matcher{Width: m.pane.srv().chars.RuneWidth, Style: alignAfter}
	return f.Match(m.filter, text, m.screen.SX())
}

// alignAfter returns the place of the text in the line after a style.
func alignAfter(text string, align fuzzy.Align) fuzzy.Align {
	st, base := style.NewDefault(), grid.DefaultCell()
	if !st.Parse(&base, text) {
		return align
	}
	switch st.Align {
	case style.AlignLeft:
		return fuzzy.Left
	case style.AlignCentre:
		return fuzzy.Centre
	case style.AlignRight:
		return fuzzy.Right
	case style.AlignAbsoluteCentre:
		return fuzzy.AbsoluteCentre
	}
	return align
}

// build makes the list again and applies the filter.
func (m *switchMode) build() {
	m.matches = nil
	for _, i := range m.items() {
		if i.text == "" {
			continue
		}
		if m.filter != "" {
			r, ok := m.match(i.text)
			if !ok {
				continue
			}
			i.columns, i.score = r.Columns, r.Score
		}
		m.matches = append(m.matches, i)
	}
	slices.SortFunc(m.matches, func(a, b *switchItem) int {
		return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(a.order, b.order))
	})
}

// rows returns how many items show. The last line of the screen has the prompt.
func (m *switchMode) rows() int { return max(m.screen.SY()-1, 0) }

// selectItem selects a match and moves the list so that it shows.
func (m *switchMode) selectItem(n int) {
	if len(m.matches) == 0 {
		m.current, m.offset = 0, 0
		return
	}
	m.current = min(n, len(m.matches)-1)
	if rows := m.rows(); m.current < m.offset {
		m.offset = m.current
	} else if rows != 0 && m.current >= m.offset+rows {
		m.offset = m.current - rows + 1
	}
}

func (m *switchMode) draw() {
	w := screen.NewWriter(m.screen)
	defer w.Stop()
	w.ClearScreen(colour.Default)
	rows, width := m.rows(), m.screen.SX()
	if rows == 0 {
		return
	}
	o := m.pane.options
	matched, selected := o.StyleCell("switch-mode-match-style", nil), o.StyleCell("mode-style", nil)
	for y := range min(rows, max(len(m.matches)-m.offset, 0)) {
		i := m.matches[m.offset+y]
		text, columns, base := i.text, i.columns, grid.DefaultCell()
		w.MoveCursor(0, y, false)
		if m.offset+y == m.current {
			if text = i.selected; text != i.text && columns != nil {
				r, _ := m.match(text)
				columns = r.Columns
			}
			base = selected
			w.ClearEndOfLine(base.BG)
		}
		drawFormat(w, &base, width, text)
		for x, ok := range columns {
			if ok {
				c := m.screen.Grid.Cell(x, y)
				c.Attr, c.FG, c.BG = matched.Attr, matched.FG, matched.BG
				w.MoveCursor(x, y, false)
				w.Cell(&c)
			}
		}
	}
	m.screen.Mode |= screen.ModeCursor
	cursor := m.prompt.draw(w, 0, width, rows)
	w.MoveCursor(cursor, rows, false)
}

// choose runs the command for the selected item. It returns false when there is
// none.
func (m *switchMode) choose(c *client) bool {
	if len(m.matches) == 0 {
		return false
	}
	i, s := m.matches[m.current], m.pane.srv()
	var t target
	name := i.line
	if m.kind == switchLines {
		t = targetOfPane(m.pane, 0)
	} else {
		n := slices.IndexFunc(s.sessions, func(ses *session) bool { return ses.id == i.session })
		if n < 0 {
			return false
		}
		if ses := s.sessions[n]; m.kind == switchSessions {
			name, t = fmt.Sprintf("$%d:", ses.id), targetOfSession(ses, 0)
		} else {
			l := ses.links.find(i.window)
			if l == nil {
				return false
			}
			name, t = fmt.Sprintf("$%d:%d.", ses.id, l.index), targetOfLink(l, 0)
		}
	}
	command := cmdlang.ReplaceTemplate(m.command, name, 1)
	if command == "" {
		return true
	}
	st := newState(t, noEvent(), 0)
	if m.kind == switchLines {
		st.addFormat(s, "switch_item", i.line)
	}
	list, err := s.parser(nil).String(nil, command)
	if err != nil {
		c.showMessage(message{delay: -1, ignoreStyles: true}, "%s", upperFirst(err.Error()))
		return true
	}
	c.queue.append(s.commandItems(list, st))
	return true
}

// search gets the text of the prompt, which has a sign before it.
func (m *switchMode) search(_ *client, a promptAnswer) bool {
	if a.result != promptKeyHandled {
		return true
	}
	m.filter = ""
	if a.text != "" {
		m.filter = a.text[1:]
	}
	m.build()
	m.current, m.offset = 0, 0
	return true
}

func (m *switchMode) key(c *client, _ *session, _ *link, k key.Code, e *key.MouseEvent) {
	if k.IsMouse() {
		m.mouse(c, k, e)
		return
	}
	switch k {
	case 'p' | key.Ctrl, 'k' | key.Ctrl:
		k = key.Up
	case 'n' | key.Ctrl, 'j' | key.Ctrl:
		k = key.Down
	case '\r':
		if m.choose(c) {
			m.pane.resetMode()
		}
		return
	case key.C0ESC, '[' | key.Ctrl, 'c' | key.Ctrl, 'g' | key.Ctrl:
		m.pane.resetMode()
		return
	}
	r, redraw := m.prompt.key(k)
	if redraw {
		m.redraw()
	}
	if r == promptKeyHandled || r == promptKeyNotHandled {
		return
	}
	last := len(m.matches) - 1
	switch k {
	case key.Up:
		if m.current == 0 {
			m.selectItem(max(last, 0))
		} else {
			m.selectItem(m.current - 1)
		}
	case key.Down:
		if m.current == last {
			m.selectItem(0)
		} else {
			m.selectItem(m.current + 1)
		}
	case key.PageUp:
		m.selectItem(max(m.current-m.rows(), 0))
	case key.PageDown:
		m.selectItem(m.current + m.rows())
	}
	m.redraw()
}

func (m *switchMode) mouse(c *client, k key.Code, e *key.MouseEvent) {
	if e == nil {
		return
	}
	x, y, ok := m.pane.mouseAt(e, false)
	if !ok {
		return
	}
	if y == m.screen.SY()-1 && isPromptClick(e) {
		if r, redraw := m.prompt.mouse(x, 0, m.screen.SX()); redraw || r == promptKeyHandled {
			m.redraw()
		}
		return
	}
	double := key.MouseKey(key.TypeDoubleClick, 1, key.LocationPane)
	switch k {
	case key.MouseKey(key.TypeWheelUp, 0, key.LocationPane):
		m.selectItem(max(m.current-1, 0))
	case key.MouseKey(key.TypeWheelDown, 0, key.LocationPane):
		if m.current < len(m.matches)-1 {
			m.selectItem(m.current + 1)
		}
	case key.MouseKey(key.TypeMouseDown, 1, key.LocationPane), double:
		if y >= m.rows() || m.offset+y >= len(m.matches) {
			return
		}
		m.selectItem(m.offset + y)
		if k == double {
			if m.choose(c) {
				m.pane.resetMode()
			}
			return
		}
	default:
		return
	}
	m.redraw()
}
