/*
 * Copyright (c) 2019 Nicholas Marriott <nicholas.marriott@gmail.com>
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
	"math"
	"strings"

	"github.com/xo/hail/guests/tmux/internal/format"
	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/key"
	"github.com/xo/hail/guests/tmux/internal/options"
	"github.com/xo/hail/guests/tmux/internal/screen"
	"github.com/xo/hail/guests/tmux/internal/style"
)

type menuFlags uint8

const (
	// menuNoMouse is for a menu that the user opened with a key.
	menuNoMouse menuFlags = 1 << iota
	// menuTab lets the tab key go down and then close the menu.
	menuTab
	// menuStayOpen keeps the menu open when the user lets go of the button.
	menuStayOpen
)

// menuItem is an item that a caller gives to menuList.add. An empty name is a
// line between two items. The name and the command are formats.
type menuItem struct {
	name, command string
	key           key.Code
}

// menuList holds the items of a menu.
type menuList struct {
	screen.Menu
	// commands and keys belong to the item with the same number.
	commands []string
	keys     []key.Code
}

func (s *server) newMenuList(title string) *menuList {
	return &menuList{Menu: screen.Menu{Title: title, Width: format.Width(s.chars, title)}}
}

// add adds an item. The command that opens the menu and the target can be nil.
func (l *menuList) add(m menuItem, it *item, c *client, t *target) {
	n := len(l.Items)
	if m.name == "" {
		if n != 0 && !l.Items[n-1].Separator {
			l.append(screen.MenuItem{Separator: true}, "", key.None)
		}
		return
	}
	expand := func(text string) string {
		if t == nil {
			t = &target{}
		}
		if it == nil {
			return c.srv.expandFor(text, c, t.session, t.link, t.pane)
		}
		return it.expandFor(text, c, t.session, t.link, t.pane)
	}
	name := expand(m.name)
	if name == "" {
		return
	}
	s := c.srv
	width, _ := c.tty.size()
	room := uint64(uint32(width - 4)) //nolint:gosec // it wraps around as in C tmux
	size := uint64(len(name))
	label := ""
	if name[0] != '-' && m.key != key.Unknown && m.key != key.None {
		label = m.key.Text(keyChars{s.chars}, false)
		// The key shows when it is short, or when all of the item fits too.
		if n := uint64(len(label) + len(" ()")); n <= room/4 {
			room -= n
		} else if n >= room || size >= room-n {
			label = ""
		}
	}
	suffix := ""
	if size > room {
		room = uint64(uint32(room - 1)) //nolint:gosec // as above
		suffix = ">"
	}
	name = format.TrimRight(s.chars, name, int(room)) + suffix //nolint:gosec // it is at most 32 bits
	if label != "" {
		name += "#[default] #[align=right](" + label + ")"
	}
	l.append(screen.MenuItem{Name: name}, expand(m.command), m.key)
	columns := format.Width(s.chars, name)
	if strings.HasPrefix(name, "-") {
		columns--
	}
	l.ItemWidth, l.Width = max(l.ItemWidth, columns), max(l.Width, columns)
}

func (l *menuList) append(m screen.MenuItem, command string, k key.Code) {
	l.Items = append(l.Items, m)
	l.commands, l.keys = append(l.commands, command), append(l.keys, k)
}

// size returns the size of the menu with its border.
func (l *menuList) size(lines screen.BoxLines) (width, height int) {
	if lines == screen.BoxNone {
		return l.ItemWidth + 2, len(l.Items)
	}
	return l.Width + 4, len(l.Items) + 2
}

// canChoose reports whether the user can choose an item.
func (l *menuList) canChoose(i int) bool {
	return !l.Items[i].Separator && !strings.HasPrefix(l.Items[i].Name, "-")
}

// menuStyles are the styles that a user gave for one menu. nil keeps the one of
// the options.
type menuStyles struct{ item, selected, border *string }

// menuConfig says how to show a menu.
type menuConfig struct {
	list   *menuList
	flags  menuFlags
	choice int
	// item is the command that opens the menu, or nil.
	item   *item
	x, y   int
	client *client
	lines  screen.BoxLines
	styles menuStyles
	target *target
	// done gets the number of the item and its key, or -1 and key.None when the
	// user chose nothing. When it is nil, the command of the item runs.
	done func(index int, k key.Code)
}

// menu is the menu that a window shows.
type menu struct {
	window *window
	menuConfig
	about target
	event keyEvent
	// choice is the number of the item, or -1.
	choice int
	screen *screen.Screen
}

// showMenu shows a menu in the window of the client or of the target.
func (s *server) showMenu(cfg menuConfig) {
	event := noEvent()
	if cfg.item != nil {
		event = cfg.item.state.event
	}
	var w *window
	if cfg.target == nil || event.mouse.Valid {
		w = cfg.client.session.current.window
	} else {
		w = cfg.target.window
	}
	o := w.options
	if cfg.target != nil {
		o = cfg.target.window.options
	}
	if cfg.lines == screen.BoxDefault {
		cfg.lines = screen.BoxLines(o.Number("menu-border-lines")) //nolint:gosec // a choice
	}
	width, height := cfg.list.size(cfg.lines)
	m := &menu{window: w, menuConfig: cfg, event: event, choice: -1, screen: s.screens.New(width, height, 0)}
	m.x, m.y = fitMenu(cfg.x, width, w.width), fitMenu(cfg.y, height, w.height)
	w.menuLastX, w.menuLastY = m.x, m.y
	if cfg.target != nil {
		m.about = noTarget(0).copyOf(*cfg.target)
	} else {
		m.about = targetOfWindow(w, 0)
	}
	if m.flags&menuNoMouse == 0 {
		m.screen.Mode |= screen.ModeMouseAll | screen.ModeMouseButton
	} else {
		m.start(cfg.choice)
	}
	m.screen.Mode &^= screen.ModeCursor

	w.closeMenu()
	w.menu = m
	w.invalidateScene()
	w.updateFocus()
	w.redrawAll()
}

// fitMenu moves a menu so that it does not go over the end of the window.
func fitMenu(at, size, limit int) int {
	if size >= limit {
		return 0
	}
	return min(at, limit-size)
}

// start selects the first item that the user can choose from a place on. After
// the last item, it looks back from there.
func (m *menu) start(at int) {
	n, step := len(m.list.Items), 1
	if at < 0 {
		return
	}
	if at >= n {
		at, step = n-1, -1
	}
	for i := range n {
		if j := (at + i*step + n) % n; m.list.canChoose(j) {
			m.choice = j
			return
		}
	}
}

func (m *menu) free() {
	if m.done != nil {
		m.done(-1, key.None)
	}
	m.screen.Free()
}

func (w *window) closeMenu() {
	if w.menu == nil {
		return
	}
	w.menu.free()
	w.menu = nil
	w.invalidateScene()
	w.updateFocus()
	w.redrawAll()
}

// destroyMenu is closeMenu for a window that ends.
func (w *window) destroyMenu() {
	if w.menu != nil {
		w.menu.free()
		w.menu = nil
	}
}

// cells returns the styles of the menu.
func (m *menu) cells() screen.MenuStyle {
	o, ft := m.window.options, m.window.srv.newFormats(nil, nil, 0)
	if t := &m.about; t.valid() { // the pane can be gone
		o = t.window.options
		ft.defaults(nil, t.session, t.link, t.pane)
	} else {
		ft.defaults(nil, nil, nil, nil)
	}
	return screen.MenuStyle{
		Lines:  m.lines,
		Item:   menuCell(o, ft, "menu-style", m.styles.item),
		Choice: menuCell(o, ft, "menu-selected-style", m.styles.selected),
		Border: menuCell(o, ft, "menu-border-style", m.styles.border),
	}
}

func menuCell(o *options.Set, ft *formats, name string, own *string) grid.Cell {
	c := o.StyleCell(name, ft.expand)
	if own != nil {
		if sy := style.NewDefault(); sy.Parse(&c, *own) {
			c.FG, c.BG = sy.Cell.FG, sy.Cell.BG
		}
	}
	return c
}

// update draws the menu on its screen. The terminal calls it before it shows the
// screen.
func (m *menu) update() {
	look := m.cells()
	w := screen.NewWriter(m.screen)
	w.ClearScreen(8)
	w.Menu(&m.list.Menu, m.choice, &look)
	w.Stop()
}

func (m *menu) shown() *screen.Screen { return m.screen }

// area returns the place of the menu in its window.
func (m *menu) area() area {
	width, height := m.list.size(m.lines)
	return area{m.x, m.y, width, height}
}

func (m *menu) border() int {
	if m.lines == screen.BoxNone {
		return 0
	}
	return 1
}

func (m *menu) cursor() (x, y int) {
	x, y = m.x+1+m.border(), m.y
	if m.choice != -1 {
		y += m.border() + m.choice
	}
	return x, y
}

func (m *menu) resize(w *window) {
	width, height := m.list.size(m.lines)
	if m.x+width > w.width {
		m.x = max(w.width-width, 0)
	}
	if m.y+height > w.height {
		m.y = max(w.height-height, 0)
	}
}

// step selects the next item that the user can choose, around the end.
func (m *menu) step(by int) {
	n, old := len(m.list.Items), max(m.choice, 0)
	for {
		switch {
		case by < 0 && m.choice <= 0:
			m.choice = n - 1
		case by > 0 && m.choice == n-1:
			m.choice = 0
		default:
			m.choice += by
		}
		if m.list.canChoose(m.choice) || m.choice == old {
			return
		}
	}
}

// skip moves by five items that the user can choose, or up to an end.
func (m *menu) skip(by, end int) {
	for left := 5; left > 0; {
		m.choice += by
		if m.choice == end {
			return
		}
		if m.list.canChoose(m.choice) {
			left--
		}
	}
}

// settle moves the choice up to an end until the user can choose the item.
func (m *menu) settle(by, end int) {
	for !m.list.canChoose(m.choice) && m.choice != end {
		m.choice += by
	}
}

// key gives the menu a key. It returns true when the menu closes.
func (m *menu) key(c *client, e *keyEvent) bool {
	if e.key.IsMouse() {
		return m.mouse(c, e)
	}
	k := e.key &^ key.MaskFlags
	n := len(m.list.Items)
	for i := range n {
		if m.list.canChoose(i) && k == m.list.keys[i]&^key.MaskFlags {
			m.choice = i
			return m.choose(c)
		}
	}
	switch k {
	case key.BackTab, key.Up, 'k':
		m.step(-1)
	case key.Backspace:
		return m.flags&menuTab != 0
	case '\t':
		if m.flags&menuTab == 0 {
			return false
		}
		if m.choice == n-1 {
			return true
		}
		m.step(1)
	case key.Down, 'j':
		m.step(1)
	case key.PageUp, 'b' | key.Ctrl:
		if m.choice < 6 {
			m.choice = 0
		} else {
			m.skip(-1, 0)
		}
	case key.PageDown:
		if m.choice > n-6 {
			m.choice = n - 1
		} else {
			m.skip(1, n-1)
		}
		m.settle(-1, 0)
	case 'g', key.Home:
		m.choice = 0
		m.settle(1, n-1)
	case 'G', key.End:
		m.choice = n - 1
		m.settle(-1, 0)
	case '\r':
		return m.choose(c)
	case key.C0ESC, '[' | key.Ctrl, 'c' | key.Ctrl, 'g' | key.Ctrl, 'q':
		return true
	default:
		return false
	}
	m.window.redrawMenu()
	return false
}

func (m *menu) mouse(c *client, e *keyEvent) bool {
	b := e.mouse.B
	if m.flags&menuNoMouse != 0 {
		return b.Button() != key.Button1
	}
	// A move without a button looks like a release. It selects an item but never
	// closes the menu.
	release := b.IsRelease() && !b.IsDrag()
	press := !b.IsWheel() && !b.IsDrag()
	stay := m.flags&menuStayOpen != 0
	a := m.area()
	x, y := int64(e.mouse.X), int64(e.mouse.Y)
	top := int64(a.y + m.border())
	old := m.choice
	if x < int64(a.x) || x >= int64(a.x+a.width) || y < top || y >= top+int64(len(m.list.Items)) {
		if !stay && release || stay && press && !b.IsRelease() {
			return true
		}
		m.choice = -1
	} else {
		if !stay && release || stay && press {
			return m.choose(c)
		}
		m.choice = int(y - top)
	}
	if m.choice != old {
		m.window.redrawMenu()
	}
	return false
}

// choose runs the selected item. It returns true when the menu closes.
func (m *menu) choose(c *client) bool {
	if m.choice == -1 {
		return true
	}
	if !m.list.canChoose(m.choice) {
		return m.flags&menuStayOpen == 0
	}
	if done := m.done; done != nil {
		m.done = nil
		done(m.choice, m.list.keys[m.choice])
		return true
	}
	s := c.srv
	event := noEvent()
	if m.event.key != key.None {
		event.key, event.mouse = m.event.key, m.event.mouse
	}
	list, err := s.parser(c).String(nil, m.list.commands[m.choice])
	if err != nil {
		c.queue.append(s.errorItems(err.Error()))
	} else {
		c.queue.append(s.commandItems(list, newState(m.about, event, 0)))
	}
	return true
}

// leadingNumber returns the number at the start of a text, as strtol of C does.
func leadingNumber(text string) int64 {
	text = strings.TrimLeft(text, " \t\n\v\f\r")
	digits := strings.TrimLeft(text, "+-")
	negative := strings.HasPrefix(text, "-")
	if len(text)-len(digits) > 1 {
		return 0
	}
	var n int64
	for _, b := range []byte(digits) {
		if b < '0' || b > '9' {
			break
		}
		if n > (math.MaxInt64-9)/10 {
			n = math.MaxInt64
			break
		}
		n = n*10 + int64(b-'0')
	}
	if negative {
		return -n
	}
	return n
}
