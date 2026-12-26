/*
 * Copyright (c) 2026 Nicholas Marriott <nicholas.marriott@gmail.com>
 *
 * Permission to use, copy, modify, and distribute this software for any
 * purpose with or without fee is hereby granted, provided that the above
 * copyright notice and this permission notice appear in all copies.
 *
 * THE SOFTWARE IS PROVIDED "AS IS" AND THE AUTHOR DISCLAIMS ALL WARRANTIES
 * WITH REGARD TO THIS SOFTWARE INCLUDING ALL IMPLIED WARRANTIES OF
 * MERCHANTABILITY AND FITNESS. IN NO EVENT SHALL THE AUTHOR BE LIABLE FOR ANY
 * SPECIAL, DIRECT, INDIRECT, OR CONSEQUENTIAL DAMAGES OR ANY DAMAGES
 * WHATSOEVER RESULTING FROM LOSS OF MIND, USE, DATA OR PROFITS, WHETHER IN AN
 * ACTION OF CONTRACT, NEGLIGENCE OR OTHER TORTIOUS ACTION, ARISING OUT OF OR IN
 * CONNECTION WITH THE USE OR PERFORMANCE OF THIS SOFTWARE.
 */

package server

import (
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/xo/hail/guests/tmux/internal/cmdlang"
	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/key"
	"github.com/xo/hail/guests/tmux/internal/layout"
	"github.com/xo/hail/guests/tmux/internal/screen"
)

const panesModeName = "panes-mode"

// panesMode shows the panes of a window with their numbers, so that a key or a
// click can choose one.
type panesMode struct {
	modeBase
	session *session
	// The window that it shows can be another one than that of its pane.
	sourceSession *session
	sourceWindow  *window
	// preview is what the pane showed before.
	preview *screen.Screen
	timer   *timer

	// item waits for the choice, or client gets it. Both can be nil.
	item     *item
	client   *client
	commands *prepared

	ignoreKeys bool
	// unzoom says that the mode zoomed its pane.
	unzoom bool
	areas  []paneArea
}

// paneArea is where a pane shows in the mode.
type paneArea struct {
	id uint32
	area
}

func (it *item) cmdDisplayPanes(args *cmdlang.Args) result {
	m := &panesMode{modeBase: modeBase{
		name: panesModeName, hideStatus: true, noStack: true, fillWindow: true, hideScrollbars: true,
	}}
	if it.target.pane.setMode(m, nil, it, &it.target, args) == modeStarted && m.item != nil {
		return resultWait
	}
	return resultNormal
}

func (m *panesMode) start(it *item, _ *target, args *cmdlang.Args) *screen.Screen {
	p, c := m.pane, it.client
	s, w := p.srv(), p.window
	delay := w.options.Number("display-panes-time")
	if args.Has('d') {
		var err error
		if delay, err = args.Number('d', 0, math.MaxUint32, nil); err != nil {
			it.errorf("delay %v", err)
			return nil
		}
	}
	m.session = it.target.session
	m.screen = s.screens.New(p.base.SX(), p.base.SY(), 0)
	m.screen.Mode &^= screen.ModeCursor

	template := `select-pane -t "%%%"`
	if args.Has('P') {
		m.client, template = c, ""
		if c == nil || c.session == nil || c.flags&clientControl != 0 {
			m.item = it
		}
	}
	m.commands = it.prepare(0, m.item != nil, nil)
	m.commands.Prepared = it.command.Prepare(0, template, nil)
	from := &it.target
	if args.Has('s') {
		from = &it.source
	}
	m.sourceSession, m.sourceWindow = from.session, from.window
	m.ignoreKeys = args.Has('N')

	m.setPreview()
	if !args.Has('Z') && w.flags&windowZoomed == 0 {
		m.unzoom = true
		if w.zoom(p) {
			w.redrawAll()
		}
	}
	if delay != 0 {
		m.timer = s.after(time.Duration(delay)*time.Millisecond, p.resetMode)
	}
	m.draw()
	return m.screen
}

func (m *panesMode) free() {
	w := m.pane.window
	m.timer.stop()
	if m.unzoom {
		w.unzoom(true)
	}
	w.redrawAll()
	w.redrawBorders()
	w.redrawStatus()
	m.preview.Free()
	m.screen.Free()
	if m.item != nil {
		m.item.proceed()
	}
}

func (m *panesMode) resize(width, height int) {
	m.screen.Resize(width, height, false)
	m.draw()
}

// windowShown returns the window that the mode shows, and the session and the link
// to it. The window is nil when it is gone, and so is the link.
func (m *panesMode) windowShown() (ses *session, l *link, w *window) {
	s := m.pane.srv()
	if w = m.sourceWindow; s.findWindow(w.id) != w {
		return m.session, nil, nil
	}
	if ses = m.sourceSession; slices.Contains(s.sessions, ses) {
		l = ses.links.findWindow(w)
	}
	if l == nil {
		ses = m.session
		l = ses.links.findWindow(w)
	}
	return ses, l, w
}

// copyWithSelection copies a screen to the cursor, with the colors of what is
// selected in it.
func copyWithSelection(w *screen.Writer, src *screen.Screen, width, height int) {
	to := w.Screen()
	x0, y0 := to.X, to.Y
	w.Copy(src, 0, src.Grid.HSize, width, height)
	if !src.HasSelection() {
		return
	}
	for y := range min(height, src.SY()) {
		for x := range min(width, src.SX()) {
			if !src.IsSelected(x, y) {
				continue
			}
			c := src.Grid.View().Cell(x, y)
			if c, ok := src.SelectedCell(&c); ok {
				c.Flags &^= grid.FlagSelected
				to.Grid.View().SetCell(x0+x, y0+y, &c)
			}
		}
	}
}

func (m *panesMode) setPreview() {
	src := m.pane.view.Shown
	m.preview = m.pane.srv().screens.New(src.SX(), src.SY(), 0)
	w := screen.NewWriter(m.preview)
	copyWithSelection(w, src, src.SX(), src.SY())
	w.Stop()
	m.preview.Mode = src.Mode
	m.preview.X, m.preview.Y = src.X, src.Y
}

// cellUnzoomed returns the cell that the pane has without a zoom.
func (p *pane) cellUnzoomed() *layout.Cell[*pane] {
	if c := p.window.layout.SavedCell(p); c != nil {
		return c
	}
	return p.window.layout.Cell(p)
}

// panesPlan is the plan of a window that is drawn into an area of another size.
// Its sums wrap as those of C tmux do, for a pane that starts left of the window
// or above it.
type panesPlan struct {
	window *window
	root   *layout.Cell[*pane]
	// The size of the window, and that of the area.
	width, height  uint32
	drawnX, drawnY uint32
	// separate says that each pane has a border of its own, and alone that the
	// window has one tiled pane.
	separate, alone bool

	screen *screen.Writer
	// lines says for each place of the area where its line goes.
	lines []lineSides
}

func (m *panesMode) draw() {
	_, _, w := m.windowShown()
	if m.session.current == nil || w == nil {
		return
	}
	root := w.layout.FullRoot()
	if root == nil {
		return
	}
	g := root.Geometry()
	m.areas = nil
	out := screen.NewWriter(m.screen)
	out.ClearScreen(colour.Default)
	plan := &panesPlan{
		window: w, root: root, width: uint32(g.Width), height: uint32(g.Height),
		drawnX: uint32(m.screen.SX()), drawnY: uint32(m.screen.SY()), screen: out,
		separate: w.bordersSeparate(), alone: w.countPanes(false) == 1,
	}
	for _, p := range w.panes {
		if !p.cellUnzoomed().IsFloating() {
			m.drawPane(plan, p)
		}
	}
	ft := m.pane.srv().newFormats(nil, nil, 0)
	ft.defaults(nil, m.session, m.session.current, m.pane)
	look := m.pane.window.options.StyleCell("display-panes-border-style", ft.expand)
	plan.drawBorders(&look)
	for _, p := range slices.Backward(w.front) {
		if p.cellUnzoomed().IsFloating() {
			plan.clearFloating(p)
			m.drawPane(plan, p)
			plan.drawFloatingBorder(p, &look)
		}
	}
	out.Stop()
	m.pane.flags |= paneRedraw
}

// fits reports whether the window has room without a change of its size.
func (n *panesPlan) fits() bool { return n.width <= n.drawnX && n.height <= n.drawnY }

func (n *panesPlan) mapX(x int) int { return mapPlace(x, n.width, n.drawnX) }
func (n *panesPlan) mapY(y int) int { return mapPlace(y, n.height, n.drawnY) }

func mapPlace(at int, size, drawn uint32) int {
	u := uint32(at)
	if size > drawn {
		u = u * drawn / size
	}
	return int(int32(u))
}

// span returns the start and the length of a pane in one direction, or false
// when it is not inside.
func (n *panesPlan) span(at, length int, size, drawn uint32) (start, count uint32, ok bool) {
	from, to := uint32(at), uint32(at)+uint32(length)
	if !n.fits() {
		from, to = from*drawn/size, to*drawn/size
	}
	if from >= drawn {
		return 0, 0, false
	}
	to = min(max(to, from+1), drawn)
	return from, to - from, true
}

// place returns where the content of a pane goes.
func (n *panesPlan) place(p *pane) (a area, ok bool) {
	c, w := p.cellUnzoomed(), n.window
	if c == nil || n.width == 0 || n.height == 0 || n.drawnX == 0 || n.drawnY == 0 {
		return area{}, false
	}
	// The mode of the only pane is inside the border already.
	if w.layout.SavedCell(p) == nil && n.separate && n.alone {
		return area{0, 0, int(n.drawnX), int(n.drawnY)}, true
	}
	g := c.Geometry()
	x, width, okX := n.span(g.X, g.Width, n.width, n.drawnX)
	y, height, okY := n.span(g.Y, g.Height, n.height, n.drawnY)
	if !okX || !okY {
		return area{}, false
	}
	g = w.layout.ApplyBorders(n.root, c, layout.Geometry{Width: int(width), Height: int(height), X: int(x), Y: int(y)})
	if status := w.layout.Status(); c.NeedsStatusLine(n.root, status) && !n.separate && g.Height > 1 {
		if status == layout.StatusTop {
			g.Y++
		}
		g.Height--
	}
	return area{g.X, g.Y, g.Width, g.Height}, true
}

// lineSides says to which sides a line goes from its place.
type lineSides uint8

const (
	lineLeft lineSides = 1 << iota
	lineRight
	lineUp
	lineDown

	lineAcross  = lineLeft | lineRight
	lineUpright = lineUp | lineDown
)

// kind returns the kind of the character in the package grid.
func (l lineSides) kind() int {
	switch l {
	case lineAcross | lineUpright:
		return grid.CellLRUD
	case lineAcross | lineUp:
		return grid.CellLRU
	case lineAcross | lineDown:
		return grid.CellLRD
	case lineAcross, lineLeft, lineRight:
		return grid.CellLR
	case lineLeft | lineUpright:
		return grid.CellULD
	case lineLeft | lineUp:
		return grid.CellLU
	case lineLeft | lineDown:
		return grid.CellLD
	case lineRight | lineUpright:
		return grid.CellURD
	case lineRight | lineUp:
		return grid.CellRU
	case lineRight | lineDown:
		return grid.CellRD
	case lineUpright, lineUp, lineDown:
		return grid.CellUD
	}
	return grid.CellNone
}

func (n *panesPlan) mark(x, y int, sides lineSides) {
	if uint32(x) < n.drawnX && uint32(y) < n.drawnY {
		n.lines[y*int(n.drawnX)+x] |= sides
	}
}

func (n *panesPlan) at(x, y int) lineSides { return n.lines[y*int(n.drawnX)+x] }

// markLine marks each place from start to end. first and last are the sides to
// the places before and after.
func markLine(start, end int, size uint32, first, last lineSides, mark func(at int, sides lineSides)) {
	if end <= start {
		return
	}
	start = max(start, 0)
	if uint32(end) > size { // in C tmux this is so for an end below 0 too
		end = int(size)
	}
	for at := start; at < end; at++ {
		var sides lineSides
		if at > start {
			sides |= first
		}
		if at+1 < end {
			sides |= last
		}
		if sides == 0 {
			sides = first | last
		}
		mark(at, sides)
	}
}

func (n *panesPlan) markColumn(x, y, end int) {
	if uint32(x) < n.drawnX {
		markLine(y, end, n.drawnY, lineUp, lineDown, func(y int, sides lineSides) { n.mark(x, y, sides) })
	}
}

func (n *panesPlan) markRow(x, end, y int) {
	if uint32(y) < n.drawnY {
		markLine(x, end, n.drawnX, lineLeft, lineRight, func(x int, sides lineSides) { n.mark(x, y, sides) })
	}
}

// eachSplit calls fn for the line behind each tiled cell that has another tiled
// one after it. The line goes from start to end at the place at.
func (n *panesPlan) eachSplit(c *layout.Cell[*pane], fn func(t layout.Type, at, start, end int)) {
	if c.Type() == layout.Leaf {
		return
	}
	children, g := c.Children(), c.Geometry()
	for i, child := range children {
		n.eachSplit(child, fn)
		if child.IsFloating() || !slices.ContainsFunc(children[i+1:], func(o *layout.Cell[*pane]) bool { return !o.IsFloating() }) {
			continue
		}
		if h := child.Geometry(); c.Type() == layout.LeftRight {
			fn(c.Type(), n.mapX(h.X+h.Width), n.mapY(g.Y), n.mapY(g.Y+g.Height))
		} else {
			fn(c.Type(), n.mapY(h.Y+h.Height), n.mapX(g.X), n.mapX(g.X+g.Width))
		}
	}
}

func (n *panesPlan) markSplit(t layout.Type, at, start, end int) {
	if t == layout.LeftRight {
		n.markColumn(at, start, end)
	} else {
		n.markRow(start, end, at)
	}
}

// joinSplit joins a line with those that it touches with its ends.
func (n *panesPlan) joinSplit(t layout.Type, at, start, end int) {
	if t == layout.LeftRight {
		if uint32(at) >= n.drawnX {
			return
		}
		if start > 0 && n.at(at, start-1)&lineAcross != 0 {
			n.mark(at, start-1, lineDown)
			n.mark(at, start, lineUp)
		}
		if uint32(end) < n.drawnY && n.at(at, end)&lineAcross != 0 {
			n.mark(at, end, lineUp)
			n.mark(at, end-1, lineDown)
		}
		return
	}
	if uint32(at) >= n.drawnY {
		return
	}
	if start > 0 && n.at(start-1, at)&lineUpright != 0 {
		n.mark(start-1, at, lineRight)
		n.mark(start, at, lineLeft)
	}
	if uint32(end) < n.drawnX && n.at(end, at)&lineUpright != 0 {
		n.mark(end, at, lineLeft)
		n.mark(end-1, at, lineRight)
	}
}

// markStatusLines marks the lines of the panes that have a status line at the
// edge of the window.
func (n *panesPlan) markStatusLines() {
	status := n.window.layout.Status()
	if status != layout.StatusTop && status != layout.StatusBottom {
		return
	}
	for _, p := range n.window.panes {
		c := p.cellUnzoomed()
		if !p.isVisible() && n.window.layout.SavedCell(p) == nil || c == nil || !c.NeedsStatusLine(n.root, status) {
			continue
		}
		g := c.Geometry()
		y := n.mapY(g.Y)
		if status == layout.StatusBottom {
			y = n.mapY(g.Y+g.Height) - 1
		}
		n.markRow(n.mapX(g.X), n.mapX(g.X+g.Width), y)
	}
}

// markSeparate marks a box around each tiled pane.
func (n *panesPlan) markSeparate() {
	for _, p := range n.window.panes {
		if p.cellUnzoomed().IsFloating() {
			continue
		}
		a, ok := n.place(p)
		if !ok {
			continue
		}
		left, right, top, bottom := a.x-1, a.x+a.width, a.y-1, a.y+a.height
		n.markRow(left, right+1, top)
		n.markRow(left, right+1, bottom)
		n.markColumn(left, top, bottom+1)
		n.markColumn(right, top, bottom+1)
	}
}

func (n *panesPlan) drawBorders(look *grid.Cell) {
	n.lines = make([]lineSides, n.drawnX*n.drawnY)
	switch {
	case !n.separate:
		n.eachSplit(n.root, n.markSplit)
		n.markStatusLines()
		n.eachSplit(n.root, n.joinSplit)
	case n.window.countPanes(false) > 1:
		n.markSeparate()
	}
	n.drawLines(look)
}

// drawLines draws the lines that are marked.
func (n *panesPlan) drawLines(look *grid.Cell) {
	for i, sides := range n.lines {
		if sides == 0 {
			continue
		}
		c := *look
		n.screen.Screen().Shared().SetBorder(&c, screen.BoxSingle, sides.kind())
		n.screen.MoveCursor(i%int(n.drawnX), i/int(n.drawnX), false)
		n.screen.Cell(&c)
	}
}

// floatingBorder returns the places of the lines around a floating pane. A line
// before the start of the window is at -1.
func (n *panesPlan) floatingBorder(p *pane) (left, top, right, bottom int) {
	g := p.cellUnzoomed().Geometry()
	left, top = -1, -1
	if g.X != 0 {
		left = n.mapX(g.X - 1)
	}
	if g.Y != 0 {
		top = n.mapY(g.Y - 1)
	}
	return left, top, n.mapX(g.X + g.Width), n.mapY(g.Y + g.Height)
}

func (n *panesPlan) drawFloatingBorder(p *pane, look *grid.Cell) {
	left, top, right, bottom := n.floatingBorder(p)
	n.lines = make([]lineSides, n.drawnX*n.drawnY)
	n.markRow(left, right+1, top)
	n.markRow(left, right+1, bottom)
	n.markColumn(left, top, bottom+1)
	n.markColumn(right, top, bottom+1)
	n.drawLines(look)
}

// clearFloating removes what is below a floating pane and its border.
func (n *panesPlan) clearFloating(p *pane) {
	left, top, right, bottom := n.floatingBorder(p)
	left, top = max(left, 0), max(top, 0)
	if uint32(right) >= n.drawnX {
		right = int(n.drawnX) - 1
	}
	if uint32(bottom) >= n.drawnY {
		bottom = int(n.drawnY) - 1
	}
	c := grid.DefaultCell()
	for y := top; y <= bottom; y++ {
		n.screen.MoveCursor(left, y, false)
		for x := left; x <= right; x++ {
			n.screen.PutByte(&c, ' ')
		}
	}
}

// clip leaves out of the place of a floating pane what its border covers.
func (n *panesPlan) clip(p *pane, a area) (area, bool) {
	if !p.cellUnzoomed().IsFloating() {
		return a, true
	}
	left, top, right, bottom := n.floatingBorder(p)
	x, y, endX, endY := a.x, a.y, a.x+a.width-1, a.y+a.height-1
	if left >= 0 {
		x = max(x, left+1)
	}
	if top >= 0 {
		y = max(y, top+1)
	}
	if uint32(right) < n.drawnX {
		endX = min(endX, right-1)
	}
	if uint32(bottom) < n.drawnY {
		endY = min(endY, bottom-1)
	}
	return area{x, y, endX - x + 1, endY - y + 1}, endX >= x && endY >= y
}

func (m *panesMode) drawPane(n *panesPlan, p *pane) {
	if !p.isVisible() && n.window.layout.SavedCell(p) == nil {
		return
	}
	a, ok := n.place(p)
	if ok {
		a, ok = n.clip(p, a)
	}
	if !ok {
		return
	}
	m.areas = append(m.areas, paneArea{p.id, a})
	src := p.view.Shown
	if p == m.pane {
		src = p.base
		if a.width <= m.preview.SX() && a.height <= m.preview.SY() {
			src = m.preview
		}
	}
	n.screen.MoveCursor(a.x, a.y, false)
	if n.fits() {
		copyWithSelection(n.screen, src, a.width, a.height)
	} else {
		n.screen.Preview(src, a.width, a.height)
	}
	m.drawNumber(n.screen, p, a)
}

// drawNumber draws the number of a pane, large when there is room. A pane from
// 10 to 34 has a letter too.
func (m *panesMode) drawNumber(w *screen.Writer, p *pane, a area) {
	index, letter := p.index(), ""
	number := strconv.Itoa(index)
	if index > 9 && index < 35 {
		letter = string(rune('a' + index - 10))
	}
	if a.width < len(number) {
		return
	}
	ses, l, _ := m.windowShown()
	if l == nil {
		l = ses.current
	}
	o := m.pane.window.options
	name := "display-panes-colour"
	if p.window.active == p {
		name = "display-panes-active-colour"
	}
	ft := p.srv().newFormats(nil, nil, 0)
	ft.defaults(nil, ses, l, p)
	small := o.StyleCell(name, ft.expand)
	large := grid.DefaultCell()
	large.BG = small.FG

	hasFormat, least := o.Text("display-panes-format") != "", digitSize
	if hasFormat {
		least = digitSize + 2
	}
	width := len(number)*digitStep - 1
	if a.width < width || a.height < least {
		if width = len(number); letter != "" && a.width >= width+2 {
			width += 2
		}
		w.MoveCursor(a.x+(a.width-width)/2, a.y+a.height/2, false)
		w.Puts(&small, number)
		if width > len(number) {
			w.Puts(&small, " "+letter)
		}
		if hasFormat && a.height > 1 {
			m.drawInfo(w, p, a, &small)
		}
		return
	}
	x, y := a.x+(a.width-width)/2, a.y+(a.height-digitSize)/2
	for _, digit := range number {
		drawDigit(w, x, y, digit, &large, ' ')
		x += digitStep
	}
	if a.height <= digitSize+1 {
		return
	}
	m.drawInfo(w, p, a, &small)
	if letter != "" {
		w.MoveCursor(x-len(letter)-1, y+digitSize, false)
		w.Puts(&small, letter)
	}
}

// drawInfo draws the option display-panes-format in the first line of a pane.
func (m *panesMode) drawInfo(w *screen.Writer, p *pane, a area, look *grid.Cell) {
	ses, l, _ := m.windowShown()
	text := p.srv().expandFor(m.pane.window.options.Text("display-panes-format"), nil, ses, l, p)
	if text != "" {
		w.MoveCursor(a.x, a.y, false)
		drawFormat(w, look, a.width, text)
	}
}

// choose runs the commands for a pane. When something waits for the choice, it
// gets the pane too.
func (m *panesMode) choose(c *client, p *pane) {
	s := p.srv()
	if m.client != nil {
		c = m.client
	}
	name := "%" + strconv.Itoa(int(p.id))
	it := m.item
	add := func(items []*item) {
		if it != nil {
			it = it.insertAfter(items)
		} else {
			c.queue.append(items)
		}
	}
	if m.item != nil || m.client != nil {
		add(s.callback("print a pane", func(it *item) result {
			it.printf("%s", name)
			return resultNormal
		}))
	}
	list, err := m.commands.list([]string{name})
	if err != nil {
		add(s.errorItems(err.Error()))
		return
	}
	var st *state
	if m.item != nil {
		st = m.item.state
	}
	add(s.commandItems(list, st))
}

func (m *panesMode) paneOfKey(k key.Code, e *key.MouseEvent) *pane {
	if m.ignoreKeys || m.session.current == nil {
		return nil
	}
	s := m.pane.srv()
	if k.IsMouse() {
		if k != key.MouseKey(key.TypeMouseDown, 1, key.LocationPane) || e == nil {
			return nil
		}
		x, y, ok := m.pane.mouseAt(e, false)
		if !ok {
			return nil
		}
		for _, a := range slices.Backward(m.areas) {
			if x >= a.x && x < a.x+a.width && y >= a.y && y < a.y+a.height {
				return s.findPane(a.id)
			}
		}
		return nil
	}
	index := 0
	switch {
	case k >= '0' && k <= '9':
		index = int(k - '0')
	case k&key.MaskModifiers == 0 && k&key.MaskKey >= 'a' && k&key.MaskKey <= 'z':
		index = 10 + int(k&key.MaskKey-'a')
	default:
		return nil
	}
	if _, _, w := m.windowShown(); w != nil {
		return w.paneByIndex(index)
	}
	return nil
}

func (m *panesMode) key(c *client, _ *session, _ *link, k key.Code, e *key.MouseEvent) {
	if k == key.C0ESC || k == 'q' {
		m.pane.resetMode()
		return
	}
	p := m.paneOfKey(k, e)
	if p == nil {
		if !m.ignoreKeys && !k.IsMouse() {
			m.pane.resetMode()
		}
		return
	}
	m.pane.window.unzoom(true)
	m.choose(c, p)
	m.pane.resetMode()
}
