/* $OpenBSD: window-copy.c,v 1.460 2026/12/21 09:31:36 nicm Exp $ */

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
	"math"
	"time"

	"github.com/xo/hail/guests/tmux/internal/cmdlang"
	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/image"
)

// refreshInterval is the time between two looks at the output of the program.
const refreshInterval = 50 * time.Millisecond

// markVisible marks the matches on the screen again after a scroll.
func (m *copyMode) markVisible() {
	if m.search.marks != nil && !m.search.timedOut {
		m.markMatches(nil, m.search.regex, true)
	}
}

// scrollTo moves the cursor to a place of the text. When that is not on the
// screen, it goes a quarter of the screen away from the edge. With quiet, the
// caller draws the screen.
func (m *copyMode) scrollTo(x, y int, quiet bool) {
	g, old := m.backing.Grid, m.oy
	m.cx = x
	if top := m.top(); y >= top && y < top+g.SY {
		m.cy = y - top
	} else {
		gap := max(g.SY/4, 1)
		var offset int
		switch {
		case y < g.SY:
		case y > g.HSize+g.SY-gap:
			offset = g.HSize
		default:
			offset = y + gap - g.SY
		}
		m.cy, m.oy = y-offset, g.HSize-offset
	}
	if !quiet {
		m.markVisible()
	}
	m.updateSelection(true, false)
	if m.oy != old {
		m.pane.showScrollbar(true)
	}
	if !quiet {
		m.redraw()
	}
}

// scrollUp moves the text up by n lines, to newer ones.
func (m *copyMode) scrollUp(n int) {
	n = min(n, m.oy)
	if n <= 0 {
		return
	}
	m.oy -= n
	if !m.afterScroll() {
		return
	}
	height := m.screen.SY()
	w, st := m.writer(), m.styles()
	w.MoveCursor(0, 0, false)
	w.DeleteLine(n, colour.Default)
	m.writeRows(w, st, height-n, n)
	m.writeLine(w, 0, st)
	if height > 1 {
		m.writeLine(w, 1, st)
	}
	if height > 3 {
		m.writeLine(w, height-2, st)
	}
	if m.screen.HasSelection() && height > n {
		m.writeLine(w, height-n-1, st)
	}
	m.finish(w)
}

// scrollDown moves the text down by n lines, to older ones.
func (m *copyMode) scrollDown(n int) {
	// C scrolls not at all when the history is shorter than n.
	if n > m.history() {
		return
	}
	n = min(n, m.history()-m.oy)
	if n <= 0 {
		return
	}
	m.oy += n
	if !m.afterScroll() {
		return
	}
	w, st := m.writer(), m.styles()
	w.MoveCursor(0, 0, false)
	w.InsertLine(n, colour.Default)
	m.writeRows(w, st, 0, n)
	if m.screen.HasSelection() && m.screen.SY() > n || n == 1 {
		m.writeRows(w, st, n, 1)
	}
	m.finish(w)
}

// afterScroll updates what depends on the lines that show. It returns false
// when it drew the whole screen, because moving the lines is not enough.
func (m *copyMode) afterScroll() bool {
	m.pane.showScrollbar(true)
	m.markVisible()
	m.updateSelectionView(false)
	g := m.backing.Grid
	if m.updateView() || m.hasCursorLine() ||
		image.AreaHasImages(g, 0, m.top(), m.screen.SX(), m.screen.SY()) ||
		m.gutter != 0 && m.numberMode() != numberAbsolute {
		m.redraw()
		return false
	}
	m.updateImages()
	return true
}

// scrollOffset returns the number of lines above the screen and the length of the
// history, for a scrollbar.
func (m *copyMode) scrollOffset() (offset, size int, ok bool) { return m.top(), m.history(), true }

// scrollView moves the view up by n lines, or down when n is negative. The
// cursor stays on the screen, and moves only when the view cannot.
func (m *copyMode) scrollView(n int) {
	switch {
	case n >= 0 && m.oy+n > m.history():
		m.oy, m.cy = m.history(), max(m.cy-n, 0)
	case n < 0 && m.oy < -n:
		m.oy, m.cy = 0, min(m.cy-n, m.backing.SY()-1)
	default:
		m.oy += n
	}
}

// followLine keeps the cursor at the end of its line after a scroll, as the
// moves up and down do.
func (m *copyMode) followLine() {
	if !m.inRectangle() && m.followsEnd(m.limit(m.row(), false)) {
		m.endOfLine()
	}
}

// atEnd reports whether a scroll down ends the mode.
func (m *copyMode) atEnd(exit bool) bool { return exit && m.oy == 0 && !m.screen.HasSelection() }

func (m *copyMode) pageSize(half bool) int {
	switch height := m.screen.SY(); {
	case height <= 2:
		return 1
	case half:
		return height / 2
	default:
		return height - 2
	}
}

func (m *copyMode) pageUp(half bool) {
	m.rememberColumn()
	m.cx = m.lastX
	m.scrollView(m.pageSize(half))
	m.followLine()
	m.afterPage()
}

// pageDown returns true when the mode must end, because it is at the end and
// exit is set.
func (m *copyMode) pageDown(half, exit bool) bool {
	m.rememberColumn()
	m.cx = m.lastX
	m.scrollView(-m.pageSize(half))
	m.followLine()
	if m.atEnd(exit) {
		return true
	}
	m.afterPage()
	return false
}

func (m *copyMode) afterPage() {
	m.markVisible()
	m.updateSelection(true, false)
	m.pane.showScrollbar(true)
	m.redraw()
}

// dragSlider scrolls to where the mouse drags the slider of the scrollbar. grip
// is the row in the slider at which the drag started, and y the row of the
// mouse in the window.
func (p *pane) dragSlider(grip, y int, exit bool) {
	m := p.copyMode()
	if m == nil {
		return
	}
	p.window.redrawActiveSwitch(p, true)
	p.window.setActive(p, false)

	slider := min(max(y-p.y-grip, 0), p.height-p.sliderHeight)
	offset, size, _ := m.scrollOffset()
	// This is the other way round of what the drawing of a scrollbar does.
	next := int(float32(slider) * (float32(size+p.height) / float32(p.height)))

	m.rememberColumn()
	m.cx = m.lastX
	m.scrollView(offset - next)
	m.sel.drag = dragNone // the selection does not follow the scrollbar
	m.followLine()
	if m.atEnd(exit) {
		p.resetMode()
		return
	}
	m.markVisible()
	m.updateSelectionView(true)
	p.showScrollbar(true)
	m.redraw()
}

// moveLineTo scrolls so that the line of the cursor is in a row of the screen.
// It does nothing when there is not enough text.
func (m *copyMode) moveLineTo(row int) {
	n := m.cy - row
	if n > 0 && m.oy >= n {
		m.scrollUp(n)
		m.cy -= n
	} else if n < 0 && m.top() >= -n {
		m.scrollDown(-n)
		m.cy -= n
	}
	m.updateSelectionView(false)
}

// copyRecentre is the place to which recentre-top-bottom moves the line of the
// cursor.
type copyRecentre uint8

const (
	recentreMiddle copyRecentre = iota
	recentreTop
	recentreBottom
)

func (m *copyMode) recentreTopBottom() {
	cy, old, last := m.cy, m.oy, m.screen.SY()-1
	if row := m.row(); m.recentreRow != row {
		m.recentre, m.recentreRow = recentreMiddle, row
	}
	// The line moves as far as the text allows, and the cursor with it.
	switch m.recentre {
	case recentreMiddle:
		m.recentre = recentreTop
		if middle := last / 2; cy < middle {
			m.scrollDown(middle - cy)
		} else {
			m.scrollUp(cy - middle)
		}
	case recentreTop:
		m.recentre = recentreBottom
		m.scrollUp(cy)
	default:
		m.recentre = recentreMiddle
		m.scrollDown(last - cy)
	}
	m.cy = cy + m.oy - old
	m.updateSelectionView(false)
}

// gotoLine scrolls to a line. The number is the one of the first line that
// shows, or the number of lines above the end.
func (m *copyMode) gotoLine(text string) {
	n64, err := cmdlang.ParseNumber(text, -1, math.MaxInt32)
	if err != nil {
		return
	}
	n, history := int(n64), m.history()
	switch {
	case m.numbersAbsolute():
		m.oy = history - min(max(n-1, 0), history)
	case n < 0 || n > history:
		m.oy = history
	default:
		m.oy = n
	}
	m.updateSelection(true, false)
	m.redraw()
}

func (m *copyMode) historyTop() {
	if m.sel.lines == linesDown && m.row() == m.sel.startY {
		m.otherEnd()
	}
	old := m.oy
	m.cx, m.cy, m.oy = 0, 0, m.history()
	m.afterJump(old)
}

func (m *copyMode) historyBottom() {
	if m.sel.lines == linesUp && m.row() == m.sel.endY {
		m.otherEnd()
	}
	old := m.oy
	m.toEnd()
	m.afterJump(old)
}

// toEnd moves the cursor to the end of the last line.
func (m *copyMode) toEnd() {
	m.cy, m.oy = m.screen.SY()-1, 0
	m.cx = m.limit(m.row(), false)
}

func (m *copyMode) afterJump(old int) {
	m.markVisible()
	m.updateSelection(true, false)
	if m.oy != old {
		m.pane.showScrollbar(true)
	}
}

func (m *copyMode) setKeepColumn(on bool) {
	if m.keepColumn != on {
		m.keepColumn = on
		m.lastX, m.lastLimit = m.cx, m.limit(m.row(), false)
	}
}

// refresh copies the text of the pane again. When the cursor is in the last
// row, it stays there and shows new output. Otherwise the same lines stay on
// the screen.
func (m *copyMode) refresh() {
	follow := m.oy == 0 && m.cy == m.screen.SY()-1
	m.oy = min(m.oy, m.history())
	top := m.top()
	base := m.source.base
	if !m.syncBacking() {
		m.backing.Free()
		m.backing, _, _ = cloneScreen(m.pane.srv().screens, base, m.screen, m.source != m.pane)
	}
	switch {
	case follow:
		m.toEnd()
	case top <= m.history():
		m.oy = m.history() - top
	default:
		m.cy, m.oy = 0, m.history()
	}
	m.snapshot(base.Grid)
	m.backingChanged()
}

// canRefresh reports whether the mode shows the text of its own pane. Another
// pane can go away, and a view has no program.
func (m *copyMode) canRefresh() bool { return !m.isView && m.source == m.pane }

func (m *copyMode) setRefresh(on bool) {
	switch {
	case !on:
		m.refreshing = false
		m.refreshTimer.stop()
	case m.canRefresh() && !m.refreshing:
		m.refreshing = true
		m.startRefreshTimer()
	}
}

func (m *copyMode) startRefreshTimer() {
	m.refreshTimer = m.pane.srv().after(refreshInterval, m.refreshLater)
}

// refreshLater is what the timer calls.
func (m *copyMode) refreshLater() {
	p := m.pane
	// Another mode can cover this one. C then stops the timer for good.
	if p.copyMode() != m || !m.refreshing {
		return
	}
	if p.flags&paneUnseenChanges != 0 && !m.screen.HasSelection() && m.sel.drag == dragNone {
		p.flags |= paneRedraw // so that the clients see one redraw
		m.refresh()
		m.redraw()
		p.flags &^= paneUnseenChanges
	}
	m.startRefreshTimer()
}
