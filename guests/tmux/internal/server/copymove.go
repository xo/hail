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
	"github.com/xo/hail/guests/tmux/internal/char"
	"github.com/xo/hail/guests/tmux/internal/grid"
)

// reader returns a cursor over the text, dx columns after the one of the mode.
func (m *copyMode) reader(dx int) *grid.Reader {
	return m.readerAt(m.cx+dx, m.row())
}

func (m *copyMode) readerAt(x, y int) *grid.Reader {
	g := m.backing.Grid
	return grid.NewReader(g, x, min(max(y, 0), g.Rows()-1))
}

// lineLength returns the length of a row without the blanks at its end.
func (m *copyMode) lineLength(y int) int {
	if m.backing.Grid.Line(y) == nil {
		return 0
	}
	return m.backing.Grid.LineLength(y)
}

// limit returns the last column of a row for the cursor. The keys of emacs can
// go one after the text, and those of vi only with onemore.
func (m *copyMode) limit(y int, onemore bool) int {
	if onemore || !m.viKeys() || m.backing.Grid.Line(y) == nil {
		return m.lineLength(y)
	}
	return m.backing.Grid.LineLimit(y)
}

// inRectangle reports whether there is a selection that is a rectangle.
func (m *copyMode) inRectangle() bool { return m.screen.HasSelection() && m.sel.rectangle }

// moveUp moves the cursor to a place that is not after it, and scrolls when
// that is above the screen. The row of the cursor was old.
func (m *copyMode) moveUp(old int, r *grid.Reader) {
	top := m.top()
	var cy, scroll, redraw int
	if r.Y < top {
		scroll = top - r.Y
		redraw = min(old+scroll+1, m.screen.SY())
	} else {
		cy = r.Y - top
		redraw = old - cy + 1
	}
	for range scroll {
		m.cursorUp(true)
	}
	m.setCursor(r.X, cy, false)
	if m.updateSelection(true, false) {
		m.redrawLines(cy, redraw)
	}
}

// moveDown moves the cursor to a place that is not before it, and scrolls when
// that is below the screen.
func (m *copyMode) moveDown(old int, r *grid.Reader, noReset bool) {
	// A reader can go back at the end of the text. In C, the row is then a very
	// large number, and the program scrolls for hours.
	cy := max(r.Y-m.top(), 0)
	last := m.backing.SY() - 1
	redraw := cy - old + 1
	scroll := max(cy-last, 0)
	if scroll > 0 {
		old = max(old-scroll, 0)
		redraw = last + 1 - old
	}
	for range scroll {
		m.cursorDown(true)
	}
	m.setCursor(r.X, min(cy, last), false)
	if m.updateSelection(true, noReset) {
		m.redrawLines(old, redraw)
	}
}

// setCursor moves the cursor on the screen and draws it. It goes not further
// than the end of the line, unless keep is set.
func (m *copyMode) setCursor(cx, cy int, keep bool) {
	if !keep && !m.sel.rectangle && cy >= 0 && cy < m.screen.SY() {
		cx = min(cx, m.limit(m.top()+cy, false))
	}
	oldX, oldY := m.cx, m.cy
	m.cx, m.cy = cx, cy
	if m.updateView() {
		m.redraw()
		return
	}
	width := m.screen.SX()
	switch {
	case m.gutter != 0:
		if m.screen.HasSelection() || m.sel.lines != linesNone || oldY != cy {
			m.redraw()
			return
		}
	case oldY != cy && m.hasCursorLine():
		m.redrawLines(oldY, 1)
		m.redrawLines(cy, 1)
		return
	default:
		if oldX == width {
			m.redrawLines(oldY, 1)
		}
		if cx == width {
			m.redrawLines(cy, 1)
			return
		}
	}
	w := m.pane.view.Writer(nil)
	m.moveCursor(w)
	w.Stop()
}

func (m *copyMode) startOfLine() {
	r := m.reader(0)
	r.StartOfLine(true)
	m.moveUp(m.cy, r)
}

func (m *copyMode) backToIndentation() {
	r := m.reader(0)
	r.BackToIndentation()
	m.moveUp(m.cy, r)
}

func (m *copyMode) endOfLine() {
	r := m.reader(0)
	r.EndOfLine(true, m.inRectangle())
	if !m.inRectangle() {
		r.X = m.limit(r.Y, false)
	}
	m.moveDown(m.cy, r, false)
}

func (m *copyMode) cursorLeft() {
	r := m.reader(0)
	r.Left(true)
	m.moveUp(m.cy, r)
}

func (m *copyMode) cursorRight() {
	r := m.reader(0)
	r.Right(true, m.inRectangle(), !m.viKeys())
	m.moveDown(m.cy, r, false)
}

// rememberColumn keeps the column for the moves up and down.
func (m *copyMode) rememberColumn() {
	limit := m.limit(m.row(), false)
	if m.keepColumn || m.cx != limit {
		m.lastX, m.lastLimit = m.cx, limit
	}
}

// followsEnd reports whether a move up or down goes to the end of a line that
// ends at this column.
func (m *copyMode) followsEnd(limit int) bool {
	return !m.keepColumn && m.cx != limit && (m.cx >= m.lastLimit || m.cx > limit)
}

func (m *copyMode) cursorUp(scrollOnly bool) {
	free, last := !m.inRectangle(), m.screen.SY()-1
	if free {
		m.rememberColumn()
	}
	if m.sel.lines == linesDown && m.row() == m.sel.startY {
		m.otherEnd()
	}
	// The keys of vi keep the cursor in its line, but not in a drag.
	if scrollOnly && m.sel.drag == dragNone && m.viKeys() && m.cy < last {
		m.setCursor(m.cx, m.cy+1, m.keepColumn)
	}
	redraw := func() {
		n := 2
		if m.cy == last {
			n = 1
		}
		m.redrawLines(m.cy, n)
	}
	if scrollOnly || m.cy == 0 {
		if free {
			m.cx = m.lastX
		}
		m.scrollDown(1)
		if scrollOnly {
			redraw()
		}
	} else {
		if free {
			m.setCursor(m.lastX, m.cy-1, m.keepColumn)
		} else {
			m.setCursor(m.cx, m.cy-1, false)
		}
		if m.updateSelection(true, false) {
			redraw()
		}
	}
	m.afterVertical(free)
}

func (m *copyMode) cursorDown(scrollOnly bool) {
	free := !m.inRectangle()
	if free {
		m.rememberColumn()
	}
	if m.sel.lines == linesUp && m.row() == m.sel.endY {
		m.otherEnd()
	}
	if scrollOnly && m.sel.drag == dragNone && m.viKeys() && m.cy > 0 {
		m.setCursor(m.cx, m.cy-1, m.keepColumn)
	}
	if scrollOnly || m.cy == m.screen.SY()-1 {
		if free {
			m.cx = m.lastX
		}
		m.scrollUp(1)
		if scrollOnly && m.cy > 0 {
			m.redrawLines(m.cy-1, 2)
		}
	} else {
		if free {
			m.setCursor(m.lastX, m.cy+1, m.keepColumn)
		} else {
			m.setCursor(m.cx, m.cy+1, false)
		}
		if m.updateSelection(true, false) {
			m.redrawLines(m.cy-1, 2)
		}
	}
	m.afterVertical(free)
}

// afterVertical moves the cursor to the end of its line when it follows the
// ends, and to the end of the selection when that has whole lines.
func (m *copyMode) afterVertical(free bool) {
	move := func(x int) {
		m.setCursor(x, m.cy, false)
		if m.updateSelection(true, false) {
			m.redrawLines(m.cy, 1)
		}
	}
	if free {
		if limit := m.limit(m.row(), false); m.followsEnd(limit) {
			move(limit)
		}
	}
	switch m.sel.lines {
	case linesDown:
		if m.sel.rectangle {
			move(m.backing.SX())
		} else {
			move(m.lineLength(m.row()))
		}
	case linesUp:
		move(0)
	}
}

// jumpTo moves the cursor to the character of the last jump, or stays.
func (m *copyMode) jumpTo(kind copyJumpKind) {
	d := &m.jump.char
	switch kind {
	case jumpForward:
		if r := m.reader(1); r.Jump(d) {
			m.moveDown(m.cy, r, false)
		}
	case jumpBackward:
		r := m.reader(0)
		r.Left(false)
		if r.JumpBack(d) {
			m.moveUp(m.cy, r)
		}
	case jumpToForward:
		if r := m.reader(2); r.Jump(d) {
			r.Left(true)
			m.moveDown(m.cy, r, false)
		}
	case jumpToBackward:
		r := m.reader(0)
		r.Left(false)
		r.Left(false)
		if r.JumpBack(d) {
			r.Right(true, false, !m.viKeys())
			m.moveUp(m.cy, r)
		}
	}
}

func (m *copyMode) nextWord(separators string) {
	r := m.reader(0)
	r.NextWord(separators)
	m.moveDown(m.cy, r, false)
}

// wordEnd returns the end of the word at the cursor or after it.
func (m *copyMode) wordEnd(separators string) *grid.Reader {
	r := m.reader(0)
	if !m.viKeys() {
		r.NextWordEnd(separators)
		return r
	}
	if r.InSet(copyWhitespace) == 0 {
		r.Right(true, false, false)
	}
	r.NextWordEnd(separators)
	r.Left(true)
	return r
}

func (m *copyMode) nextWordEnd(separators string, noReset bool) {
	m.moveDown(m.cy, m.wordEnd(separators), noReset)
}

// wordStart returns the start of the word at the cursor.
func (m *copyMode) wordStart(separators string) *grid.Reader {
	r := m.reader(0)
	r.PreviousWord(separators, false, true)
	return r
}

func (m *copyMode) previousWord(separators string, already bool) {
	r := m.reader(0)
	r.PreviousWord(separators, already, !m.viKeys())
	m.moveUp(m.cy, r)
}

// movePrompt moves the cursor to the next prompt of the shell, or the one
// before. With output, it goes to the output of a command.
func (m *copyMode) movePrompt(down, output bool) {
	g := m.backing.Grid
	flag := grid.LineStartPrompt
	if output {
		flag = grid.LineStartOutput
	}
	step, end := -1, 0
	if down {
		step, end = 1, g.Rows()-1
	}
	for y := m.row(); y != end; {
		y += step
		l := g.Line(y)
		if l == nil {
			return
		}
		if l.Flags&flag != 0 {
			m.scrollTo(0, y, false)
			return
		}
	}
}

func (m *copyMode) previousParagraph() {
	y := m.row()
	for y > 0 && m.lineLength(y) == 0 {
		y--
	}
	for y > 0 && m.lineLength(y) > 0 {
		y--
	}
	m.scrollTo(0, y, false)
}

func (m *copyMode) nextParagraph() {
	y, last := m.row(), m.history()+m.screen.SY()-1
	for y < last && m.lineLength(y) == 0 {
		y++
	}
	for y < last && m.lineLength(y) > 0 {
		y++
	}
	m.scrollTo(m.lineLength(y), y, false)
}

// jumpToMark changes the places of the cursor and the mark.
func (m *copyMode) jumpToMark() {
	x, y := m.markX, m.markY
	m.markX, m.markY, m.showMark = m.cx, m.row(), true
	m.scrollTo(x, y, false)
}

// The brackets that have a partner, in pairs.
const (
	openBrackets  = "{[("
	closeBrackets = "}])"
)

// bracket returns the place of a character in one of the sets of brackets, or
// -1.
func bracket(c *grid.Cell, set string) int {
	if c.Data.Size != 1 || c.Flags&grid.FlagPadding != 0 {
		return -1
	}
	for i := range len(set) {
		if set[i] == c.Data.Bytes[0] {
			return i
		}
	}
	return -1
}

func isByte(d *char.Data, b byte) bool { return d.Size == 1 && d.Bytes[0] == b }

// nesting returns the change of the depth at a cell for a search from the
// bracket from to its partner to.
func nesting(c *grid.Cell, from, to byte) int {
	switch {
	case c.Flags&grid.FlagPadding != 0:
	case isByte(&c.Data, from):
		return 1
	case isByte(&c.Data, to):
		return -1
	}
	return 0
}

// previousBracket moves the cursor to the partner of a closing bracket. It
// returns false when the line of the cursor is empty.
func (m *copyMode) previousBracket() bool {
	g := m.backing.Grid
	x, y := m.cx, m.row()
	if m.lineLength(y) == 0 {
		return false
	}
	c := g.Cell(x, y)
	n := bracket(&c, closeBrackets)
	if n == -1 && !m.vi && x > 0 {
		x--
		c = g.Cell(x, y)
		n = bracket(&c, closeBrackets)
	}
	if n == -1 {
		if !m.vi {
			m.previousWord(closeBrackets, true)
		}
		return true
	}
	for depth := 1; depth != 0; {
		if x == 0 {
			length := 0
			for y > 0 && length == 0 {
				y--
				length = m.lineLength(y)
			}
			if length == 0 {
				return true
			}
			x = length
		}
		x--
		c = g.Cell(x, y)
		depth += nesting(&c, closeBrackets[n], openBrackets[n])
	}
	m.scrollTo(x, y, false)
	return true
}

// nextBracket moves the cursor to the partner of an opening bracket. It returns
// false when a repeat has no use.
func (m *copyMode) nextBracket() bool {
	g := m.backing.Grid
	x, y := m.cx, m.row()
	length, last := m.lineLength(y), g.Rows()-1
	if length == 0 {
		return false
	}
	n := -1
	for tried := false; ; {
		c := g.Cell(x, y)
		if m.vi && bracket(&c, closeBrackets) != -1 {
			m.previousFromClosing(x, y)
			return false
		}
		if n = bracket(&c, openBrackets); n != -1 {
			break
		}
		if !m.vi {
			if tried || x > length {
				m.nextWordEnd(openBrackets, false)
				return true
			}
			x++
			tried = true
			continue
		}
		// The keys of vi look for a bracket up to the end of the line.
		if x <= length {
			x++
			continue
		}
		l := g.Line(y)
		if y == last || l.Flags&grid.LineWrapped == 0 || l.Size() > g.SX {
			return true
		}
		x = 0
		y++
		length = m.lineLength(y)
	}
	for depth := 1; depth != 0; {
		if x <= length {
			x++
		} else {
			if y == last {
				return true
			}
			x = 0
			y++
			length = m.lineLength(y)
		}
		c := g.Cell(x, y)
		depth += nesting(&c, openBrackets[n], closeBrackets[n])
	}
	m.scrollTo(x, y, false)
	return true
}

// previousFromClosing goes back from a closing bracket to its partner. Without
// one, the cursor returns to where it was.
func (m *copyMode) previousFromClosing(x, y int) {
	oldX, oldY := m.cx, m.row()
	m.scrollTo(x, y, false)
	m.repeat(m.previousBracket)
	c := m.backing.Grid.Cell(m.cx, m.row())
	if bracket(&c, closeBrackets) != -1 {
		m.scrollTo(oldX, oldY, false)
	}
}

// repeat calls fn as often as the prefix says, until it returns false.
func (m *copyMode) repeat(fn func() bool) {
	for range m.prefix {
		if !fn() {
			return
		}
	}
}
