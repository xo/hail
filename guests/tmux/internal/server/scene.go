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

// This file translates the part of screen-redraw.c of tmux that finds out what
// each cell of a client shows.
//
// A scene is what a client shows of a window: the panes, their status lines,
// the borders, the scrollbars, the menu and the area outside the window. It
// does not have the status lines of the client. It lives until the window or
// the place of the client in it changes. A scene has spans. A span is a run of
// cells in a line that the server draws in the same way. The style and the
// content of a span come later, when the server draws it.

package server

import (
	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/layout"
)

// spanKind says what a span shows.
type spanKind uint8

const (
	spanPane    spanKind = iota
	spanOutside          // outside the window
	spanEmpty            // inside the window, without a pane
	spanStatus           // the status line of a pane
	spanBorder
	spanScrollbar
	spanMenu

	spanKinds
)

// joint is a set of the neighbors of a cell to which a border goes on.
type joint uint8

const (
	joinLeft joint = 1 << iota
	joinRight
	joinUp
	joinDown
)

type spanFlags uint8

const (
	// spanArrow says that an arrow at the border can point to the active pane.
	spanArrow spanFlags = 1 << iota
	spanBarLeft
)

// cellData is what one cell of a scene shows. A span has the one of its first
// cell.
type cellData struct {
	kind  spanKind
	flags spanFlags
	// pane is the one of the content, the status line or the scrollbar.
	pane *pane
	// x and y are the place in the pane or in the menu, x is the place in the
	// status line, and y the line of the scrollbar.
	x, y int

	// top, bottom, left and right are the panes next to a border. style is the
	// pane that colors it, when that is known.
	top, bottom, left, right, style *pane
	sides                           joint
	// cell is the kind of the border, such as [grid.CellLR]. A status line
	// has it too.
	cell int
}

// touches reports whether a border belongs to p.
func (d *cellData) touches(p *pane) bool {
	return d.top == p || d.bottom == p || d.left == p || d.right == p
}

// joins reports whether the next cell can be in the same span.
func (d *cellData) joins(next *cellData) bool {
	want := *d
	switch d.kind {
	case spanPane, spanStatus, spanMenu:
		want.x++
	case spanBorder:
		if d.flags&spanArrow != 0 {
			return false
		}
	}
	return want == *next
}

type span struct {
	x, width int
	cellData
}

// sceneLine holds the spans of a line for each kind.
type sceneLine [spanKinds][]span

type scene struct {
	window *window
	lines  []sceneLine
	// panes are those that the scene shows.
	panes []*pane

	generation uint64
	area       area
}

// sceneArea returns the part of the window that the client shows, with what is
// outside the window.
func (c *client) sceneArea() area {
	a := c.windowOffset()
	width, height := c.tty.size()
	// A status that is larger than the terminal leaves nothing.
	a.width = max(min(max(a.width, width-c.sideStatusWidth()), width), 0)
	a.height = max(min(max(a.height, height-c.statusLines()), height), 0)
	return a
}

// sceneBuilder finds the content of each cell of a scene.
type sceneBuilder struct {
	area
	window *window
	cells  []cellData
	// indicators is the option pane-border-indicators, and joined says that
	// panes share a border.
	indicators int
	joined     bool
}

// The values of the option pane-border-indicators.
const (
	indicatorsColour = 1
	indicatorsArrows = 2
	indicatorsBoth   = 3
)

// at returns the cell for a place of the window, or nil when the scene does not
// show it. As in C, the column and the row after the window count too.
func (b *sceneBuilder) at(x, y int) *cellData {
	if x < 0 || y < 0 || x > b.window.width || y > b.window.height {
		return nil
	}
	if x, y = x-b.x, y-b.y; x < 0 || y < 0 || x >= b.width || y >= b.height {
		return nil
	}
	return &b.cells[y*b.width+x]
}

func (b *sceneBuilder) reset() {
	for i := range b.cells {
		x, y := i%b.width, i/b.width
		kind := spanOutside
		if b.x+x < b.window.width && b.y+y < b.window.height {
			kind = spanEmpty
		}
		b.cells[i] = cellData{kind: kind}
	}
}

func (b *sceneBuilder) markInside(p *pane) {
	w := b.window
	floating := p.isFloatingUnzoomed()
	for y := range p.height {
		if floating && p.y+y >= w.height {
			break // the end of the window cuts a floating pane
		}
		for x := range p.width {
			if floating && p.x+x >= w.width {
				break
			}
			if d := b.at(p.x+x, p.y+y); d != nil {
				*d = cellData{kind: spanPane, pane: p, x: x, y: y}
			}
		}
	}
}

// markScrollbar marks a scrollbar with a number of columns. An overlay covers a
// part of the pane.
func (b *sceneBuilder) markScrollbar(p *pane, width int, left, overlay bool) {
	if width == 0 {
		return
	}
	var from int
	var flags spanFlags
	switch {
	case overlay && left:
		from = p.x
	case overlay:
		from = p.x + p.width - width
	case left:
		from = p.x - width
	default:
		from = p.x + p.width
	}
	if left {
		flags = spanBarLeft
	}
	for y := range p.height {
		for x := from; x < from+width; x++ {
			if d := b.at(x, p.y+y); d != nil {
				*d = cellData{kind: spanScrollbar, pane: p, y: y, flags: flags}
			}
		}
	}
}

// borderCell returns the kind of a border with some sides.
func borderCell(s joint) int {
	switch s {
	case joinLeft | joinRight | joinUp | joinDown:
		return grid.CellLRUD
	case joinLeft | joinRight | joinUp:
		return grid.CellLRU
	case joinLeft | joinRight | joinDown:
		return grid.CellLRD
	case joinLeft | joinRight, joinLeft, joinRight:
		return grid.CellLR
	case joinLeft | joinUp | joinDown:
		return grid.CellULD
	case joinLeft | joinUp:
		return grid.CellLU
	case joinLeft | joinDown:
		return grid.CellLD
	case joinRight | joinUp | joinDown:
		return grid.CellURD
	case joinRight | joinUp:
		return grid.CellRU
	case joinRight | joinDown:
		return grid.CellRD
	case joinUp | joinDown, joinUp, joinDown:
		return grid.CellUD
	}
	return grid.CellNone
}

// markBorder marks one cell of the border of p. The border of a tiled pane
// joins the ones that are there. A floating pane covers all but its own border.
// top says that p is above the cell, and bottom that it is below.
func (b *sceneBuilder) markBorder(x, y int, p *pane, top, bottom bool, sides joint, floating bool) {
	d := b.at(x, y)
	if d == nil {
		return
	}
	switch {
	case floating:
		if d.kind != spanBorder || !d.touches(p) {
			*d = cellData{}
		}
	case d.kind == spanEmpty || d.kind == spanOutside:
		*d = cellData{}
	case d.kind != spanBorder:
		return
	}
	d.kind = spanBorder

	// Four tiled panes can share a corner, but a cell has one pane for each
	// side. So that no pane goes away, each has only the side that follows
	// clockwise from its corner.
	beside := sides&(joinUp|joinDown) != 0
	if !floating && (sides == joinLeft || sides == joinRight || sides == joinUp || sides == joinDown) {
		above, left := y >= p.y+p.height, x >= p.x+p.width
		top, bottom, beside = above && left, !above && !left, above != left
	}
	if top {
		d.top = p
	}
	if bottom {
		d.bottom = p
	}
	if beside {
		if x < p.x {
			d.right = p
		} else if x >= p.x+p.width {
			d.left = p
		}
	}
	d.sides |= sides
	d.cell = borderCell(d.sides)
}

// edges is a rectangle on the border of a pane, with its last column and row.
type edges struct{ left, top, right, bottom int }

func (b *sceneBuilder) markStatus(p *pane, e edges) {
	y := e.bottom
	switch p.paneStatus() {
	case paneStatusOff:
		return
	case paneStatusTop:
		y = e.top
	}
	for x := p.x + 2; x < e.right; x++ {
		if d := b.at(x, y); d != nil && d.kind == spanBorder {
			*d = cellData{kind: spanStatus, pane: p, x: x - p.x - 2, cell: d.cell}
		}
	}
}

// markArrows marks the cells of the border that can have an arrow.
func (b *sceneBuilder) markArrows(p *pane, e edges) {
	if b.indicators != indicatorsArrows && b.indicators != indicatorsBoth {
		return
	}
	mark := func(x, y int) {
		if d := b.at(x, y); d != nil && d.kind == spanBorder {
			d.flags |= spanArrow
		}
	}
	if x := p.x + 1; x >= e.left && x <= e.right {
		mark(x, e.top)
		mark(x, e.bottom)
	}
	if y := p.y + 1; y >= e.top && y <= e.bottom {
		mark(e.left, y)
		mark(e.right, y)
	}
}

// markBorders marks the border around a pane and its scrollbar.
func (b *sceneBuilder) markBorders(p *pane, bar int, barLeft bool) {
	w := b.window
	floating := p.isFloatingUnzoomed()
	if floating && p.borderLines() == paneLinesNone {
		return
	}
	e := edges{p.x - 1, p.y - 1, p.x + p.width, p.y + p.height}
	if barLeft {
		e.left -= bar
	} else {
		e.right += bar
	}
	left, top := e.left >= 0, e.top >= 0
	var right, bottom bool
	if floating {
		right, bottom = e.right < w.width, e.bottom < w.height
		e = edges{max(e.left, 0), max(e.top, 0), min(e.right, w.width-1), min(e.bottom, w.height-1)}
	} else {
		right, bottom = e.right <= w.width, e.bottom <= w.height
		// With a border between two panes, the status line has only one of them.
		if b.joined {
			switch p.paneStatus() {
			case paneStatusTop:
				if e.bottom < w.height {
					bottom = false
				}
			case paneStatusBottom:
				top = false
			}
		}
	}

	row := func(y int, above bool) {
		for x := e.left; x <= e.right; x++ {
			b.markBorder(x, y, p, above, !above, between(x, e.left, e.right, joinLeft, joinRight), floating)
		}
	}
	column := func(x int) {
		for y := e.top; y <= e.bottom; y++ {
			b.markBorder(x, y, p, false, false, between(y, e.top, e.bottom, joinUp, joinDown), floating)
		}
	}
	if top {
		row(e.top, false)
	}
	if bottom {
		row(e.bottom, true)
	}
	if left {
		column(e.left)
	}
	if right {
		column(e.right)
	}
	b.markStatus(p, e)
	b.markArrows(p, e)
}

// between returns the sides on which a line from first to last goes on at n.
func between(n, first, last int, before, after joint) (s joint) {
	if n > first {
		s |= before
	}
	if n < last {
		s |= after
	}
	return s
}

// markPane marks a pane over what is behind it.
func (b *sceneBuilder) markPane(p *pane) {
	if !p.isVisible() {
		return
	}
	bar, overlay := 0, false
	if p.scrollbarVisible() {
		sy := &p.scrollbarStyle
		bar = sy.Width + sy.Pad
		if overlay = p.scrollbarOverlay(); overlay && bar > p.width {
			bar = min(sy.Width, p.width)
		}
	}
	left := bar != 0 && b.window.scrollbarsPosition == scrollbarsLeft
	reserved := bar
	if overlay {
		reserved = 0
	}
	b.markInside(p)
	b.markBorders(p, reserved, left)
	b.markScrollbar(p, bar, left, overlay)
}

// markTwoColours gives each half of the border between two panes the style of
// one of them.
func (b *sceneBuilder) markTwoColours() {
	if b.indicators != indicatorsColour && b.indicators != indicatorsBoth {
		return
	}
	w := b.window
	kind, ok := w.splitOfTwo()
	if !ok {
		return
	}
	for i := range b.cells {
		d := &b.cells[i]
		if d.kind != spanBorder {
			continue
		}
		x, y := b.x+i%b.width, b.y+i/b.width
		switch {
		case kind == layout.LeftRight && d.left != nil && d.right != nil:
			if d.style = d.right; y <= w.height/2 {
				d.style = d.left
			}
		case kind == layout.TopBottom && d.top != nil && d.bottom != nil:
			if d.style = d.bottom; x <= w.width/2 {
				d.style = d.top
			}
		}
	}
}

// splitOfTwo returns how the window is split when it has two tiled panes.
func (w *window) splitOfTwo() (kind layout.Type, ok bool) {
	count := 0
	for _, p := range w.panes {
		cell := w.layout.Cell(p)
		if cell == nil || p.isFloating() {
			continue
		}
		count++
		if count > 2 || cell.Parent() == nil {
			return kind, false
		}
		kind = cell.Parent().Type()
	}
	return kind, count == 2
}

// markMenu marks the menu over all panes.
func (b *sceneBuilder) markMenu() {
	if b.window.menu == nil {
		return
	}
	a := b.window.menu.area()
	for y := range a.height {
		for x := range a.width {
			if d := b.at(a.x+x, a.y+y); d != nil {
				*d = cellData{kind: spanMenu, x: x, y: y}
			}
		}
	}
}

// buildScene finds what the client shows of its window.
func (c *client) buildScene() *scene {
	s, w := c.srv, c.session.current.window
	b := &sceneBuilder{
		area: c.sceneArea(), window: w, indicators: int(w.options.Number("pane-border-indicators")),
		joined: !w.bordersSeparate(),
	}
	c.logf("building the scene of @%d (%dx%d %d,%d; generation %d)", w.id, b.width, b.height, b.x, b.y, w.redraw.generation)
	n := b.width * b.height
	if n > cap(s.sceneCells) {
		s.sceneCells = make([]cellData, n)
	}
	b.cells = s.sceneCells[:n]
	b.reset()
	for i := len(w.front) - 1; i >= 0; i-- {
		b.markPane(w.front[i])
	}
	b.markTwoColours()
	b.markMenu()

	sc := &scene{window: w, generation: w.redraw.generation, area: b.area, lines: make([]sceneLine, b.height)}
	seen := map[*pane]bool{}
	for y := range sc.lines {
		row := b.cells[y*b.width : (y+1)*b.width]
		for x := 0; x < len(row); {
			from := x
			x++
			for x < len(row) && row[x-1].joins(&row[x]) {
				x++
			}
			d := &row[from]
			if p := d.pane; d.kind == spanPane && p.flags&paneDestroyed == 0 && !seen[p] {
				seen[p] = true
				sc.panes = append(sc.panes, p)
				p.scenes++
			}
			spans := &sc.lines[y][d.kind]
			*spans = append(*spans, span{x: from, width: x - from, cellData: *d})
		}
	}
	clear(b.cells) // they hold panes
	return sc
}

// canShow reports whether the client draws a window.
func (c *client) canShow() bool {
	return c.session != nil && c.session.current != nil && c.flags&(clientUnattached|clientControl) == 0 && c.tty.isOpen()
}

// dropScene forgets the scene of the client.
func (c *client) dropScene() {
	sc := c.tty.scene
	if sc == nil {
		return
	}
	c.tty.scene = nil
	for _, p := range sc.panes {
		p.scenes--
	}
}

// drew reports whether the last scene of the client is of a window.
func (c *client) drew(w *window) bool { return c.tty.scene != nil && c.tty.scene.window == w }

// updatedScene returns the scene of the client, and builds it again when it is
// old. It returns nil for a client that draws nothing.
func (c *client) updatedScene() *scene {
	if !c.canShow() {
		c.dropScene()
		return nil
	}
	w, sc := c.session.current.window, c.tty.scene
	if sc == nil || sc.window != w || sc.generation != w.redraw.generation || sc.area != c.sceneArea() {
		c.dropScene()
		c.tty.scene = c.buildScene()
	}
	return c.tty.scene
}

// checkScene updates the scene of the client when no redraw does it.
func (c *client) checkScene() {
	if !c.canShow() {
		c.dropScene()
	} else if c.flags&clientRedrawWindow == 0 {
		c.updatedScene()
	}
}

// updateScenes updates the scene of each client, so that the count of the
// clients that draw a pane is right.
func (s *server) updateScenes() {
	for _, c := range s.clients {
		old := c.tty.scene
		if sc := c.updatedScene(); sc != nil && old != nil && old.window != sc.window {
			c.redraw()
		}
	}
}
