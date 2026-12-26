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
	"fmt"
	"strconv"

	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/format"
	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/image"
	"github.com/xo/hail/guests/tmux/internal/screen"
)

// copyNumbers says whether the lines have numbers.
type copyNumbers uint8

const (
	numbersOff copyNumbers = iota
	// numbersFromOption follows the option copy-mode-line-numbers, and
	// numbersOn shows them even when that is off.
	numbersFromOption
	numbersOn
)

// The values of the option copy-mode-line-numbers.
const (
	numberNone = iota
	numberDefault
	numberAbsolute
	numberRelative
	numberHybrid
)

// numberMode returns which numbers show.
func (m *copyMode) numberMode() int {
	if m.lineNumbers == numbersOff {
		return numberNone
	}
	mode := int(m.pane.window.options.Number("copy-mode-line-numbers"))
	if m.lineNumbers == numbersOn && mode == numberNone {
		return numberDefault
	}
	return mode
}

func (m *copyMode) numbersActive() bool { return m.numberMode() != numberNone }

// numbersAbsolute reports whether a line number counts from the start of the
// history, and not from the end.
func (m *copyMode) numbersAbsolute() bool { return m.numberMode() >= numberAbsolute }

func (m *copyMode) setLineNumbers(on, force bool) {
	next := numbersOff
	if on {
		next = numbersFromOption
		if force && m.pane.window.options.Number("copy-mode-line-numbers") == numberNone {
			next = numbersOn
		}
	}
	if m.lineNumbers != next || m.numbersActive() != on {
		m.lineNumbers = next
		m.redraw()
	}
}

// hasCursorLine reports whether the line of the cursor has a style of its own.
func (m *copyMode) hasCursorLine() bool {
	return m.pane.window.options.Text("copy-mode-current-line-style") != "default"
}

// gutterWidth returns the width of the line numbers with the space after them.
func (m *copyMode) gutterWidth() int {
	if !m.numbersActive() {
		return 0
	}
	digits := max(len(strconv.Itoa(m.history()+m.backing.SY()+1)), 3)
	if m.screen.SX() < digits+3 {
		return 0
	}
	return digits + 1
}

// updateView moves the text beside the line numbers, so that the cursor and its
// match show. It reports whether something changed.
func (m *copyMode) updateView() bool {
	g, gutter, ox := m.backing.Grid, m.gutterWidth(), 0
	if gutter != 0 {
		x, y := m.cx, m.row()
		c := g.Cell(x, y)
		for x > 0 && c.Flags&grid.FlagPadding != 0 {
			x--
			c = g.Cell(x, y)
		}
		right := x + max(int(c.Data.Width), 1)
		if at, ok := m.markIndex(m.cx, y); ok && m.search.marks != nil && m.search.marks[at] != 0 {
			_, last := m.matchAround(at)
			right = max(right, min(m.cx+last-at+1, g.SX))
		}
		// The right side stays until the cursor goes off the left one.
		ox = min(m.ox, gutter)
		if x < ox {
			ox = 0
		}
		if right > ox+m.screen.SX()-gutter {
			ox = min(gutter, x)
		}
	}
	if ox == m.ox && gutter == m.gutter {
		return false
	}
	m.ox, m.gutter = ox, gutter
	m.screen.SetSelectionOffset(gutter, ox)
	m.images.known = false
	return true
}

// shownX returns the column of the screen for a column of the text.
func (m *copyMode) shownX(x int) int {
	switch {
	case m.gutter == 0:
		return x
	case x < m.ox:
		return m.gutter
	}
	return min(x+m.gutter-m.ox, m.screen.SX()-1)
}

// textX returns the column of the text for a column of the screen.
func (m *copyMode) textX(x int) int { return m.ox + max(x-m.gutter, 0) }

// formats returns the formats for the options of the mode.
func (m *copyMode) formats() *formats {
	ft := m.pane.srv().newFormats(nil, nil, 0)
	ft.defaults(nil, nil, nil, m.pane)
	return ft
}

// copyStyles are the styles of the parts of the mode.
type copyStyles struct {
	ft                             *formats
	position, match, current, mark grid.Cell
	line, number, currentNumber    grid.Cell
}

func (m *copyMode) styles() *copyStyles {
	ft, o := m.formats(), m.pane.window.options
	get := func(name string) grid.Cell {
		c := o.StyleCell(name, ft.expand)
		c.Flags |= grid.FlagNoPalette
		return c
	}
	st := &copyStyles{
		ft:       ft,
		position: get("copy-mode-position-style"),
		match:    get("copy-mode-match-style"),
		current:  get("copy-mode-current-match-style"),
		mark:     get("copy-mode-mark-style"),
		line:     get("copy-mode-current-line-style"),
	}
	if m.gutter != 0 {
		st.number = get("copy-mode-line-number-style")
		st.currentNumber = get("copy-mode-current-line-number-style")
	}
	return st
}

// styleCell gives a cell of the text the style of the line of the cursor, of
// the mark and of a match.
func (m *copyMode) styleCell(c *grid.Cell, x, y int, st *copyStyles) {
	if y == m.row() {
		if st.line.FG != colour.Default {
			c.FG = st.line.FG
		}
		if st.line.BG != colour.Default {
			c.BG = st.line.BG
		}
		c.Attr |= st.line.Attr
	}
	inverse := false
	use := func(from *grid.Cell) {
		c.Attr, c.FG, c.BG = from.Attr, from.FG, from.BG
		if inverse {
			c.FG, c.BG = from.BG, from.FG
		}
	}
	if m.showMark && y == m.markY {
		inverse = x == m.markX
		use(&st.mark)
	}
	marks := m.search.marks
	if marks == nil {
		return
	}
	at, ok := m.markIndex(x, y)
	if !ok || marks[at] == 0 {
		return
	}
	if m.isCurrentMatch(at) {
		use(&st.current)
	} else {
		use(&st.match)
	}
}

// isCurrentMatch reports whether a marked cell is in the match of the cursor.
func (m *copyMode) isCurrentMatch(at int) bool {
	marks := m.search.marks
	cursor, after, ok := m.markIndexAtCursor()
	if !ok {
		return false
	}
	if (after || cursor != 0) && !m.viKeys() && m.search.down {
		// The keys of emacs leave the cursor after the match.
		if !after {
			cursor--
		}
	} else if after {
		return false
	}
	if marks[cursor] != marks[at] {
		return false
	}
	start, end := m.matchAround(cursor)
	return at >= start && at <= end
}

// writeText writes n columns of a row of the text at a place of the screen.
func (m *copyMode) writeText(w *screen.Writer, x, y, row, n int, st *copyStyles) {
	g, s := m.backing.Grid, m.screen
	blank := grid.DefaultCell()
	end := m.ox + n
	w.MoveCursor(x, y, false)
	for tx := m.ox; tx < end; tx++ {
		at := x + tx - m.ox
		c := g.Cell(tx, row)
		width := int(c.Data.Width)
		if tx+width > end {
			w.PutByte(&blank, ' ')
			continue
		}
		if image.AreaHasImages(g, tx, row, width, 1) {
			s.Grid.View().SetCell(at, y, &c)
			w.MoveCursor(at+width, y, false)
			continue
		}
		m.styleCell(&c, tx, row, st)
		switch {
		case c.Flags&grid.FlagPadding != 0:
			// A column of a wide character that starts before the first one.
			if s.Y == y && s.X <= at {
				c.Flags &^= grid.FlagPadding
				w.MoveCursor(at, y, false)
				w.PutByte(&c, ' ')
			}
		case c.Flags&grid.FlagTab != 0:
			c.Flags &^= grid.FlagTab
			for range width {
				w.PutByte(&c, ' ')
			}
		default:
			w.Cell(&c)
		}
	}
}

// lineNumber returns the number for a row of the screen.
func (m *copyMode) lineNumber(y int) int {
	mode := m.numberMode()
	switch {
	case mode == numberDefault:
		return max(m.oy-y, y-m.oy)
	case mode == numberAbsolute, mode == numberHybrid && y == m.cy:
		return m.top() + y + 1
	}
	return max(m.cy-y, y-m.cy)
}

// writeLine writes a row of the screen.
func (m *copyMode) writeLine(w *screen.Writer, y int, st *copyStyles) {
	s, width, row := m.screen, m.screen.SX()-m.gutter, m.top()+y
	if m.gutter != 0 {
		c := &st.number
		if y == m.cy {
			c = &st.currentNumber
		}
		w.MoveCursor(0, y, false)
		w.PutsLimit(m.gutter, c, fmt.Sprintf("%*d ", m.gutter-1, m.lineNumber(y)))
	}
	m.writeText(w, m.gutter, y, row, width, st)
	m.copyImages(w, y, row, width)

	// What follows is not a part of the text, so it removes the images under it.
	old := w.Input
	w.Input = true
	if y == 0 && s.Upper < s.Lower && !m.hidePosition {
		if text := m.pane.window.options.Text("copy-mode-position-format"); text != "" {
			if text = st.ft.expand(text); text != "" {
				w.MoveCursor(m.gutter, 0, false)
				drawFormat(w, &st.position, width, text)
			}
		}
	}
	if m.gutter == 0 && y == m.cy && m.cx >= s.SX() {
		blank := grid.DefaultCell()
		w.MoveCursor(s.SX()-1, y, false)
		w.PutByte(&blank, '$')
	}
	w.Input = old
}

// copyImages copies the images of a row of the text to a row of the screen.
func (m *copyMode) copyImages(w *screen.Writer, y, row, width int) {
	g := m.screen.Grid
	at := g.HSize + y
	l := g.Line(at)
	if l == nil {
		return
	}
	if l.Images != nil && g.Images != nil {
		g.Images.FreeLine(l)
		l.Images = nil
	}
	image.CopyArea(g, m.gutter, at, m.backing.Grid, m.ox, row, width, 1)
	if m.images.refresh && w.Pane() != nil && image.AreaHasImages(g, m.gutter, at, width, 1) {
		m.pane.Damage(m.gutter, y, width, 1)
	}
}

// writeLines writes n rows of the screen from y on.
func (m *copyMode) writeLines(w *screen.Writer, y, n int) {
	m.writeRows(w, m.styles(), y, n)
}

// writeRows is writeLines with styles that the caller has. A row that is not on
// the screen has no effect.
func (m *copyMode) writeRows(w *screen.Writer, st *copyStyles, y, n int) {
	for end := min(y+n, m.screen.SY()); y < end; y++ {
		if y >= 0 {
			m.writeLine(w, y, st)
		}
	}
}

// moveCursor puts the cursor of the screen at the place of the one of the mode.
func (m *copyMode) moveCursor(w *screen.Writer) {
	w.MoveCursor(m.shownX(m.cx), max(m.cy, 0), false)
}

// updateImages notes whether the images on the screen must be drawn again.
func (m *copyMode) updateImages() {
	base := m.top()
	m.images = copyImages{base: base, known: true, refresh: !m.images.known || base != m.images.base}
}

// writer returns a writer to the screen. The clients do not see each change
// when the whole pane is drawn later anyway.
func (m *copyMode) writer() *screen.Writer {
	if m.gutter != 0 || m.pane.HasScrollbarOverlay() {
		return screen.NewWriter(m.screen)
	}
	return m.pane.view.Writer(nil)
}

// redrawLines draws n rows of the screen again from y on.
func (m *copyMode) redrawLines(y, n int) {
	if m.updateView() {
		y, n = 0, m.screen.SY()
	}
	m.updateImages()
	w := m.writer()
	m.writeLines(w, y, n)
	m.finish(w)
}

// finish puts the cursor in its place and ends the writer.
func (m *copyMode) finish(w *screen.Writer) {
	m.moveCursor(w)
	w.Stop()
	if m.gutter != 0 {
		m.pane.flags |= paneRedraw | paneRedrawScrollbar
	} else {
		m.pane.redrawScrollbarLater()
	}
}

func (m *copyMode) redraw() { m.redrawLines(0, m.screen.SY()) }

// addFormats adds the variables of the mode.
func (m *copyMode) addFormats(ft *formats) {
	number := func(name string, n int) { ft.add(name, strconv.Itoa(n)) }
	flag := func(name string, on bool) { ft.add(name, flagText(on)) }
	g, history := m.backing.Grid, m.history()

	at := "0"
	if l := g.Line(m.top()); l != nil {
		if t := g.LineTime(l); !t.IsZero() {
			at = strconv.FormatInt(t.Unix(), 10)
		}
	}
	ft.add("top_line_time", at)

	number("scroll_position", m.oy)
	if m.numbersAbsolute() {
		number("copy_position", m.top()+1)
		number("copy_position_limit", history+g.SY)
	} else {
		number("copy_position", m.oy)
		number("copy_position_limit", history)
	}
	flag("copy_line_numbers", m.numbersActive())
	flag("refresh_active", m.refreshing)
	flag("rectangle_toggle", m.sel.rectangle)
	number("copy_cursor_x", m.cx)
	number("copy_cursor_y", m.cy)

	s := &m.sel
	selected := m.screen.HasSelection()
	if selected {
		number("selection_start_x", s.startX)
		number("selection_start_y", s.startY)
		number("selection_end_x", s.endX)
		number("selection_end_y", s.endY)
	}
	flag("selection_active", selected && s.drag != dragNone)
	flag("selection_present", selected && (m.vi || s.endX != s.startX || s.endY != s.startY))
	ft.add("selection_mode", s.unit.String())

	flag("search_present", m.search.marks != nil)
	flag("search_timed_out", m.search.timedOut)
	if m.search.count != -1 {
		flag("search_count_present", true)
		number("search_count", m.search.count)
		flag("search_count_partial", m.search.more)
		if m.search.index != -1 {
			number("search_count_current", m.search.index)
		}
	}
	text := func(name string, get func() string) {
		ft.AddFunc(name, func() format.Value { return format.Text(get()) })
	}
	text("search_match", m.matchAtCursor)
	text("copy_cursor_word", func() string { return m.textWordAt(m.cx, m.cy) })
	text("copy_cursor_line", func() string { return m.lineAt(m.cy) })
	text("copy_cursor_hyperlink", func() string { return m.hyperlinkAt(m.shownX(m.cx), m.cy) })
}

// wordAt returns the word at a place of the screen.
func (m *copyMode) wordAt(x, y int) string {
	if x < m.gutter {
		return ""
	}
	return m.textWordAt(m.textX(x), y)
}

// textWordAt returns the word at a column of the text in a row of the screen.
func (m *copyMode) textWordAt(x, y int) string {
	if m.backing.Grid.Line(m.top()+y) == nil {
		return ""
	}
	return format.Word(m.backing.Grid, x, m.top()+y, m.pane.srv().sessionOptions.Text("word-separators"))
}

// lineAt returns the text of a row of the screen.
func (m *copyMode) lineAt(y int) string {
	if m.backing.Grid.Line(m.top()+y) == nil {
		return ""
	}
	return format.Line(m.backing.Grid, m.top()+y)
}

// hyperlinkAt returns the address of the hyperlink at a place of the screen.
func (m *copyMode) hyperlinkAt(x, y int) string {
	g := m.screen.Grid
	return format.Hyperlink(g, x, g.HSize+y, m.screen.Links)
}
