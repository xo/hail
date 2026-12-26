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

// This file translates screen-write.c of tmux (D107): the changes that wait in a
// screen until a writer sends them.

package screen

import (
	"slices"

	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/grid"
)

type itemKind uint8

const (
	itemText itemKind = iota
	itemClear
	// itemRedraw draws the cells of the grid.
	itemRedraw
)

// item is a part of a line that a client must draw.
type item struct {
	x, used int
	kind    itemKind
	// wrapped says that the text goes on from the line before.
	wrapped bool
	bg      colour.Colour
	cell    grid.Cell
}

// pendingLine is what waits for one row of the screen.
type pendingLine struct {
	// text holds the text of the items at their columns, or is nil.
	text []byte
	// items is in the order of the columns, and no two overlap.
	items []item
}

type scrollKind uint8

const (
	scrollUp scrollKind = iota
	scrollDelete
	scrollInsert
)

// pending is what waits in a screen.
type pending struct {
	// lines is nil until the first writer starts.
	lines []pendingLine
	// Only the rows from start up to end can have an item.
	start, end int

	// scrolled is the number of lines of the scroll that waits, or 0. The
	// clients do it before the items.
	scrolled     int
	scroll       scrollKind
	upper, lower int
	bg           colour.Colour
	// scrollY is the row of the cursor for scrollDelete and scrollInsert.
	scrollY int
}

// makePending makes the empty lists for the size of the screen.
func (s *Screen) makePending() {
	s.pending.lines = make([]pendingLine, s.SY())
	s.resetPending()
}

func (s *Screen) resetPending() {
	s.pending.start, s.pending.end, s.pending.scrolled = 0, 0, 0
}

// HasPending reports whether a change waits that no client shows yet.
func (s *Screen) HasPending() bool {
	return s.pending.start != s.pending.end || s.pending.scrolled != 0
}

// dropPending removes every change that waits.
func (s *Screen) dropPending() {
	if s.pending.lines != nil {
		s.clearItems(0, s.SY())
	}
	s.resetPending()
}

func (s *Screen) clearItems(y, n int) {
	for i := y; i < y+n; i++ {
		s.pending.lines[i].items = s.pending.lines[i].items[:0]
	}
}

// markLines says that the rows from start up to end can have an item.
func (s *Screen) markLines(start, end int) {
	p := &s.pending
	if p.start == p.end {
		p.start, p.end = start, end
		return
	}
	p.start, p.end = min(p.start, start), max(p.end, end)
}

// isRedrawn reports whether the whole row y is an itemRedraw.
func (s *Screen) isRedrawn(y int) bool {
	items := s.pending.lines[y].items
	return len(items) > 0 && items[0].kind == itemRedraw && items[0].x == 0 && items[0].used == s.SX()
}

func (n *item) merges(old *item) bool {
	switch n.kind {
	case itemRedraw:
		return true
	case itemClear:
		return n.bg == old.bg
	}
	// Only the first item of a line can go on from the line before.
	return old.cell.LooksEqual(&n.cell) && (old.x >= n.x || !n.wrapped) && (n.x >= old.x || !old.wrapped)
}

// insert adds n to the line. The items under it go away or get shorter, and one
// of the same kind beside it becomes a part of it.
func (l *pendingLine) insert(n item) {
	start, end := n.x, n.x+n.used
	at := 0
loop:
	for at < len(l.items) {
		old := &l.items[at]
		first, last := old.x, old.x+old.used
		switch {
		case first <= end && last >= start && old.kind == n.kind && n.merges(old):
			start, end = min(start, first), max(end, last)
			n.x, n.used = start, end-start
			n.wrapped = n.wrapped || old.wrapped
			l.items = slices.Delete(l.items, at, at+1)
		case last <= start:
			at++
		case first >= end:
			break loop
		case first >= start && last <= end:
			if first == 0 && old.wrapped {
				n.wrapped = true
			}
			l.items = slices.Delete(l.items, at, at+1)
		case first < start && last <= end:
			old.used = start - first
			at++
		case first >= start:
			old.x, old.used = end, last-end
			break loop
		default:
			// The old item goes on at both sides.
			after := item{x: end, used: last - end, kind: old.kind, bg: old.bg, cell: old.cell}
			old.used = start - first
			at++
			l.items = slices.Insert(l.items, at, after)
			break loop
		}
	}
	l.items = slices.Insert(l.items, at, n)
}

// collectInsert adds an item to the row y. While the changes wait for later,
// each item draws the grid as it is then.
func (s *Screen) collectInsert(n item, y int, wait bool) {
	if wait {
		n.kind = itemRedraw
	}
	s.pending.lines[y].insert(n)
	s.markLines(y, y+1)
}

// collectRedraw makes a client draw an area from the grid.
func (s *Screen) collectRedraw(x, y, nx, ny int) {
	sx, sy := s.SX(), s.SY()
	if s.pending.lines == nil || x < 0 || y < 0 || x >= sx || y >= sy || nx <= 0 || ny <= 0 {
		return
	}
	nx, ny = min(nx, sx-x), min(ny, sy-y)
	for i := y; i < y+ny; i++ {
		if !s.isRedrawn(i) {
			s.collectInsert(item{x: x, used: nx, kind: itemRedraw}, i, false)
		}
	}
}

// keepPending reports whether the changes wait for the end of a synchronized
// update, or for a short time.
func (w *Writer) keepPending() bool {
	return w.s.Mode&ModeSync != 0 || w.pane != nil && w.Input && w.pane.canBatch()
}

// collectClear erases a part of a row on the clients. The grid is changed
// already.
func (w *Writer) collectClear(x, y, n int, bg colour.Colour) {
	if n == 0 || w.s.isRedrawn(y) {
		return
	}
	w.s.collectInsert(item{x: x, used: n, kind: itemClear, bg: bg}, y, w.keepPending())
}

// collectClearCells is collectClear for cells of the row of the cursor that
// were parts of characters, so that each keeps its background.
func (w *Writer) collectClearCells(x, n int) {
	v, start, end := w.s.Grid.View(), x, x+n
	bg := v.Cell(x, w.s.Y).BG
	for x++; x < end; x++ {
		if c := v.Cell(x, w.s.Y).BG; c != bg {
			w.collectClear(start, w.s.Y, x-start, bg)
			start, bg = x, c
		}
	}
	w.collectClear(start, w.s.Y, end-start, bg)
}

// canScrollLines reports whether an insert or a delete of lines can wait.
func (w *Writer) canScrollLines() bool {
	return w.pane != nil && w.pane.Shown == w.s && !w.host.HasPrompt() && w.s.selection == nil && w.s.Grid.Images == nil
}

// collectScrollLines makes an insert or a delete of n lines wait. It reports
// false when that is not possible.
func (w *Writer) collectScrollLines(kind scrollKind, n int, bg colour.Colour) bool {
	s, p := w.s, &w.s.pending
	if s.Mode&ModeSync == 0 || !w.canScrollLines() {
		return false
	}
	if p.scrolled != 0 {
		// Only one can wait. The lines of the first one are then drawn from
		// the grid.
		if p.scroll != scrollUp {
			s.collectRedraw(0, p.scrollY, s.SX(), p.lower+1-p.scrollY)
			p.scrolled = 0
		}
		return false
	}
	if n >= s.Lower+1-s.Y {
		return false
	}
	if p.start != p.end && p.start <= s.Lower && p.end > s.Y {
		return false
	}

	p.scroll, p.scrolled, p.scrollY = kind, n, s.Y
	p.upper, p.lower, p.bg = s.Upper, s.Lower, bg

	y := s.Y
	if kind == scrollDelete {
		y = s.Lower + 1 - n
	}
	s.collectRedraw(0, y, s.SX(), n)
	// A client that cannot scroll draws all of these lines.
	s.markLines(s.Y, s.Lower+1)
	return true
}

// collectScrollUp makes a scroll of the region by one line wait.
func (w *Writer) collectScrollUp(bg colour.Colour) {
	s, p := w.s, &w.s.pending
	if p.scrolled != 0 && (p.scroll != scrollUp || p.upper != s.Upper || p.lower != s.Lower || p.bg != bg) {
		s.collectRedraw(0, 0, s.SX(), s.SY())
		p.scrolled = 0
	}
	if p.scrolled == 0 {
		p.scroll, p.upper, p.lower, p.bg = scrollUp, s.Upper, s.Lower, bg
	}
	p.scrolled = min(p.scrolled+1, s.Lower+1-s.Upper)

	// The first line goes to the end of the region without its items.
	s.clearItems(s.Upper, 1)
	first := p.lines[s.Upper]
	copy(p.lines[s.Upper:s.Lower], p.lines[s.Upper+1:s.Lower+1])

	n := item{used: s.SX(), kind: itemClear, bg: bg}
	if w.keepPending() {
		n.kind = itemRedraw
	}
	first.items = append(first.items, n)
	p.lines[s.Lower] = first
	s.markLines(s.Upper, s.Lower+1)
}

// flushScroll sends the scroll that waits. It reports false when the items have
// no use after it.
func (w *Writer) flushScroll() bool {
	s, p := w.s, &w.s.pending
	c := w.command(OpScrollUp, true, true)
	c.Upper, c.Lower = p.upper, p.lower
	if p.scroll != scrollUp && (c.Obscured || !w.canScrollLines()) {
		s.collectRedraw(0, p.scrollY, s.SX(), p.lower+1-p.scrollY)
		return true
	}
	if w.pane == nil {
		return true
	}
	if c.Obscured {
		w.redrawPane(c)
		return false
	}
	if w.host.HasScrollbarOverlay() {
		w.host.Redraw()
		return false
	}

	// C tmux makes the region shorter here for a pane that goes on below the
	// window. Such a pane is obscured, so that never happens.
	c.N, c.Background = p.scrolled, p.bg
	c.collect = w.collectRedraws
	if p.scroll != scrollUp {
		c.X, c.Y = 0, p.scrollY
		c.Op = OpInsertLine
		if p.scroll == scrollDelete {
			c.Op = OpDeleteLine
		}
	}
	w.host.Draw(c)
	w.host.RedrawScrollbar()
	return true
}

// flushLine sends the items of the row y.
func (w *Writer) flushLine(y int) {
	l := &w.s.pending.lines[y]
	if w.pane != nil {
		for i := range l.items {
			it := &l.items[i]
			for _, r := range w.host.Visible(it.x, y, it.used) {
				w.flushItem(it, l.text, y, r)
			}
		}
	}
	l.items = l.items[:0]
}

// flushItem sends the visible part r of an item.
func (w *Writer) flushItem(it *item, text []byte, y int, r Span) {
	w.setCursor(r.X, y)
	switch it.kind {
	case itemClear:
		c := w.command(OpClearCharacter, true, false)
		c.Background, c.N = it.bg, r.N
		w.host.Draw(c)
	case itemRedraw:
		c := w.command(OpRedrawLine, true, true)
		c.N = r.N
		if w.host.HasPrompt() {
			w.host.Damage(0, y, w.s.SX(), 1)
			return
		}
		w.host.Draw(c)
	default:
		c := w.command(OpCells, false, true)
		if c.Obscured {
			c.Op, c.N = OpRedrawLine, r.N
		} else {
			c.Cell, c.Wrapped = &it.cell, it.wrapped
			c.Text = text[r.X : r.X+r.N]
		}
		w.host.Draw(c)
	}
}

// flush sends what waits, unless it must wait longer. With scrollOnly, it sends
// only a scroll.
func (w *Writer) flush(scrollOnly bool) {
	s, p := w.s, &w.s.pending
	if w.pane != nil && w.host.AwaitsRedraw() {
		s.dropPending()
		return
	}
	end := min(p.end, s.SY())
	if w.keepPending() {
		return
	}
	if p.scrolled != 0 {
		if !w.flushScroll() {
			s.dropPending()
			return
		}
		p.scrolled = 0
	}
	if scrollOnly {
		return
	}

	x, y := s.X, s.Y
	for i := p.start; i < end; i++ {
		w.flushLine(i)
	}
	p.start, p.end = 0, 0
	s.X, s.Y = x, y
}
