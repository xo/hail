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
	"errors"
	"math"
	"strconv"

	"github.com/xo/hail/guests/tmux/internal/cmdlang"
	"github.com/xo/hail/guests/tmux/internal/environ"
	"github.com/xo/hail/guests/tmux/internal/key"
	"github.com/xo/hail/guests/tmux/internal/layout"
	"github.com/xo/hail/guests/tmux/internal/options"
	"github.com/xo/hail/guests/tmux/internal/screen"
	"github.com/xo/hail/guests/tmux/internal/style"
)

// placement finds the place of a menu or a popup of some size.
type placement struct {
	item          *item
	client        *client
	window        *window
	formats       *formats
	width, height int
}

func (l *placement) add(name string, n int) { l.formats.add("popup_"+name, strconv.Itoa(n)) }

// addUnsigned is for a number that has no sign in C tmux. A place left of the
// window is a very large one then, and so the menu goes to the other side.
func (l *placement) addUnsigned(name string, n int) {
	l.formats.add("popup_"+name, strconv.FormatUint(uint64(uint32(n)), 10)) //nolint:gosec // it wraps around
}

// mousePlace returns the place of the mouse in the window.
func (l *placement) mousePlace(m *key.MouseEvent) (x, y int) {
	o := l.client.windowOffset()
	x, y = int(m.X), int(m.Y)
	switch side := int(m.SideWidth); {
	case m.SideAt == 0:
		x = max(x-side, 0) + o.x
	case m.SideAt > 0 && x >= m.SideAt:
		x = o.x + o.width - 1
	default:
		x += o.x
	}
	switch lines := int(m.StatusLines); {
	case m.StatusAt == 0:
		y = max(y-lines, 0) + o.y
	case m.StatusAt > 0 && y >= m.StatusAt:
		y = o.y + o.height - 1
	default:
		y += o.y
	}
	return x, y
}

// windowRange returns the range of a window in a status line.
func windowRange(ranges style.Ranges, index int) (style.Range, bool) {
	for _, r := range ranges {
		if r.Type == style.RangeWindow && int64(r.Argument) == int64(index) {
			return r, true
		}
	}
	return style.Range{}, false
}

// addStatus adds the place of the window in the status lines.
func (l *placement) addStatus(m *key.MouseEvent) {
	c, index := l.client, l.item.target.link.index
	o := c.windowOffset()
	at, lines := c.statusAt(), c.statusLines()
	found := false
	if at != -1 && lines != 0 {
		y := l.window.height
		if at == 0 {
			y = l.height
		}
		for i := range min(lines, maxStatusLines) {
			var r style.Range
			if r, found = windowRange(c.status.lines[i].ranges, index); found {
				l.addUnsigned("window_status_line_x", r.Start+o.x)
				l.addUnsigned("window_status_line_y", y)
				break
			}
		}
		l.addUnsigned("status_line_y", y)
	}

	side := c.sideStatusAt()
	if side == -1 {
		return
	}
	top := 0
	if at == 0 {
		top = lines
	}
	var r style.Range
	x, y := int(m.X), int(m.Y)
	if m.Valid && x >= side && x < side+c.sideStatusWidth() && y >= top && y-top < c.sideStatusRows() {
		var ok bool
		r, ok = c.sideStatusRange(x-side, y-top)
		if !ok || r.Type != style.RangeWindow || int64(r.Argument) != int64(index) {
			return
		}
	} else {
		if found {
			return
		}
		if r, found = windowRange(c.sideStatus.ranges, index); !found {
			return
		}
	}
	x = o.x
	if side != 0 && o.width > l.width {
		x += o.width - l.width
	}
	l.addUnsigned("window_status_line_x", x)
	l.addUnsigned("window_status_line_y", o.y+r.Row+l.height)
}

// placeMenu returns the place that the flags -x and -y ask for.
func (it *item) placeMenu(args *cmdlang.Args, width, height int) (x, y int) {
	p, m := it.target.pane, &it.state.event.mouse
	w := it.target.window
	if m.Valid {
		w = it.targetClient.session.current.window
	}
	l := &placement{
		item: it, client: it.targetClient, window: w, formats: it.targetFormats(0), width: width, height: height,
	}
	maxX, maxY := max(w.width-width, 0), max(w.height-height, 0)
	below := func(name string, n int) {
		if n >= w.height {
			n = maxY
		}
		l.add(name, n)
	}

	var mouseX, mouseY int
	if m.Valid {
		mouseX, mouseY = l.mousePlace(m)
		l.add("mouse_x", mouseX)
		l.add("mouse_y", mouseY)
	}
	l.addUnsigned("last_x", w.menuLastX)
	l.addUnsigned("last_y", w.menuLastY+height)
	l.addStatus(m)
	l.add("width", width)
	l.add("height", height)
	l.add("centre_x", max((w.width-1)/2-width/2, 0))
	below("centre_y", (w.height-1)/2+height/2)
	if m.Valid {
		l.add("mouse_centre_x", max(mouseX-width/2, 0))
		if n := mouseY - height/2; n+height >= w.height {
			l.add("mouse_centre_y", maxY)
		} else {
			l.add("mouse_centre_y", n)
		}
		l.add("mouse_top", min(mouseY+height, w.height-1))
		l.add("mouse_bottom", max(mouseY-height, 0))
	}
	below("pane_top", int(uint32(p.y+height))) //nolint:gosec // it wraps around as in C tmux
	l.addUnsigned("pane_bottom", p.y+p.height)
	l.addUnsigned("pane_left", p.x)
	l.add("pane_right", max(p.x+p.width-width, 0))

	n := l.expand(args, 'x', map[string]string{
		"C": "centre_x", "R": "pane_right", "P": "pane_left", "M": "mouse_centre_x", "L": "last_x",
		"W": "window_status_line_x",
	})
	x = int(min(max(n, 0), int64(maxX)))
	n = l.expand(args, 'y', map[string]string{
		"C": "centre_y", "P": "pane_bottom", "M": "mouse_top", "L": "last_y", "S": "status_line_y",
		"W": "window_status_line_y",
	})
	y = int(min(max(n-int64(height), 0), int64(maxY)))
	it.srv.log.Printf("menu of %dx%d at %d,%d", width, height, x, y)
	return x, y
}

// expand returns the number that a flag gives. names holds the short names of
// the formats.
func (l *placement) expand(args *cmdlang.Args, flag byte, names map[string]string) int64 {
	text, ok := args.Get(flag)
	if !ok {
		text = "C"
	}
	if name, ok := names[text]; ok {
		text = "#{popup_" + name + "}"
	}
	return leadingNumber(l.formats.expand(text))
}

// textFlag returns the value of a flag, or nil.
func textFlag(args *cmdlang.Args, flag byte) *string {
	if text, ok := args.Get(flag); ok {
		return &text
	}
	return nil
}

func (it *item) cmdDisplayMenu(args *cmdlang.Args) result {
	s, t, tc := it.srv, &it.target, it.targetClient
	choice := 0
	if text, ok := args.Get('C'); ok {
		choice = -1
		if text != "-" {
			n, err := args.Number('C', 0, math.MaxUint32, nil)
			if err != nil {
				return it.fail("starting choice %v", err)
			}
			choice = int(int32(n)) //nolint:gosec // it wraps around as in C tmux
		}
	}
	title := ""
	if text, ok := args.Get('T'); ok {
		title = it.expand(text)
	}
	list := s.newMenuList(title)
	values := args.Vector()
	for len(values) > 0 {
		m := menuItem{name: values[0]}
		if m.name == "" {
			values = values[1:]
		} else {
			if len(values) < 3 {
				return it.fail("not enough arguments")
			}
			m.key, m.command = key.Parse(values[1], keyChars{s.chars}), values[2]
			values = values[3:]
		}
		list.add(m, it, tc, t)
	}
	if len(list.Items) == 0 {
		return resultNormal
	}
	lines := t.window.options.Number("menu-border-lines")
	if text, ok := args.Get('b'); ok {
		var err error
		if lines, err = options.Lookup("menu-border-lines").Choice(text); err != nil {
			return it.fail("menu-border-lines %v", err)
		}
	}
	cfg := menuConfig{
		list: list, choice: choice, item: it, client: tc, lines: screen.BoxLines(lines), target: t, //nolint:gosec // a choice
		styles: menuStyles{textFlag(args, 's'), textFlag(args, 'H'), textFlag(args, 'S')},
	}
	width, height := list.size(cfg.lines)
	cfg.x, cfg.y = it.placeMenu(args, width, height)
	if args.Has('O') {
		cfg.flags |= menuStayOpen
	}
	if !it.state.event.mouse.Valid && !args.Has('M') {
		cfg.flags |= menuNoMouse
	}
	s.showMenu(cfg)
	return resultNormal
}

// popupLines returns the lines around a popup. The names that only a menu has
// stand for others.
func popupLines(args *cmdlang.Args) (int64, error) {
	if args.Has('B') {
		return paneLinesNone, nil
	}
	text, ok := args.Get('b')
	switch {
	case !ok, text == "rounded":
		text = "single"
	case text == "padded":
		text = "spaces"
	}
	return options.Lookup("pane-border-lines").Choice(text) //nolint:wrapcheck // the caller adds the name
}

// popupRemain returns the value of remain-on-exit for a popup.
func popupRemain(args *cmdlang.Args) int64 {
	exit, wait := args.Count('E'), args.Has('k')
	switch {
	case exit > 1 && wait:
		return remainKeyFailed
	case exit > 1:
		return remainFailed
	case exit == 1:
		return remainOff
	case wait:
		return remainKey
	}
	return remainOn
}

// popupSize returns the size of a popup with its border, and false when it is
// too small to show.
func (w *window) popupSize(args *cmdlang.Args, border bool) (width, height int, ok bool, err error) {
	size := func(flag byte, name string, full int) (int, error) {
		if !args.Has(flag) {
			return full / 2, nil
		}
		n, err := args.Percentage(flag, 1, int64(full), int64(full), nil)
		if err != nil {
			return 0, errors.New(name + " " + err.Error())
		}
		return int(n), nil
	}
	if height, err = size('h', "height", w.height); err != nil {
		return 0, 0, false, err
	}
	if width, err = size('w', "width", w.width); err != nil {
		return 0, 0, false, err
	}
	least := 1
	if border {
		least = 3
	}
	return width, height, width >= least && height >= least, nil
}

func (it *item) cmdDisplayPopup(args *cmdlang.Args) result {
	s, t, tc := it.srv, &it.target, it.targetClient
	w := t.link.window
	if args.Has('C') {
		if w.modal != nil {
			s.killPane(w.modal)
		}
		return resultNormal
	}
	if tc.flags&clientControl != 0 || w.modal != nil {
		return resultNormal
	}
	lines, err := popupLines(args)
	if err != nil {
		return it.fail("pane-border-lines %v", err)
	}
	width, height, ok, err := w.popupSize(args, lines != paneLinesNone)
	if err != nil {
		return it.fail("%v", err)
	}
	if !ok {
		return resultNormal
	}
	x, y := it.placeMenu(args, width, height)
	g := layout.Geometry{X: x, Y: y, Width: width, Height: height}
	if lines != paneLinesNone {
		g = layout.Geometry{X: x + 1, Y: y + 1, Width: width - 2, Height: height - 2}
	}

	env := &environ.Env{}
	for _, v := range args.FlagValues('e') {
		env.Put(v.Text, 0)
	}
	w.pushZoom(false, true)
	sp := &spawn{
		item: it, session: t.session, link: t.link, client: tc, pane: t.pane, cell: w.layout.FloatingCell(t.pane, g),
		environ: env, index: -1, flags: spawnFloating | spawnModal | spawnAlwaysOnTop,
	}
	sp.cwd, sp.hasCwd = args.Get('d')
	if text, _ := args.Text(0); args.Len() != 1 || text != "" {
		sp.args = args.Vector()
	}
	p, err := sp.newPane()
	w.popZoom()
	if err != nil {
		return it.fail("create pane failed: %v", err)
	}
	p.flags |= paneCaptureKeys
	if !args.Has('E') {
		p.flags |= paneCloseOnCancel
	}
	o := p.options
	o.SetNumber("pane-border-lines", lines)
	o.SetNumber("remain-on-exit", popupRemain(args))
	o.SetText("remain-on-exit-format", "", false)
	if text, ok := args.Get('s'); ok {
		o.SetText("window-style", text, false)
		o.SetText("window-active-style", text, false)
		p.flags |= paneRedraw | paneStyleChanged | paneThemeChanged
	}
	if text, ok := args.Get('S'); ok {
		o.SetText("pane-border-style", text, false)
		o.SetText("pane-active-border-style", text, false)
	}
	if text, ok := args.Get('T'); ok {
		it.titlePopup(p, it.expand(text))
	}
	p.waitItem = it
	s.redrawSession(t.session)
	return resultWaitBackground
}

// titlePopup shows a title in the border of a popup.
func (it *item) titlePopup(p *pane, title string) {
	p.options.SetNumber("pane-border-status", paneStatusTop)
	p.options.SetText("pane-border-format", "#{pane_title}", false)
	p.base.SetTitle(title, false)
	e := &payload{}
	e.setTarget(targetOfPane(p, 0))
	e.setPane("pane", p)
	e.setWindow("window", p.window)
	e.setString("new_title", title)
	it.srv.fire("pane-title-changed", e)
}
