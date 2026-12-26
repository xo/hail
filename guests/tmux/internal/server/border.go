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

// This file translates window-border.c of tmux.

package server

import (
	"strconv"

	"github.com/xo/hail/guests/tmux/internal/char"
	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/formatdraw"
	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/screen"
	"github.com/xo/hail/guests/tmux/internal/style"
	"github.com/xo/hail/guests/tmux/internal/tty"
)

// The other values of the option pane-border-lines. The value 0 is a single
// line.
const (
	paneLinesSingle  = 0
	paneLinesDouble  = 1
	paneLinesHeavy   = 2
	paneLinesSimple  = 3
	paneLinesNumber  = 4
	paneLinesSpaces  = 5
	paneLinesRounded = 7
)

// bordersActiveOnly is the value of the option pane-border-type that draws only
// the border of the active pane.
const bordersActiveOnly = 2

// borderStyle is a style of a border that is expanded already.
type borderStyle struct {
	known bool
	cell  grid.Cell
	dim   int
}

// borderStatus is what the drawing knows about the border of a pane.
type borderStatus struct {
	// ranges are the parts of the status line that the mouse can click.
	ranges style.Ranges
	// screen is the status line, and dim its style.
	screen *screen.Screen
	dim    int
	// changed says that the clients must draw it. redraw is the number of the
	// redraw that made it.
	changed bool
	redraw  uint64

	style, active borderStyle
}

func (b *borderStatus) init(s *server) { b.screen = s.screens.New(1, 1, 0) }

// forgetStyles makes the next redraw expand the styles of the borders again.
func (w *window) forgetStyles() {
	for _, p := range w.panes {
		p.borderStatus.style.known, p.borderStatus.active.known = false, false
	}
}

// setFillCells makes the cells for the places without a pane, inside and
// outside the window.
func (w *window) setFillCells() {
	w.insideCell = w.newFillCell(true)
	w.outsideCell = w.newFillCell(false)
}

func (w *window) newFillCell(inside bool) grid.Cell {
	s := w.srv
	ft := s.newFormats(nil, nil, formatNoJobs)
	ft.defaults(nil, nil, nil, w.active)
	ft.add("is_inside", strconv.Itoa(number(inside)))
	ft.add("is_outside", strconv.Itoa(number(!inside)))
	text := ft.expand(w.options.Text("fill-character"))

	scr := s.screens.New(1, 1, 0)
	defer scr.Free()
	wr := screen.NewWriter(scr)
	base := grid.DefaultCell()
	formatdraw.Draw(wr, &base, 1, text, 0)
	wr.Stop()
	if c := scr.Grid.View().Cell(0, 0); c.Data.Width == 1 {
		return c
	}
	c := grid.DefaultCell()
	c.Attr |= grid.AttrCharset
	c.Data = char.OneByte(grid.CellBorders[grid.CellNone])
	return c
}

// fill puts a fill cell on a cell with a style.
func fill(c, with *grid.Cell) {
	c.Data = with.Data
	c.Attr |= with.Attr
	c.Flags |= with.Flags
	if with.FG != colour.Default {
		c.FG = with.FG
	}
	if with.BG != colour.Default {
		c.BG = with.BG
	}
	if with.US != colour.Default {
		c.US = with.US
	}
}

// setBorder puts the character of a border on a cell. lines is a value of the
// option pane-border-lines, and p the pane of the border or nil.
func (s *server) setBorder(c *grid.Cell, p *pane, lines, kind int) {
	if s.chars.AmbiguousWide() && (lines == paneLinesDouble || lines == paneLinesHeavy || lines == paneLinesRounded) {
		lines = paneLinesSingle
	}
	if lines == paneLinesNumber && kind == grid.CellNone {
		lines = paneLinesSingle
	}
	c.Attr &^= grid.AttrCharset
	switch lines {
	case paneLinesNumber:
		c.Data = char.OneByte('*')
		if p != nil {
			c.Data = char.OneByte(byte('0' + p.index()%10))
		}
	case paneLinesDouble:
		c.Data = tty.DoubleBorders.Data(kind)
	case paneLinesHeavy:
		c.Data = tty.HeavyBorders.Data(kind)
	case paneLinesRounded:
		c.Data = tty.RoundedBorders.Data(kind)
	case paneLinesSimple:
		c.Data = char.OneByte(grid.SimpleBorders[kind])
	case paneLinesNone, paneLinesSpaces:
		c.Data = char.OneByte(' ')
	default:
		c.Attr |= grid.AttrCharset
		c.Data = char.OneByte(grid.CellBorders[kind])
	}
}

// borderStyle returns the style of the border of a pane for a client.
func (p *pane) borderStyle(c *client) (cell grid.Cell, dim int) {
	st, option := &p.borderStatus.style, "pane-border-style"
	if p == c.session.current.window.active {
		st, option = &p.borderStatus.active, "pane-active-border-style"
	}
	if !st.known {
		ft := p.srv().newFormats(nil, nil, 0)
		ft.defaults(c, c.session, c.session.current, p)
		st.cell = grid.DefaultCell()
		st.dim = p.options.AddStyle(&st.cell, option, ft.expand).Dim
		st.known = true
	}
	return st.cell, st.dim
}

// makeStatus draws the status line of a pane into its screen. spans are the
// ones of its line in the scene. It returns true when the line changed.
func (p *pane) makeStatus(c *client, width int, spans []span) bool {
	if p.paneStatus() == paneStatusOff || width == 0 {
		return false
	}
	s, w, b := p.srv(), p.window, &p.borderStatus
	ft := s.newFormats(c, nil, formatStatus)
	ft.defaults(c, c.session, c.session.current, p)
	text := ft.expandTime(p.options.Text("pane-border-format"))

	old, oldDim := b.screen, b.dim
	b.screen = s.screens.New(width, 1, 0)
	b.screen.Mode = 0
	wr := screen.NewWriter(b.screen)
	cell, dim := p.borderStyle(c)
	b.dim = dim
	lines := p.borderLines()
	if w.options.Number("pane-border-type") == bordersActiveOnly && p != w.active {
		lines = paneLinesSpaces
	}
	for x := range width {
		s.setBorder(&cell, p, lines, statusBorder(spans, p, x))
		wr.Cell(&cell)
	}
	cell.Attr &^= grid.AttrCharset
	wr.MoveCursor(0, 0, false)
	b.ranges = formatdraw.Draw(wr, &cell, width, text, 0)
	wr.Stop()

	same := b.dim == oldDim && b.screen.Grid.Same(old.Grid)
	old.Free()
	return !same
}

// statusBorder returns the kind of the border under a column of the status line
// of a pane.
func statusBorder(spans []span, p *pane, x int) int {
	for i := range spans {
		if s := &spans[i]; s.pane == p && x >= s.x0() && x < s.x0()+s.width {
			return s.cell
		}
	}
	return grid.CellLR
}

// x0 returns the first column of the span in its pane, its status line or its
// menu.
func (s *span) x0() int { return s.cellData.x }

// drawFormat draws a format with its styles (format_draw of format-draw.c).
func drawFormat(w *screen.Writer, base *grid.Cell, width int, text string) {
	formatdraw.Draw(w, base, width, text, 0)
}

func (s *server) drawText(w *screen.Writer, base *grid.Cell, width int, text string) {
	drawFormat(w, base, width, text)
}
