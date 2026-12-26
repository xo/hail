/*
 * Copyright (c) 2011 George Nachman <tmux@georgester.com>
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

func (it *item) cmdBreakPane(args *cmdlang.Args) result {
	s, tc := it.srv, it.targetClient
	l, p := it.source.link, it.source.pane
	src, dst := it.source.session, it.target.session
	w, index, oldIndex := l.window, it.target.index, l.index
	if p == w.modal {
		return it.fail("pane is modal")
	}
	if args.Has('W') {
		return it.floatPane(args, w, p)
	}
	text, hasName := args.Get('n')
	name := ""
	if hasName {
		var err error
		if name, err = checkedName(text, "window"); err != nil {
			return it.fail("%v", err)
		}
	}
	if args.Has('a') || args.Has('b') {
		var ok bool
		if index, ok = dst.makeSpace(it.target.link, args.Has('b')); !ok {
			return resultError
		}
	}
	w.endZoom()

	if len(w.panes) == 1 {
		// The window itself moves.
		if err := s.linkWindow(l, dst, index, false, !args.Has('d')); err != nil {
			return it.fail("%v", err)
		}
		if hasName {
			w.setName(text, false)
			w.options.SetNumber("automatic-rename", 0)
		}
		s.unlinkWindow(l)
		if l = dst.links.findWindow(w); l == nil {
			return resultError
		}
		p.fireMoved(w, oldIndex, w, l.index)
		it.printPlace(args, dst, l, p)
		return resultNormal
	}
	if index != -1 && dst.links.find(index) != nil {
		return it.fail("index in use: %d", index)
	}

	var floating *layout.Geometry
	if p.isFloating() {
		g := w.layout.Cell(p).Geometry()
		floating = &g
	}
	s.forgetMousePane(p)
	w.lostPane(p)
	w.takePane(p)
	w.layout.Close(p)

	n := s.newWindow(windowSize{w.width, w.height, w.xpixel, w.ypixel})
	p.setWindow(n)
	n.panes, n.front = []*pane{p}, []*pane{p}
	n.active, n.latest = p, tc
	if hasName {
		n.name = name
		n.options.SetNumber("automatic-rename", 0)
	} else {
		n.name = p.defaultWindowName()
	}
	n.setFillCells()
	if index == -1 {
		index = -1 - int(dst.options.Number("base-index"))
	}
	l, err := dst.attach(n, index)
	if err != nil {
		return it.fail("%v", err) // the number is free, so this cannot be
	}
	if floating != nil {
		n.layout.InitFloating(p, *floating)
	} else {
		n.layout.Init(p)
	}
	p.flags |= paneChanged
	p.palette.SetDefaults(p.options.Colours("pane-colours"))
	s.fireWindow("window-created", n)
	p.fireMoved(w, oldIndex, n, l.index)
	if !args.Has('d') {
		dst.selectIndex(l.index)
		it.state.current = targetOfSession(dst, 0)
	}
	s.redrawSession(src)
	if src != dst {
		s.redrawSession(dst)
	}
	src.redrawGroupStatus()
	if src != dst {
		dst.redrawGroupStatus()
	}
	it.printPlace(args, dst, l, p)
	return resultNormal
}

// floatPane makes a tiled pane float in its window.
func (it *item) floatPane(args *cmdlang.Args, w *window, p *pane) result {
	if p.isFloating() {
		return it.fail("pane is already floating")
	}
	if w.flags&windowZoomed != 0 {
		return it.fail("can't float a pane while window is zoomed")
	}
	border := w.options.Number("pane-border-lines") != paneLinesNone
	g, err := w.layout.FloatingGeometry(p, args, border, it.expand)
	if err != nil {
		return it.fail("failed to float pane: %v", err)
	}
	w.layout.Float(p, g)
	p.raise()
	it.changedKind(args, w, p)
	return resultNormal
}

// changedKind ends a command that made a floating pane of a tiled one, or the
// other way.
func (it *item) changedKind(args *cmdlang.Args, w *window, p *pane) {
	if !args.Has('d') {
		w.setActive(p, true)
	}
	w.layout.FixOffsets()
	w.layout.FixPanes()
	w.invalidateScene()
	it.srv.fireWindow("window-layout-changed", w)
	w.redrawAll()
}

// tilePane puts a floating pane back among the tiled ones.
func (it *item) tilePane(args *cmdlang.Args, w *window, p *pane) result {
	w.layout.Tile(p)
	w.front = append(slices.DeleteFunc(w.front, func(o *pane) bool { return o == p }), p)
	it.changedKind(args, w, p)
	return resultNormal
}

func (it *item) cmdMovePane(args *cmdlang.Args) result {
	p := it.target.pane
	if args.Has('W') {
		return it.cmdJoinPane(args)
	}
	if args.Has('M') {
		return it.dragPane()
	}
	if !slices.ContainsFunc([]byte("PzXYUDLR"), args.Has) {
		return it.cmdJoinPane(args)
	}
	if !p.isFloating() {
		return it.fail("pane is not floating")
	}
	if position, ok := args.Get('P'); ok {
		return it.placePane(p, position)
	}
	if text, ok := args.Get('z'); ok {
		return it.stackPane(p, text)
	}
	return it.shiftPane(args, p)
}

// before returns the pane before p in the order from the front, or nil.
func (p *pane) before() *pane {
	if i := slices.Index(p.window.front, p); i > 0 {
		return p.window.front[i-1]
	}
	return nil
}

// moveBeside puts the pane before or behind another one.
func (p *pane) moveBeside(o *pane, behind bool) {
	w := p.window
	w.front = slices.DeleteFunc(w.front, func(o *pane) bool { return o == p })
	w.front = slices.Insert(w.front, slices.Index(w.front, o)+number(behind), p)
}

// placePane moves a floating pane to a position with a name.
func (it *item) placePane(p *pane, position string) result {
	w := p.window
	g := w.layout.Cell(p).Geometry()
	was, before := g, p.before()
	switch position {
	case "front":
		p.raise()
	case "back":
		p.lower()
	case "forward", "forward-loop":
		if o := p.neighborInFront(true); o != nil {
			p.moveBeside(o, false)
		} else if position == "forward-loop" {
			p.lower()
		}
	case "backward", "backward-loop":
		if o := p.neighborInFront(false); o != nil {
			p.moveBeside(o, true)
		} else if position == "backward-loop" {
			p.raise()
		}
	default:
		if p.flags&paneZoomed != 0 {
			return it.fail("pane is zoomed")
		}
		var ok bool
		if g, ok = p.positioned(g, position); !ok {
			return it.fail("unknown position: %s", position)
		}
	}
	if g != was {
		w.layout.Place(p, g)
		w.layout.FixPanes()
	} else if before == p.before() {
		return resultNormal
	}
	w.invalidateScene()
	it.srv.fireWindow("window-layout-changed", w)
	w.redrawAll()
	return resultNormal
}

// positioned returns the place of a pane for the name of a position.
func (p *pane) positioned(g layout.Geometry, position string) (layout.Geometry, bool) {
	w := p.window
	border := number(p.borderLines() != paneLinesNone)
	right, bottom := w.width-g.Width-border, w.height-g.Height-border
	middleX, middleY := (w.width-g.Width)/2, (w.height-g.Height)/2
	// These are around the middle of a quarter of the window.
	leftX, rightX := w.width/4-g.Width/2, 3*w.width/4-g.Width/2
	topY, bottomY := w.height/4-g.Height/2, 3*w.height/4-g.Height/2
	switch position {
	case "top-left":
		g.X, g.Y = border, border
	case "top-centre", "top-center":
		g.X, g.Y = middleX, border
	case "top-right":
		g.X, g.Y = right, border
	case "centre-left", "center-left":
		g.X, g.Y = border, middleY
	case "centre", "center":
		g.X, g.Y = middleX, middleY
	case "centre-right", "center-right":
		g.X, g.Y = right, middleY
	case "bottom-left":
		g.X, g.Y = border, bottom
	case "bottom-centre", "bottom-center":
		g.X, g.Y = middleX, bottom
	case "bottom-right":
		g.X, g.Y = right, bottom
	case "top-left-centre", "top-left-center":
		g.X, g.Y = leftX, topY
	case "top-right-centre", "top-right-center":
		g.X, g.Y = rightX, topY
	case "bottom-left-centre", "bottom-left-center":
		g.X, g.Y = leftX, bottomY
	case "bottom-right-centre", "bottom-right-center":
		g.X, g.Y = rightX, bottomY
	default:
		return g, false
	}
	return g, true
}

// shiftPane moves a floating pane by its flags for a place or a distance.
func (it *item) shiftPane(args *cmdlang.Args, p *pane) result {
	w := p.window
	if p.flags&paneZoomed != 0 {
		return it.fail("pane is zoomed")
	}
	g := w.layout.Cell(p).Geometry()
	was := g
	border := number(p.borderLines() != paneLinesNone)
	for _, f := range []struct {
		name  byte
		whole int
		to    *int
	}{{'X', w.width, &g.X}, {'Y', w.height, &g.Y}} {
		if !args.Has(f.name) {
			continue
		}
		whole := int64(f.whole)
		n, err := args.Percentage(f.name, -whole, whole, whole, it.expand)
		if err != nil {
			return it.fail("position %v", err)
		}
		*f.to = int(n) + border
	}
	for _, f := range []struct {
		name byte
		sign int
		to   *int
	}{{'U', -1, &g.Y}, {'D', 1, &g.Y}, {'L', -1, &g.X}, {'R', 1, &g.X}} {
		if !args.Has(f.name) {
			continue
		}
		text, ok := args.Get(f.name)
		if !ok {
			text = "1"
		}
		n, err := cmdlang.ParseNumber(text, math.MinInt32, math.MaxInt32)
		if err != nil {
			return it.fail("offset %v", err)
		}
		*f.to = int(int32(*f.to + f.sign*int(n))) // it wraps around as in C
	}
	if g != was {
		w.layout.Place(p, g)
		w.layout.FixPanes()
		it.srv.fireWindow("window-layout-changed", w)
		w.redrawAll()
	}
	return resultNormal
}

// stackPane gives a floating pane a number in the order from the front.
func (it *item) stackPane(p *pane, text string) result {
	w := p.window
	z, err := cmdlang.ParseNumber(text, 0, math.MaxUint32)
	if err != nil {
		return it.fail("z-index %v", err)
	}
	before := p.before()
	w.front = slices.DeleteFunc(w.front, func(o *pane) bool { return o == p })
	n, at := int64(0), 0
	for ; at < len(w.front); at++ {
		o := w.front[at]
		if o == w.modal {
			n++
			continue
		}
		if !o.floatsWhenShown() || o.kindInFront() > p.kindInFront() {
			break
		}
		if !o.hasCell() {
			continue
		}
		if o.kindInFront() == p.kindInFront() && n >= z {
			break
		}
		n++
	}
	w.front = slices.Insert(w.front, at, p)
	if before == p.before() {
		return resultNormal
	}
	w.invalidateScene()
	it.srv.fireWindow("window-layout-changed", w)
	w.redrawAll()
	return resultNormal
}

// dragPane starts to move a floating pane with the mouse.
func (it *item) dragPane() result {
	c, m := it.client, &it.state.event.mouse
	if !m.Valid {
		return resultNormal
	}
	ses, l, p := it.srv.mousePane(m)
	if p == nil || c == nil || c.session != ses || !p.isFloating() {
		return resultNormal
	}
	l.window.redrawActiveSwitch(p, true)
	l.window.setActive(p, true)
	c.mouse.dragUpdate = (*client).dragPane
	c.dragPane(m)
	return resultNormal
}

func (c *client) dragPane(m *key.MouseEvent) {
	_, l, p := c.srv.mousePane(m)
	if p == nil {
		c.mouse.dragUpdate = nil
		return
	}
	x, y := windowPoint(m, false)
	oldX, oldY := windowPoint(m, true)
	w := l.window
	cell := w.layout.Cell(p)
	if x == oldX && y == oldY || cell == nil {
		return
	}
	old := area{p.x, p.y, p.width, p.height}
	g := cell.Geometry()
	g.X += x - oldX
	g.Y += y - oldY
	w.layout.Place(p, g)
	w.layout.FixPanes()
	p.redrawFloating(old)
	w.redrawBorders()
}

func (it *item) cmdJoinPane(args *cmdlang.Args) result {
	s, dst, to := it.srv, it.target.session, it.target.link
	from := it.source.link
	p, q := it.source.pane, it.target.pane
	v, w, toIndex := from.window, to.window, to.index
	if p == v.modal || q == w.modal {
		return it.fail("pane is modal")
	}
	if args.Has('W') {
		return it.joinFloating(args)
	}
	w.endZoom()
	v.endZoom()
	if p == q {
		if p.isFloating() {
			return it.tilePane(args, v, p)
		}
		return it.fail("source and target panes must be different")
	}
	split := layout.Split{Horizontal: args.Has('h'), Before: args.Has('b'), Full: args.Has('f')}
	cell, err := it.tiledCell(args, w, q, split, false)
	if err != nil {
		return it.fail("size or position %v", err)
	}

	p.leaveFor(w)
	at, front := slices.Index(w.panes, q), slices.Index(w.front, q)
	if !split.Before {
		at++
		front++
	}
	if split.Full {
		if at = 0; !split.Before {
			at = len(w.panes)
		}
	}
	w.panes = slices.Insert(w.panes, at, p)
	w.front = slices.Insert(w.front, front, p)
	w.layout.Assign(cell, p)
	p.palette.SetDefaults(p.options.Colours("pane-colours"))
	w.invalidateScene()
	s.recalculateSizes()
	v.redrawAll()
	w.redrawAll()
	if !args.Has('d') {
		w.setActive(p, true)
		dst.selectIndex(toIndex)
		it.state.current = targetOfSession(dst, 0)
		s.redrawSession(dst)
	} else {
		s.redrawStatusOfSession(dst)
	}
	p.fireMoved(v, from.index, w, toIndex)
	if len(v.panes) == 0 {
		s.killWindow(v, true)
	} else {
		s.fireWindow("window-layout-changed", v)
	}
	s.fireWindow("window-layout-changed", w)
	return resultNormal
}

// leaveFor takes the pane out of its window. The caller puts it into the lists
// of the new window, which can be the same one.
func (p *pane) leaveFor(to *window) {
	from := p.window
	from.layout.Close(p)
	p.srv().forgetMousePane(p)
	if from != to {
		from.lostPane(p)
	}
	from.takePane(p)
	p.setWindow(to)
	p.scrollbarStyle = p.options.ScrollbarStyle(p.srv().expandSimple)
}

// joinFloating moves a pane into the target window, where it floats.
func (it *item) joinFloating(args *cmdlang.Args) result {
	s, dst := it.srv, it.target.session
	from, to := it.source.link, it.target.link
	p, q := it.source.pane, it.target.pane
	v, w, fromIndex, toIndex := from.window, to.window, from.index, to.index
	if p == q {
		if p.floatsWhenShown() {
			return it.fail("pane is already floating")
		}
		return it.fail("same source and target pane")
	}
	o := w.options
	if p.options.Local("pane-border-lines") != nil {
		o = p.options
	}
	border := o.Number("pane-border-lines") != paneLinesNone
	g, err := w.layout.FloatingGeometry(nil, args, border, it.expand)
	if err != nil {
		return it.fail("failed to float pane: %v", err)
	}
	keep := (args.Has('A') || w.modal != nil) && p != w.zoomedPane()
	if keep {
		w.pushZoom(false, true)
	} else {
		w.endZoom()
	}
	if v != w {
		v.endZoom()
	}

	p.leaveFor(w)
	p.flags &^= paneAlwaysOnTop
	if args.Has('A') {
		p.flags |= paneAlwaysOnTop
	}
	w.panes = append(w.panes, p)
	w.front = append(w.front, p)
	w.layout.Assign(w.layout.FloatingCell(q, g), p)
	p.raise()
	p.palette.SetDefaults(p.options.Colours("pane-colours"))
	w.invalidateScene()
	if !args.Has('d') {
		w.setActive(p, true)
		dst.selectIndex(toIndex)
		it.state.current = targetOfSession(dst, 0)
	}
	if keep {
		w.popZoom()
	}
	s.recalculateSizes()
	if !args.Has('d') {
		s.redrawSession(dst)
	} else {
		s.redrawStatusOfSession(dst)
	}
	p.fireMoved(v, fromIndex, w, toIndex)
	if len(v.panes) == 0 {
		s.killWindow(v, true)
	} else if v != w {
		v.redrawAll()
		s.fireWindow("window-layout-changed", v)
	}
	w.redrawAll()
	s.fireWindow("window-layout-changed", w)
	return resultNormal
}
