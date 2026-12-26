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

// This file translates the part of screen-redraw.c of tmux that draws a scene.

package server

import (
	"slices"

	"github.com/xo/hail/guests/tmux/internal/char"
	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/screen"
	"github.com/xo/hail/guests/tmux/internal/tty"
)

// parts says what a redraw draws.
type parts uint16

const (
	partPane parts = 1 << iota
	partOutside
	partEmpty
	partBorder
	partPaneStatus
	partScrollbar
	partStatus
	partMenu
	partSideStatus

	partsAll = partPane | partOutside | partEmpty | partBorder | partPaneStatus | partScrollbar |
		partStatus | partMenu | partSideStatus
)

// part returns the part to which a kind of span belongs.
func (k spanKind) part() parts {
	switch k {
	case spanPane:
		return partPane
	case spanOutside:
		return partOutside
	case spanEmpty:
		return partEmpty
	case spanStatus:
		return partPaneStatus
	case spanBorder:
		return partBorder
	case spanScrollbar:
		return partScrollbar
	case spanMenu:
		return partMenu
	}
	return 0
}

// A borders cell between two texts must not join them for a terminal that shows
// text from the right to the left.
const (
	startIsolate = "\u2066"
	endIsolate   = "\u2069"
)

// painter draws a scene.
type painter struct {
	*scene
	client *client
	tty    *clientTTY

	active, marked *pane
	// top and left are the rows and the columns of the terminal before the
	// scene. statusLines is the number of status lines, and statusTop says
	// that they are at the top.
	top, left   int
	statusLines int
	statusTop   bool
	isolates    bool
	activeOnly  bool

	// style is the one of a cell without a pane.
	style borderStyle
	lines int
}

func (sc *scene) painter(c *client) *painter {
	s, ses := c.srv, c.session
	l := ses.current
	d := &painter{
		scene: sc, client: c, tty: c.tty, active: l.window.active, statusLines: c.statusLines(),
		statusTop:  ses.options.Number("status-position") == 0,
		activeOnly: l.window.options.Number("pane-border-type") == bordersActiveOnly,
		isolates:   c.flags&clientUTF8 != 0 && c.tty.has(tty.CapBIDI),
	}
	if s.isMarked(l, s.marked.pane) {
		d.marked = s.marked.pane
	}
	if d.statusTop {
		d.top = d.statusLines
	}
	if c.sideStatusAt() == 0 {
		d.left = c.sideStatusWidth()
	}
	return d
}

// drawSpan draws the text of a span in a row of the terminal.
func (d *painter) drawSpan(s *span, y int) {
	x := d.left + s.x
	switch s.kind {
	case spanPane:
		scr := s.pane.view.Shown
		d.tty.tty.DrawLine(scr, s.x0(), s.y, s.width, x, y, &tty.Style{Style: s.pane.defaultStyle(), Links: scr.Links})
	case spanStatus:
		d.drawStatus(s, x, y)
	case spanScrollbar:
		d.drawScrollbar(s, x, y)
	case spanMenu:
		d.tty.images.out.Start(x, y, s.width, 1)
		d.tty.tty.DrawLine(d.window.menu.shown(), s.x0(), s.y, s.width, x, y, nil)
	default:
		d.drawBorder(s, x, y)
	}
}

func (d *painter) drawStatus(s *span, x, y int) {
	b := &s.pane.borderStatus
	if !b.changed {
		return
	}
	if n := min(s.width, b.screen.SX()-s.x0()); n > 0 {
		st := tty.DefaultStyle()
		st.Dim, st.Links = b.dim, b.screen.Links
		d.tty.tty.DrawLine(b.screen, s.x0(), 0, n, x, y, &st)
	}
}

// styleOwner returns the pane whose style a border has, or nil.
func (d *painter) styleOwner(s *span) *pane {
	if s.style != nil {
		return s.style
	}
	if d.active != nil && s.touches(d.active) {
		return d.active
	}
	for _, p := range []*pane{s.top, s.bottom, s.left, s.right} {
		if p != nil {
			return p
		}
	}
	return nil
}

// defaultBorder returns the style of a border without a pane.
func (d *painter) defaultBorder() (cell grid.Cell, dim, lines int) {
	if !d.style.known {
		c, o := d.client, d.window.options
		ft := c.srv.newFormats(nil, nil, 0)
		ft.defaults(c, c.session, c.session.current, nil)
		d.style.cell = grid.DefaultCell()
		d.style.dim = o.AddStyle(&d.style.cell, "pane-border-style", ft.expand).Dim
		d.style.known = true
		d.lines = int(o.Number("pane-border-lines"))
	}
	return d.style.cell, d.style.dim, d.lines
}

func (d *painter) drawBorder(s *span, x, y int) {
	srv := d.client.srv
	var p *pane
	blank := false
	if s.kind == spanBorder {
		p = d.styleOwner(s)
		blank = d.activeOnly && (d.active == nil || !s.touches(d.active))
	}
	st := tty.DefaultStyle()
	var c grid.Cell
	switch {
	case p != nil:
		c, st.Dim = p.borderStyle(d.client)
		srv.setBorder(&c, p, p.borderLines(), s.cell)
	case s.kind == spanOutside:
		c, st.Dim, _ = d.defaultBorder()
		fill(&c, &d.window.outsideCell)
	case s.kind == spanEmpty:
		c, st.Dim, _ = d.defaultBorder()
		fill(&c, &d.window.insideCell)
	default:
		var lines int
		c, st.Dim, lines = d.defaultBorder()
		srv.setBorder(&c, nil, lines, s.cell)
	}
	if blank {
		c.Attr &^= grid.AttrCharset
		c.Data = char.OneByte(' ')
	} else if s.kind == spanBorder {
		if d.marked != nil && s.touches(d.marked) {
			c.Attr ^= grid.AttrReverse
		}
		d.setArrow(s, &c)
	}

	t := d.tty.tty
	isolates := d.isolates && s.kind == spanBorder && s.cell == grid.CellUD
	t.Cursor(x, y)
	if isolates {
		t.Puts(endIsolate)
	}
	for range s.width {
		t.DrawCell(&c, &st)
	}
	if isolates {
		t.Puts(startIsolate)
	}
}

// setArrow makes the cell an arrow that points to the active pane.
func (d *painter) setArrow(s *span, c *grid.Cell) {
	if s.flags&spanArrow == 0 || d.active == nil {
		return
	}
	var arrow byte
	switch d.active {
	case s.left:
		arrow = ','
	case s.right:
		arrow = '+'
	case s.top:
		arrow = '-'
	case s.bottom:
		arrow = '.'
	default:
		return
	}
	c.Data = char.OneByte(arrow)
	c.Attr |= grid.AttrCharset
}

// offsetter is a mode with a scrollbar. offset is the first line that the mode
// shows, and size the number of lines above the last screen.
type offsetter interface {
	scrollOffset() (offset, size int, ok bool)
}

// placeSlider finds the place of the slider in a scrollbar.
func (p *pane) placeSlider(height int) bool {
	var total, y, size int
	if p.inCopyMode() || p.inViewMode() {
		m, ok := p.modes[0].(offsetter)
		if !ok {
			return false
		}
		offset, history, ok := m.scrollOffset()
		if total = history + height; !ok || total == 0 {
			return false
		}
		size = int(float64(height) * (float64(height) / float64(total)))
		y = int(float64(height+1) * (float64(offset) / float64(total)))
	} else {
		scr := p.view.Shown
		if total = scr.SY() + scr.Grid.HSize; total == 0 {
			return false
		}
		size = int(float64(height) * (float64(height) / float64(total)))
		y = height - size
	}
	p.sliderHeight = max(size, 1)
	p.sliderY = min(y, height-1)
	return true
}

func (d *painter) drawScrollbar(s *span, x, y int) {
	p, t := s.pane, d.tty.tty
	if !p.placeSlider(p.height) {
		return
	}
	sy := &p.scrollbarStyle
	bar := sy.Cell
	slider := bar
	slider.FG, slider.BG = bar.BG, bar.FG
	pad := grid.DefaultCell()
	st := p.defaultStyle()
	pad.FG, pad.BG = st.FG, st.BG

	t.Cursor(x, y)
	for i := range s.width {
		isPad := i < sy.Pad
		if s.flags&spanBarLeft != 0 {
			isPad = i >= sy.Width && i < sy.Width+sy.Pad
		}
		switch {
		case isPad:
			t.DrawCell(&pad, nil)
		case s.y >= p.sliderY && s.y < p.sliderY+p.sliderHeight:
			t.DrawCell(&slider, nil)
		default:
			t.DrawCell(&bar, nil)
		}
	}
}

// drawImages draws the images of a span of a pane.
func (d *painter) drawImages(s *span, y int) {
	scr := s.pane.view.Shown
	if s.y < scr.Grid.SY {
		d.tty.images.out.DrawLine(scr.Grid, s.x0(), scr.Grid.HSize+s.y, s.width, d.left+s.x, y)
	}
}

// drawPane draws the lines of one pane.
func (d *painter) drawPane(p *pane, what parts) {
	top := max(p.y-d.area.y, 0)
	bottom := min(max(p.y+p.height-d.area.y, 0), d.area.height)
	each := func(kind spanKind, y int, fn func(*span, int)) {
		spans := d.scene.lines[y][kind]
		for i := range spans {
			if spans[i].pane == p {
				fn(&spans[i], d.top+y)
			}
		}
	}
	out := d.tty.images.out
	if what&partPane != 0 {
		// Another pane can cover a part of this one, so only its own cells go
		// away.
		for y := top; y < bottom; y++ {
			each(spanPane, y, func(s *span, at int) { out.Start(d.left+s.x, at, s.width, 1) })
		}
	}
	for y := top; y < bottom; y++ {
		if what&partPane != 0 {
			each(spanPane, y, d.drawSpan)
		}
		if what&partScrollbar != 0 {
			each(spanScrollbar, y, d.drawSpan)
		}
	}
	out.Flush()
	if what&partPane != 0 {
		for y := top; y < bottom; y++ {
			each(spanPane, y, d.drawImages)
		}
	}
	out.Flush()
}

// drawLines draws all spans of some parts.
func (d *painter) drawLines(what parts) {
	out := d.tty.images.out
	for y := range d.scene.lines {
		for kind, spans := range d.scene.lines[y] {
			if what&spanKind(kind).part() == 0 { //nolint:gosec // there are few kinds
				continue
			}
			for i := range spans {
				d.drawSpan(&spans[i], d.top+y)
			}
		}
	}
	out.Flush()
	if what&partPane != 0 {
		for y := range d.scene.lines {
			spans := d.scene.lines[y][spanPane]
			for i := range spans {
				d.drawImages(&spans[i], d.top+y)
			}
		}
	}
	out.Flush()
}

func (d *painter) drawMenu() {
	for y := range d.scene.lines {
		spans := d.scene.lines[y][spanMenu]
		for i := range spans {
			d.drawSpan(&spans[i], d.top+y)
		}
	}
}

// statusSpans returns the spans in the line with the status line of a pane, and
// the number of columns that the status line needs.
func (d *painter) statusSpans(p *pane) (spans []span, width int) {
	y := p.y - 1
	switch p.paneStatus() {
	case paneStatusOff:
		return nil, 0
	case paneStatusBottom:
		y = p.y + p.height
	}
	if y < 0 || y < d.area.y || y >= d.area.y+d.area.height {
		return nil, 0
	}
	spans = d.scene.lines[y-d.area.y][spanStatus]
	for i := range spans {
		if s := &spans[i]; s.pane == p {
			width = max(width, s.x0()+s.width)
		}
	}
	return spans, width
}

// makeStatusLines makes the status lines of the panes, and reports whether one
// must be drawn.
func (d *painter) makeStatusLines(all bool) bool {
	changed := false
	for _, p := range d.window.panes {
		p.borderStatus.changed = all
		spans, width := d.statusSpans(p)
		if width != 0 && p.makeStatus(d.client, width, spans) {
			p.borderStatus.changed = true
			changed = true
		}
	}
	return changed
}

// drawPrompt draws the prompt of a pane over its content.
func (d *painter) drawPrompt(p *pane) {
	if p.prompt == nil || p.width == 0 || p.height == 0 {
		return
	}
	y := p.y + p.height - 1
	if d.statusTop {
		y = p.y
	}
	shown := area{p.x, y, p.width, 1}.intersect(d.area)
	if shown.isEmpty() {
		return
	}
	d.drawPromptPart(p, shown.x-p.x, shown.width, d.left+shown.x-d.area.x, d.top+y-d.area.y)
}

// drawPromptPart draws n columns of the prompt of a pane at a place of the
// terminal.
func (d *painter) drawPromptPart(p *pane, from, n, x, y int) {
	scr, cursor := p.prompt.draw(p.width)
	if scr == nil {
		return
	}
	p.promptX = cursor
	if n = min(n, scr.SX()-from); n > 0 {
		d.tty.images.out.Start(x, y, n, 1)
		d.tty.tty.DrawLine(scr, from, 0, n, x, y, nil)
	}
	scr.Free()
}

// hideCursor hides the cursor while the server draws.
func (t *clientTTY) hideCursor() { t.updateMode(t.mode()&^screen.ModesCursor, nil) }

// draw draws some parts of the client. With a pane, it draws only the lines of
// that one.
func (c *client) draw(p *pane, what parts) {
	if c.flags&clientSuspended != 0 {
		return
	}
	w, all := c.session.current.window, what == partsAll
	keep := all || c.flags&clientRedrawAlways != 0
	if what&partStatus != 0 && !c.makeStatusLine() && !keep {
		what &^= partStatus
	}
	if what&partSideStatus != 0 && !c.makeSideStatus() && !keep {
		what &^= partSideStatus
	}
	if what == 0 {
		return
	}
	c.logf("drawing @%d (%#x)", w.id, what)
	sc := c.updatedScene()
	if sc == nil {
		return
	}
	d := sc.painter(c)
	if w.menu != nil {
		w.menu.update()
	}
	if what&(partBorder|partPaneStatus) != 0 {
		w.forgetStyles()
	}
	if what&partPaneStatus != 0 && !d.makeStatusLines(all) && !all {
		if what &^= partPaneStatus; what == 0 {
			return
		}
	}
	panes := w.panes
	if p != nil {
		panes = []*pane{p}
	} else {
		panes = slices.DeleteFunc(slices.Clone(panes), func(p *pane) bool { return !p.isVisible() })
	}
	if what&partPane != 0 {
		// The redraw shows all that the panes hold back.
		for _, p := range panes {
			if p.base.Mode&screen.ModeSync != 0 {
				p.view.StopSync()
			}
			p.view.ClearPending()
		}
	}

	c.tty.startSync() // resetState ends it
	if p == nil && what&partPane != 0 {
		c.tty.images.out.Start(d.left, d.top, sc.area.width, sc.area.height)
	}
	c.tty.hideCursor()
	if p != nil {
		d.drawPane(p, what)
	} else {
		d.drawLines(what)
	}
	if what&partPane != 0 {
		for _, p := range panes {
			d.drawPrompt(p)
		}
	}
	if w.menu != nil && what&partMenu != 0 {
		d.drawMenu()
	}
	if what&partSideStatus != 0 {
		d.drawSideStatus()
	}
	if what&partStatus != 0 {
		d.drawStatusLines()
	}
	c.tty.images.out.Finish()
	c.tty.reset()
}

func (d *painter) drawSideStatus() {
	c := d.client
	width, x, scr := c.sideStatusWidth(), c.sideStatusAt(), c.sideStatus.screen
	if width == 0 || x == -1 || scr == nil {
		return
	}
	for y := range c.sideStatusRows() {
		d.tty.tty.DrawLine(scr, 0, y, width, x, d.top+y, nil)
	}
}

func (d *painter) drawStatusLines() {
	c, scr := d.client, d.client.status.active
	if scr == nil {
		return
	}
	lines := d.statusLines
	if c.message != nil || c.prompt != nil {
		lines = max(lines, 1)
	}
	width, height := d.tty.size()
	y := height - lines
	if d.statusTop {
		y = 0
	}
	for i := range lines {
		d.tty.tty.DrawLine(scr, 0, i, width, 0, y+i, nil)
	}
}

// redrawScreen draws what the flags of the client ask for.
func (c *client) redrawScreen() {
	if c.flags&clientRedrawWindow != 0 {
		c.draw(nil, partsAll)
		return
	}
	var what parts
	if c.flags&clientRedrawBorders != 0 {
		what |= partBorder | partPaneStatus
	}
	if c.flags&(clientRedrawStatus|clientRedrawAlways) != 0 {
		what |= partStatus | partPaneStatus | partSideStatus
	}
	if c.flags&clientRedrawMenu != 0 || c.session.current.window.menu != nil {
		what |= partMenu
	}
	if what != 0 {
		c.draw(nil, what)
	}
}

func (c *client) redrawPane(p *pane) {
	c.draw(p, partPane|partScrollbar)
	if c.session.current.window.menu != nil {
		c.draw(nil, partMenu)
	}
}

func (c *client) redrawScrollbar(p *pane) { c.draw(p, partScrollbar) }

// redrawDamage draws the damage of the window.
func (c *client) redrawDamage() {
	w := c.session.current.window
	if !w.hasDamage() {
		return
	}
	// The status lines of the panes can depend on the client.
	c.srv.damageRedraws++
	sc := c.updatedScene()
	if sc == nil {
		return
	}
	d := sc.painter(c)
	w.forgetStyles()
	c.tty.startSync()
	c.tty.hideCursor()
	for _, r := range w.redraw.damage {
		if r.scroll && c.tty.scrolledImages(w) {
			continue
		}
		if a := r.intersect(sc.area); !a.isEmpty() {
			a.x -= sc.area.x
			a.y -= sc.area.y
			d.drawArea(a)
		}
	}
}

// drawArea draws the spans that have a part in an area of the scene.
func (d *painter) drawArea(a area) {
	each := func(kind spanKind, y int, fn func(*span, int)) {
		spans := d.scene.lines[y][kind]
		for i := range spans {
			if s := &spans[i]; s.x < a.x+a.width && s.x+s.width > a.x {
				fn(s, d.top+y)
			}
		}
	}
	eachKind := func(y int, fn func(*span, int)) {
		for kind := range spanKinds {
			if kind != spanStatus {
				each(kind, y, fn)
			}
		}
	}
	out := d.tty.images.out
	for y := a.y; y < a.y+a.height; y++ {
		eachKind(y, func(s *span, at int) { out.Start(d.left+s.x, at, s.width, 1) })
	}
	for y := a.y; y < a.y+a.height; y++ {
		eachKind(y, d.drawSpan)
	}
	out.Flush()
	for y := a.y; y < a.y+a.height; y++ {
		each(spanPane, y, d.drawImages)
	}
	out.Flush()

	// The prompts and the status lines of the panes come last.
	for y := a.y; y < a.y+a.height; y++ {
		each(spanPane, y, d.drawPromptSpan)
		each(spanStatus, y, func(s *span, at int) {
			d.refreshStatus(s.pane)
			d.drawSpan(s, at)
		})
	}
	out.Finish()
}

// drawPromptSpan draws the part of a prompt that is in a span of its pane.
func (d *painter) drawPromptSpan(s *span, y int) {
	p := s.pane
	row := p.height - 1
	if d.statusTop {
		row = 0
	}
	if p.prompt != nil && p.width != 0 && p.height != 0 && s.y == row {
		d.drawPromptPart(p, s.x0(), s.width, d.left+s.x, y)
	}
}

// refreshStatus makes the status line of a pane once in each redraw of the
// damage.
func (d *painter) refreshStatus(p *pane) {
	b := &p.borderStatus
	if b.changed && b.redraw == d.client.srv.damageRedraws {
		return
	}
	if spans, width := d.statusSpans(p); width != 0 {
		p.makeStatus(d.client, width, spans)
		b.changed = true
		b.redraw = d.client.srv.damageRedraws
	}
}
