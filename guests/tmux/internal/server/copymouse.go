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
	"time"

	"github.com/xo/hail/guests/tmux/internal/key"
)

// dragInterval is the time between two scrolls while the mouse stays at the
// edge.
const dragInterval = 50 * time.Millisecond

// mouseCopyMode returns the copy mode of the pane of an event, or nil.
func (s *server) mouseCopyMode(ev *key.MouseEvent) *copyMode {
	_, _, p := s.mousePane(ev)
	if p == nil {
		return nil
	}
	return p.copyMode()
}

// followMouse moves the cursor to the mouse.
func (s *server) followMouse(ev *key.MouseEvent) {
	m := s.mouseCopyMode(ev)
	if m == nil {
		return
	}
	if x, y, ok := m.pane.mouseAt(ev, false); ok {
		m.setCursor(m.textX(x), y, false)
	}
}

// startCopyDrag starts a selection with the mouse, or moves an end of the
// selection under it.
func (c *client) startCopyDrag(ev *key.MouseEvent) {
	m := c.srv.mouseCopyMode(ev)
	if m == nil {
		return
	}
	x, y, ok := m.pane.mouseAt(ev, true)
	if !ok {
		return
	}
	c.mouse.dragUpdate, c.mouse.dragRelease = (*client).updateCopyDrag, (*client).endCopyDrag

	s := &m.sel
	in, atEnd := m.isInSelection(x, y)
	x = m.textX(x)
	// A drag from the word or the line that the user selected goes on with
	// words or lines.
	if s.unit == unitChar || !in || x < s.firstStartX || x > s.firstEndX || m.top()+y != s.firstStartY {
		s.lines, s.unit = linesNone, unitChar
	} else if s.drag == dragNone {
		s.drag = dragEnd
	}

	switch s.unit {
	case unitWord:
		m.setCursor(x, y, false)
		r := m.wordStart(s.separators)
		m.setCursor(r.X, r.Y-m.top(), false)
	case unitLine:
		m.setCursor(0, y, false)
	default:
		m.setCursor(x, y, false)
		if !in {
			m.startSelection()
			break
		}
		s.drag = dragStart
		if atEnd {
			s.drag = dragEnd
		}
		m.updateSelection(true, false)
	}
	m.redraw()
	c.updateCopyDrag(ev)
}

// updateCopyDrag moves the end of the selection to the mouse. At the edge of
// the pane the text scrolls.
func (c *client) updateCopyDrag(ev *key.MouseEvent) {
	m := c.srv.mouseCopyMode(ev)
	if m == nil {
		return
	}
	x, y, ok := m.pane.mouseAt(ev, false)
	if !ok {
		m.dragTimer.stop()
		return
	}
	oldX, oldY := m.cx, m.cy
	m.setCursor(m.textX(x), y, false)
	if m.updateSelection(true, false) {
		first := min(oldY, m.cy)
		m.redrawLines(first, max(oldY, m.cy)-first+1)
	}
	atEdge := y == 0 || y == m.screen.SY()-1
	if atEdge && oldY == m.cy && oldX != m.cx {
		return
	}
	m.dragTimer.stop()
	if atEdge {
		m.scrollAtEdge(y)
	}
}

// scrollAtEdge scrolls by one line when a row is the first or the last one, and
// again a little later.
func (m *copyMode) scrollAtEdge(y int) {
	if y != 0 && y != m.screen.SY()-1 {
		return
	}
	m.dragTimer = m.pane.srv().after(dragInterval, func() {
		if m.pane.copyMode() == m {
			m.scrollAtEdge(m.cy)
		}
	})
	if y == 0 {
		m.cursorUp(true)
	} else {
		m.cursorDown(true)
	}
}

// endCopyDrag ends the drag. The selection stays. The server calls it with an
// event that is not valid yet, and it then does nothing, as in C.
func (c *client) endCopyDrag(ev *key.MouseEvent) {
	m := c.srv.mouseCopyMode(ev)
	if m == nil {
		return
	}
	if m.numbersActive() {
		c.updateCopyDrag(ev)
	}
	m.sel.drag = dragNone
	m.dragTimer.stop()
}
