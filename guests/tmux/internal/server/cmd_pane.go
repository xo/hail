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

package server

import (
	"math"
	"slices"

	"github.com/xo/hail/guests/tmux/internal/cmdlang"
	"github.com/xo/hail/guests/tmux/internal/key"
	"github.com/xo/hail/guests/tmux/internal/layout"
)

func (it *item) cmdKillPane(args *cmdlang.Args) result {
	t := &it.target
	w := t.link.window
	if args.Has('f') && !args.Has('a') {
		return it.fail(filterWithoutAll)
	}
	if !args.Has('a') {
		if t.pane == nil {
			return it.fail("no active pane to kill")
		}
		it.srv.killPane(t.pane)
		return resultNormal
	}
	w.endZoom()
	for _, p := range slices.Clone(w.panes) {
		if p != t.pane && it.matches(args, t.session, t.link, p) {
			w.closePane(p)
		}
	}
	w.redrawAll()
	return resultNormal
}

// endZoom ends the zoom and draws the window again.
func (w *window) endZoom() {
	if w.unzoom(true) {
		w.redrawAll()
	}
}

// restoreZoom is popZoom, and draws the window again.
func (w *window) restoreZoom() {
	if w.popZoom() {
		w.redrawAll()
	}
}

func (it *item) cmdLastPane(args *cmdlang.Args) result {
	w := it.target.link.window
	// The other pane can be one that nobody was in, as after split-window -d.
	var p *pane
	if len(w.last) > 0 {
		p = w.last[0]
	} else if len(w.panes) == 2 {
		p = w.stepPane(w.active, 1)
	}
	switch {
	case p == nil:
		return it.fail("no last pane")
	case args.Has('e'):
		p.setInput(true)
	case args.Has('d'):
		p.setInput(false)
	default:
		w.goTo(p, args.Has('Z'), func(moved bool) {
			if moved {
				it.state.current = targetOfLink(it.target.link, 0)
				w.redrawSelected()
			}
		})
	}
	return resultNormal
}

// goTo makes p the active pane. A zoom that hides p ends, and with keep it then
// goes to p. The function runs before that.
func (w *window) goTo(p *pane, keep bool, then func(moved bool)) {
	visible := w.modal != nil && p != w.modal || p.isVisible()
	if !visible && w.pushZoom(false, keep) {
		w.redrawAll()
	}
	w.redrawActiveSwitch(p, true)
	then(w.setActive(p, true))
	if !visible {
		w.restoreZoom()
	}
}

// setInput says whether keys go to the pane.
func (p *pane) setInput(on bool) {
	p.flags &^= paneInputOff
	if !on {
		p.flags |= paneInputOff
	}
	p.window.redrawBorders()
	p.window.redrawStatus()
}

// redrawSelected draws what changes with the active pane. In a client that is
// smaller than the window, the visible part can move.
func (w *window) redrawSelected() {
	for _, c := range w.srv.clients {
		if c.session == nil || c.flags&clientControl != 0 {
			continue
		}
		shows := c.session.current.window == w
		if shows && c.isSmallerThan(w) {
			c.redraw()
			continue
		}
		if shows {
			c.flags |= clientRedrawBorders
		}
		if c.session.has(w) {
			c.flags |= clientRedrawStatus
		}
	}
}

func (c *client) isSmallerThan(w *window) bool {
	width, height := c.tty.size()
	return width-c.sideStatusWidth() < w.width || height-c.statusLines() < w.height
}

func (it *item) cmdSelectPane(args *cmdlang.Args) result {
	l, p := it.target.link, it.target.pane
	w := l.window
	if args.Has('l') {
		return it.cmdLastPane(args)
	}
	if args.Has('m') || args.Has('M') {
		return it.markPane(args)
	}
	if text, ok := args.Get('P'); ok {
		p.setWindowStyle(text)
	}
	if args.Has('g') {
		it.printf("%s", p.options.Text("window-style"))
		return resultNormal
	}
	for _, f := range []struct {
		name byte
		to   direction
	}{{'L', directionLeft}, {'R', directionRight}, {'U', directionUp}, {'D', directionDown}} {
		if args.Has(f.name) {
			w.pushZoom(false, true)
			p = p.neighbor(f.to)
			w.popZoom()
			break
		}
	}
	if p == nil {
		return resultNormal
	}
	if args.Has('e') || args.Has('d') {
		p.setInput(args.Has('e'))
		return resultNormal
	}
	if title, ok := args.Get('T'); ok {
		if !args.Has('n') {
			title = it.expand(title)
		}
		if p.base.SetTitle(title, false) {
			p.fireTitle(title)
			w.redrawBorders()
			w.redrawStatus()
		}
		return resultNormal
	}
	if p == w.active {
		w.redrawActiveSwitch(p, true)
		return resultNormal
	}
	w.goTo(p, args.Has('Z'), func(moved bool) {
		if moved {
			it.state.current = targetOfLinkPane(l, p, 0)
		}
		it.fireHook(&it.state.current, "after-select-pane")
		w.redrawSelected()
	})
	return resultNormal
}

// markPane sets the mark on the pane, or takes it away.
func (it *item) markPane(args *cmdlang.Args) result {
	s, t := it.srv, &it.target
	p := t.pane
	if args.Has('m') && !p.isVisible() {
		return resultNormal
	}
	var last *pane
	if s.checkMarked() {
		last = s.marked.pane
	}
	marked := last == p && s.marked.session == t.session && s.marked.link == t.link
	if args.Has('M') || marked {
		s.clearMarked()
	} else {
		s.marked = target{session: t.session, link: t.link, window: t.link.window, pane: p, index: -1}
	}
	now := s.marked.pane

	e := &payload{}
	about := p
	switch {
	case now != nil:
		about = now
		e.setPane("new_pane", now)
	case last != nil:
		about = last
	}
	e.setTarget(targetOfPane(about, 0))
	e.setPane("pane", about)
	e.setWindow("window", about.window)
	if last != nil {
		e.setPane("old_pane", last)
	}
	e.setInt("marked", number(now != nil))
	s.fire("marked-pane-changed", e)

	for _, p := range []*pane{last, now} {
		if p != nil {
			p.flags |= paneRedraw | paneStyleChanged | paneThemeChanged
			p.window.redrawBorders()
			p.window.redrawStatus()
		}
	}
	return resultNormal
}

func (it *item) cmdSwapPane(args *cmdlang.Args) result {
	from, to := it.source.link, it.target.link
	src, dst := from.window, to.window
	p, q := it.source.pane, it.target.pane
	if p == src.modal || q == dst.modal {
		return it.fail("pane is modal")
	}
	if dst.pushZoom(false, args.Has('Z')) {
		dst.redrawAll()
	}
	if down := args.Has('D'); down || args.Has('U') {
		if q.isFloating() {
			way := "up"
			if down {
				way = "down"
			}
			it.errorf("cannot swap %s on floating pane", way)
			dst.restoreZoom()
			return resultError
		}
		src = dst
		p = q.nextTiled(down)
	}
	if src != dst && src.pushZoom(false, args.Has('Z')) {
		src.redrawAll()
	}
	if p != q {
		p.swap(q, !args.Has('d'))
		if src != dst {
			p.fireMoved(src, from.index, dst, to.index)
			q.fireMoved(dst, to.index, src, from.index)
		}
		it.srv.fireWindow("window-layout-changed", src)
		if src != dst {
			it.srv.fireWindow("window-layout-changed", dst)
		}
	}
	src.restoreZoom()
	if src != dst {
		dst.restoreZoom()
	}
	return resultNormal
}

// nextTiled returns the next tiled pane, or the one before, around the end.
func (p *pane) nextTiled(forward bool) *pane {
	step := -1
	if forward {
		step = 1
	}
	o := p.window.stepPane(p, step)
	for o != p && o.isFloating() {
		o = p.window.stepPane(o, step)
	}
	return o
}

// swap exchanges the places of two panes. With activate, they become active in
// their new windows.
func (p *pane) swap(q *pane, activate bool) {
	src, dst, s := p.window, q.window, p.srv()
	s.forgetMousePane(p)
	s.forgetMousePane(q)
	exchange := func(a, b []*pane) {
		i, j := slices.Index(a, p), slices.Index(b, q)
		a[i], b[j] = q, p
	}
	exchange(src.panes, dst.panes)
	exchange(src.front, dst.front)
	layout.Swap(src.layout, p, dst.layout, q)
	p.setWindow(dst)
	q.setWindow(src)
	a, b := area{p.x, p.y, p.width, p.height}, area{q.x, q.y, q.width, q.height}
	p.x, p.y = b.x, b.y
	p.resize(b.width, b.height)
	q.x, q.y = a.x, a.y
	q.resize(a.width, a.height)

	if (p.flags^q.flags)&paneAlwaysOnTop != 0 {
		src.fixFront()
		if src != dst {
			dst.fixFront()
		}
	}
	if src == dst {
		if activate {
			src.setActive(q, true)
		}
	} else {
		src.dropLast(p)
		dst.dropLast(q)
		if activate || src.active == p {
			src.setActive(q, true)
			src.dropLast(p)
		}
		if activate || dst.active == q {
			dst.setActive(p, true)
			dst.dropLast(q)
		}
		if src.modalLast == p {
			src.modalLast = nil
		}
		if dst.modalLast == q {
			dst.modalLast = nil
		}
		p.palette.SetDefaults(p.options.Colours("pane-colours"))
		q.palette.SetDefaults(q.options.Colours("pane-colours"))
		src.layout.FixPanes()
		src.invalidateScene()
		src.redrawAll()
	}
	dst.layout.FixPanes()
	dst.invalidateScene()
	dst.redrawAll()
}

// setWindow says which window the pane is in now. The caller changes the lists
// of the windows.
func (p *pane) setWindow(w *window) {
	p.window = w
	p.options.SetParent(w.options)
	p.flags |= paneStyleChanged | paneThemeChanged
}

func (p *pane) fireMoved(from *window, oldIndex int, to *window, index int) {
	e := &payload{}
	e.setTarget(targetOfPane(p, 0))
	e.setPane("pane", p)
	e.setWindow("window", to)
	e.setWindow("old_window", from)
	e.setWindow("new_window", to)
	e.setInt("old_window_index", oldIndex)
	e.setInt("window_index", index)
	e.setInt("new_window_index", index)
	p.srv().fire("pane-moved", e)
}

func (it *item) cmdResizePane(args *cmdlang.Args) result {
	p := it.target.pane
	w := it.target.link.window
	switch {
	case args.Has('T'):
		if len(p.modes) > 0 {
			return resultNormal
		}
		n := min(p.base.SY()-1-p.base.Y, p.base.Grid.HSize)
		p.base.Grid.RemoveHistory(n)
		p.base.Y += n
		p.flags |= paneRedraw
		return resultNormal
	case args.Has('M'):
		return it.dragBorder()
	case args.Has('Z'):
		if w.flags&windowZoomed != 0 {
			w.unzoom(true)
		} else {
			w.zoom(p)
		}
		w.redrawAll()
		return resultNormal
	}
	if !p.isFloating() {
		w.endZoom()
	}
	if err := it.resizePaneTo(args, w, p); err != nil {
		return it.fail("%s %v", err.what, err.err)
	}
	for _, f := range []struct {
		name  byte
		kind  layout.Type
		start bool
	}{
		{'U', layout.TopBottom, true}, {'D', layout.TopBottom, false},
		{'L', layout.LeftRight, true}, {'R', layout.LeftRight, false},
	} {
		if !args.Has(f.name) {
			continue
		}
		text, ok := args.Get(f.name)
		if !ok {
			if text, ok = args.Text(0); !ok {
				text = "1"
			}
		}
		n, err := cmdlang.ParseNumber(text, math.MinInt32, math.MaxInt32)
		if err != nil {
			return it.fail("adjustment %v", err)
		}
		if p.isFloating() {
			if err := w.layout.ResizeFloating(p, f.kind, int(n), f.start); err != nil {
				return it.fail("adjustment %v", err)
			}
			continue
		}
		if f.start {
			n = -n
		}
		w.layout.ResizePane(p, f.kind, int(n), true)
	}
	if c := w.layout.Cell(p); c != nil && c.Parent() != nil {
		w.layout.FixOffsets()
	}
	w.layout.FixPanes()
	it.srv.fireWindow("window-layout-changed", w)
	w.redrawAll()
	return resultNormal
}

// sizeError is an error of an argument, after the name of what it gives.
type sizeError struct {
	what string
	err  error
}

// resizePaneTo gives the pane the sizes of the flags -x and -y.
func (it *item) resizePaneTo(args *cmdlang.Args, w *window, p *pane) *sizeError {
	for _, f := range []struct {
		name byte
		what string
		kind layout.Type
	}{{'x', "width", layout.LeftRight}, {'y', "height", layout.TopBottom}} {
		if !args.Has(f.name) {
			continue
		}
		whole := w.width
		if f.name == 'y' {
			whole = w.height
		}
		n, err := args.Percentage(f.name, 0, layout.PaneMaximum, int64(whole), nil)
		if err != nil {
			return &sizeError{f.what, err}
		}
		size := int(n)
		if p.isFloating() {
			if err := w.layout.ResizeFloatingTo(p, f.kind, size); err != nil {
				return &sizeError{"size", err}
			}
			continue
		}
		if f.name == 'y' && !w.bordersSeparate() {
			// The line with the status of the pane is a part of its cell.
			switch w.paneStatus() {
			case paneStatusTop:
				size += number(p.y == 1)
			case paneStatusBottom:
				size += number(p.y+p.height == w.height-1)
			}
		}
		w.layout.ResizePaneTo(p, f.kind, size)
	}
	return nil
}

// dragBorder starts to resize or move a pane with the mouse.
func (it *item) dragBorder() result {
	c, m := it.client, &it.state.event.mouse
	if !m.Valid {
		return resultNormal
	}
	ses, _, p := it.srv.mousePane(m)
	if p == nil || c == nil || c.session != ses {
		return resultNormal
	}
	if !p.isFloating() {
		c.mouse.dragUpdate = (*client).dragTiled
		c.dragTiled(m)
		return resultNormal
	}
	w := it.target.link.window
	w.redrawActiveSwitch(p, true)
	w.setActive(p, true)
	c.mouse.dragUpdate = (*client).dragFloating
	c.dragFloating(m)
	return resultNormal
}

// dragTiled moves the borders at the place of the mouse. Near a corner these are
// two.
func (c *client) dragTiled(m *key.MouseEvent) {
	_, l := c.srv.mouseWindow(m)
	if l == nil {
		c.mouse.dragUpdate = nil
		return
	}
	w := l.window
	x, y := windowPoint(m, false)
	oldX, oldY := windowPoint(m, true)
	var cells []*layout.Cell[*pane]
	for _, d := range [][2]int{{0, 0}, {0, 1}, {1, 0}, {0, -1}, {-1, 0}} {
		if found := w.layout.BorderAt(oldX+d[0], oldY+d[1]); found != nil && !slices.Contains(cells, found) {
			cells = append(cells, found)
		}
	}
	resized := false
	for _, found := range cells {
		t := found.Parent().Type()
		switch {
		case y != oldY && t == layout.TopBottom:
			w.layout.ResizeCell(found, y-oldY, false)
		case x != oldX && t == layout.LeftRight:
			w.layout.ResizeCell(found, x-oldX, false)
		default:
			continue
		}
		resized = true
	}
	if resized {
		w.redrawAll()
	}
}

// dragFloating moves a floating pane by its top border, and resizes it by any
// other border. A corner does both directions. On the bottom border, the first
// two and the last two cells are corners.
func (c *client) dragFloating(m *key.MouseEvent) {
	_, l, p := c.srv.mousePane(m)
	if p == nil {
		c.mouse.dragUpdate = nil
		return
	}
	w := l.window
	old := area{p.x, p.y, p.width, p.height}
	left, right, top, bottom := p.x-1, p.x+p.width, p.y-1, p.y+p.height
	if p.scrollbarReserve() {
		bar := p.scrollbarStyle.Width + p.scrollbarStyle.Pad
		if w.scrollbarsPosition == scrollbarsLeft {
			left -= bar
		} else {
			right += bar
		}
	}
	x, y, ok := c.visiblePoint(m)
	if !ok {
		return
	}

	// The grabbed cell stays on its border.
	fromX, fromY := c.mouse.dragX, c.mouse.dragY
	dx, dy := x-fromX, y-fromY
	atBottom := fromY == bottom
	atTop := fromY == top
	atLeft := fromX == left || atBottom && fromX == left+1
	atRight := fromX == right || atBottom && fromX == right-1
	g := w.layout.Cell(p).Geometry()
	switch {
	case atTop && fromX == left:
		g.Width, g.Height = max(g.Width-dx, layout.PaneMinimum), max(g.Height-dy, layout.PaneMinimum)
		g.X, g.Y = g.X+dx, g.Y+dy
	case atTop && fromX == right:
		g.Width, g.Height = max(g.Width+dx, layout.PaneMinimum), max(g.Height-dy, layout.PaneMinimum)
		g.Y += dy
	case atBottom && atLeft:
		g.Width = max(g.Width-dx, layout.PaneMinimum)
		if g.Height += dy; g.Height < layout.PaneMinimum {
			return
		}
		g.X += dx
	case atBottom && atRight:
		g.Width, g.Height = max(g.Width+dx, layout.PaneMinimum), max(g.Height+dy, layout.PaneMinimum)
	case atRight:
		g.Width += dx
	case atLeft:
		g.Width -= dx
		g.X += dx
	case atBottom:
		g.Height += dy
	case atTop:
		g.X, g.Y = g.X+dx, g.Y+dy
	default:
		return
	}
	if g.Width < layout.PaneMinimum || g.Height < layout.PaneMinimum {
		return
	}
	w.layout.Place(p, g)
	w.layout.FixPanes()

	// The grabbed place follows only the borders that move.
	c.mouse.dragX += p.x - old.x
	c.mouse.dragY += p.y - old.y
	if atRight {
		c.mouse.dragX += p.width - old.width
	}
	if atBottom {
		c.mouse.dragY += p.height - old.height
	}
	p.redrawFloating(old)
	w.redrawBorders()
}

// visiblePoint returns the place of an event in the window, kept inside the part
// that the client shows.
func (c *client) visiblePoint(m *key.MouseEvent) (x, y int, ok bool) {
	a := c.windowOffset()
	if a.width == 0 || a.height == 0 {
		return 0, 0, false
	}
	x, y = int(m.X), int(m.Y)
	if m.SideAt == 0 {
		x -= int(m.SideWidth)
	}
	if m.StatusAt == 0 {
		y -= int(m.StatusLines)
	}
	return min(max(x, 0), a.width-1) + a.x, min(max(y, 0), a.height-1) + a.y, true
}
