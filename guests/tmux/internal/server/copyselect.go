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
	"strings"

	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/screen"
)

// copySelection is the selection of the mode. It stays here when the screen has
// none any more. The rows count from the start of the history.
type copySelection struct {
	startX, startY int
	endX, endY     int

	drag      copyDrag
	lines     copyLines
	unit      copyUnit
	rectangle bool

	// separators are those of the words that the user selects.
	separators string
	// originX and originY are where a selection of words or lines began. The
	// first word or line stays selected, and its ends are the other places.
	originX, originY         int
	firstStartX, firstStartY int
	firstEndX, firstEndY     int
}

// copyDrag says which end of the selection follows the cursor.
type copyDrag uint8

const (
	dragNone copyDrag = iota
	dragEnd
	dragStart
)

// copyLines says that the selection has whole lines, and on which side of the
// first one the cursor is.
type copyLines uint8

const (
	linesNone copyLines = iota
	linesDown
	linesUp
)

// copyUnit is what a move of the cursor adds to the selection.
type copyUnit uint8

const (
	unitChar copyUnit = iota
	unitWord
	unitLine
)

func (u copyUnit) String() string {
	switch u {
	case unitWord:
		return "word"
	case unitLine:
		return "line"
	}
	return "char"
}

// before reports whether the first place is before the second one.
func before(x, y, x2, y2 int) bool { return y < y2 || y == y2 && x < x2 }

// startSelection starts a selection at the cursor.
func (m *copyMode) startSelection() {
	s := &m.sel
	s.startX, s.startY = m.cx, m.row()
	s.endX, s.endY = s.startX, s.startY
	s.drag = dragEnd
	m.setSelection(true, false)
}

// clearSelection removes the selection. The cursor then goes back to the end of
// its line.
func (m *copyMode) clearSelection() {
	m.screen.ClearSelection()
	m.sel.drag, m.sel.lines, m.sel.unit = dragNone, linesNone, unitChar
	if limit := m.limit(m.row(), m.sel.rectangle); m.cx > limit {
		m.setCursor(limit, m.cy, false)
	}
}

// followCursor moves an end of the selection to the cursor. With noReset, a
// selection of words or lines does not grow to whole ones.
func (m *copyMode) followCursor(noReset bool) {
	s := &m.sel
	if s.drag == dragNone {
		return
	}
	start := s.drag == dragStart
	x, y := m.cx, m.row()
	switch {
	case noReset || s.unit == unitChar:
	case s.unit == unitWord:
		start = before(x, y, s.originX, s.originY)
		if start {
			r := m.wordStart(s.separators)
			x, y = r.X, r.Y
		} else if x >= m.lineLength(y) || m.backing.Grid.InSet(x+1, y, copyWhitespace) == 0 {
			r := m.wordEnd(s.separators)
			x, y = r.X, r.Y
		}
	default:
		start = s.originY > y
		if start {
			x = 0
		} else {
			y = max(y, s.firstEndY)
			x = m.lineLength(y)
		}
	}
	reset := !noReset && s.unit != unitChar
	if start {
		if reset {
			s.endX, s.endY = s.firstEndX, s.firstEndY
		}
		s.startX, s.startY = x, y
		return
	}
	if reset {
		s.startX, s.startY = s.firstStartX, s.firstStartY
	}
	s.endX, s.endY = x, y
}

// onScreen returns an end of the selection as a place on the screen. side is -1
// for one above the screen and 1 for one below it.
func (m *copyMode) onScreen(x, y int) (sx, sy, side int) {
	y -= m.top()
	last := m.screen.SY() - 1
	switch {
	case y < 0:
		if !m.sel.rectangle {
			x = 0
		}
		return x, 0, -1
	case y > last:
		if !m.sel.rectangle {
			x = m.screen.SX() - 1
		}
		return x, last, 1
	}
	return x, y, 0
}

// updateSelection moves the selection after the cursor when there is one. It
// reports whether a part of it shows.
func (m *copyMode) updateSelection(redraw, noReset bool) bool {
	if !m.screen.HasSelection() && m.sel.lines == linesNone {
		return false
	}
	changed := m.setSelection(redraw, noReset)
	if m.sel.unit == unitWord && redraw {
		m.redraw()
	}
	return changed
}

// updateSelectionView is updateSelection after a scroll. Without a drag, the
// ends stay at their text.
func (m *copyMode) updateSelectionView(redraw bool) {
	if m.sel.drag != dragNone {
		m.updateSelection(redraw, false)
		return
	}
	s := m.sel
	m.updateSelection(redraw, true)
	m.sel.startX, m.sel.startY, m.sel.endX, m.sel.endY = s.startX, s.startY, s.endX, s.endY
}

// setSelection gives the selection to the screen. It reports whether a part of
// it shows.
func (m *copyMode) setSelection(redraw, noReset bool) bool {
	m.followCursor(noReset)
	s := &m.sel
	x, y, side := m.onScreen(s.startX, s.startY)
	endX, endY, endSide := m.onScreen(s.endX, s.endY)
	if side == endSide && side != 0 {
		m.screen.HideSelection()
		return false
	}

	c := m.pane.window.options.StyleCell("copy-mode-selection-style", m.formats().expand)
	c.Flags |= grid.FlagNoPalette
	m.screen.SetSelection(screen.Selection{
		StartX: x, StartY: y, EndX: endX, EndY: endY, Rectangle: s.rectangle, Emacs: !m.vi, Cell: c,
	})
	m.screen.SetSelectionOffset(m.gutter, m.ox)

	if s.rectangle && redraw {
		// The caller does not know which lines a rectangle changes.
		other := endY
		if s.drag == dragEnd {
			other = y
		}
		first := min(other, m.cy)
		m.redrawLines(first, max(other, m.cy)-first+1)
	}
	return true
}

// otherEnd moves the cursor to the other end of the selection.
func (m *copyMode) otherEnd() {
	s := &m.sel
	if !m.screen.HasSelection() && s.lines == linesNone {
		return
	}
	switch s.lines {
	case linesDown:
		s.lines = linesUp
	case linesUp:
		s.lines = linesDown
	}
	x, y := s.endX, s.endY
	if s.drag == dragEnd {
		s.drag = dragStart
		x, y = s.startX, s.startY
	} else {
		s.drag = dragEnd
	}

	m.cx = x
	switch top, height := m.top(), m.screen.SY(); {
	case y < top:
		m.oy, m.cy = m.history()-y, 0
	case y > top+height:
		m.oy, m.cy = m.history()-y+height-1, height-1
	default:
		// C puts the cursor one row below the screen when y is top+height.
		m.cy = y - top
	}
	if limit := m.limit(m.row(), s.rectangle); !m.keepColumn && m.cx > limit {
		m.cx = limit
	}
	m.updateSelection(true, true)
	m.redraw()
}

func (m *copyMode) setRectangle(on bool) {
	m.sel.lines = linesNone
	m.sel.rectangle = on
	if limit := m.limit(m.row(), on); m.cx > limit {
		m.setCursor(limit, m.cy, false)
	}
	m.updateSelection(true, false)
	m.redraw()
}

// selectLine selects the line of the cursor and the n-1 lines after it.
func (m *copyMode) selectLine(n int) {
	s := &m.sel
	s.lines, s.rectangle, s.unit = linesDown, false, unitLine
	s.originX, s.originY = m.cx, m.row()

	m.startOfLine()
	s.firstStartX, s.firstStartY = m.cx, m.row()
	s.firstEndY = s.firstStartY
	m.startSelection()
	m.endOfLine()
	s.firstEndY = m.row()
	s.firstEndX = m.lineLength(s.firstEndY)
	for range n - 1 {
		m.cursorDown(false)
		m.endOfLine()
	}
}

// selectWord selects the word at the cursor.
func (m *copyMode) selectWord(separators string) {
	s, g := &m.sel, m.backing.Grid
	s.lines, s.rectangle, s.unit = linesDown, false, unitWord
	s.originX, s.originY = m.cx, m.row()
	s.separators = separators

	m.previousWord(separators, false)
	x, y := m.cx, m.row()
	s.firstStartX, s.firstStartY = x, y
	m.startSelection()

	// A word can have one character.
	nextX, nextY := x+1, y
	if l := g.Line(y); l != nil && l.Flags&grid.LineWrapped != 0 && nextX > g.SX-1 {
		nextX, nextY = 0, y+1
	}
	if x >= m.lineLength(y) || g.InSet(nextX, nextY, copyWhitespace) == 0 {
		m.nextWordEnd(separators, true)
	} else {
		m.setCursor(x, m.cy, false)
		if m.updateSelection(true, true) {
			m.redrawLines(m.cy, 1)
		}
	}
	s.firstEndX, s.firstEndY = m.cx, m.row()
	if s.originY > s.firstEndY {
		s.originX, s.originY = s.firstEndX, s.firstEndY
	} else {
		s.originX = min(s.originX, s.firstEndX)
	}
}

// parseCopyUnit returns the unit that a user names.
func parseCopyUnit(name string) (copyUnit, bool) {
	switch strings.ToLower(name) {
	case "char", "c":
		return unitChar, true
	case "word", "w":
		return unitWord, true
	case "line", "l":
		return unitLine, true
	}
	return 0, false
}

// setUnit changes what the cursor selects. A selection grows to whole words or
// lines.
func (m *copyMode) setUnit(unit copyUnit, separators string) copyAction {
	s, g := &m.sel, m.backing.Grid
	s.unit = unit
	if unit == unitWord {
		s.separators = separators
	}
	if unit == unitChar || !m.screen.HasSelection() {
		return copyMoved
	}

	// The end that does not follow the cursor is where the selection began.
	fixedX, fixedY := s.startX, s.startY
	if s.drag == dragStart {
		fixedX, fixedY = s.endX, s.endY
	}
	x, y, endX, endY := s.startX, s.startY, s.endX, s.endY
	if before(endX, endY, x, y) {
		x, y, endX, endY = endX, endY, x, y
	}
	first, last := grid.NewReader(g, x, y), grid.NewReader(g, endX, endY)
	if unit == unitWord {
		first.PreviousWord(separators, false, true)
		last.NextWordEnd(separators)
		if m.viKeys() {
			last.Left(true)
		}
	} else {
		first.StartOfLine(true)
		last.EndOfLine(true, false)
	}
	s.rectangle = false
	s.startX, s.startY, s.endX, s.endY = first.X, first.Y, last.X, last.Y
	s.firstStartX, s.firstStartY, s.firstEndX, s.firstEndY = first.X, first.Y, last.X, last.Y
	s.originX, s.originY = fixedX, fixedY

	switch {
	case s.drag == dragNone:
		s.lines = linesDown
	case before(m.cx, m.row(), fixedX, fixedY):
		s.lines, s.drag = linesUp, dragStart
		m.scrollTo(first.X, first.Y, true)
	default:
		s.lines, s.drag = linesDown, dragEnd
		cx := last.X
		if unit == unitLine {
			cx = m.limit(last.Y, false)
		}
		m.scrollTo(cx, last.Y, true)
	}
	if unit == unitWord {
		m.setSelection(false, true)
	} else if s.drag == dragNone {
		m.setSelection(false, false)
	}
	return copyRedraw
}

// selectOutput selects the output of the command at the cursor, or with all the
// whole text.
func (m *copyMode) selectOutput(all bool) copyAction {
	out, ok := m.outputRange(all)
	if !ok || len(m.rangeText(out)) == 0 {
		return copyNothing
	}
	m.clearSelection()
	m.sel.lines, m.sel.rectangle, m.sel.unit = linesNone, false, unitChar
	m.scrollTo(out.StartX, out.StartY, true)
	m.startSelection()

	x, y := out.EndX, out.EndY
	if m.vi {
		// The end is a part of the selection, so go back to the last character.
		length, _ := m.copyLength(y)
		x = min(x, length)
		if x == 0 && y > 0 {
			y--
			var wrapped bool
			if x, wrapped = m.copyLength(y); wrapped && x > 0 {
				x--
			}
		} else {
			r := m.readerAt(x, y)
			r.Left(true)
			x, y = r.X, r.Y
		}
	}
	m.scrollTo(x, y, true)
	return copyRedraw
}

// isInSelection reports whether a place of the screen is in the selection. When
// it is, atEnd says that the end of the selection is nearer than the start.
func (m *copyMode) isInSelection(x, y int) (in, atEnd bool) {
	if !m.screen.HasSelection() {
		return false, false
	}
	s, top := &m.sel, m.top()
	textX, textY := m.textX(x), top+y
	if x >= m.gutter && y < m.screen.SY() {
		if textX == s.startX && textY == s.startY {
			return true, false
		}
		if textX == s.endX && textY == s.endY {
			return true, true
		}
	}
	if (x != m.shownX(m.cx) || y != m.cy) && !m.screen.IsSelected(x, y) {
		return false, false
	}
	distance := func(x, y int) int64 {
		d := int64(textY-y)*int64(m.screen.SX()+1) + int64(textX-x)
		return max(d, -d)
	}
	return true, distance(s.startX, s.startY) > distance(s.endX, s.endY)
}
