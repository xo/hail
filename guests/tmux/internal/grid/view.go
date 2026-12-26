/*
 * Copyright (c) 2008 Nicholas Marriott <nicholas.marriott@gmail.com>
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

// This file translates grid-view.c of tmux (D107).

package grid

import "github.com/xo/hail/guests/tmux/internal/colour"

// View is the screen of a grid. Its rows count from the top of the screen.
type View struct {
	g *Grid
}

// View returns the screen of the grid.
func (g *Grid) View() View {
	return View{g}
}

// Cell returns the cell at x and y.
func (v View) Cell(x, y int) Cell {
	return v.g.Cell(x, v.g.HSize+y)
}

// SetCell stores c at x and y.
func (v View) SetCell(x, y int, c *Cell) {
	v.g.SetCell(x, v.g.HSize+y, c)
}

// SetPadding stores a column of a wide character after its first one.
func (v View) SetPadding(x, y int, bg colour.Colour) {
	v.g.SetPadding(x, v.g.HSize+y, bg)
}

// SetCells is [Grid.SetCells] for the screen.
func (v View) SetCells(x, y int, c *Cell, s []byte, check bool) (wx, wn int, written bool) {
	return v.g.SetCells(x, v.g.HSize+y, c, s, check)
}

// ClearHistory moves the used lines of the screen into the history.
func (v View) ClearHistory(bg colour.Colour) {
	g := v.g
	last := 0
	for y := range g.SY {
		if l := &g.lines[g.HSize+y]; l.used != 0 || l.hasImages() {
			last = y + 1
		}
	}
	if last == 0 {
		v.Clear(0, 0, g.SX, g.SY, bg)
		return
	}
	for range last {
		g.CollectHistory(false)
		g.ScrollHistory(bg)
	}
	if last < g.SY {
		v.Clear(0, 0, g.SX, g.SY-last, bg)
	}
	g.HScrolled = 0
}

// Clear erases an area with the background bg.
func (v View) Clear(x, y, sx, sy int, bg colour.Colour) {
	v.g.Clear(x, v.g.HSize+y, sx, sy, bg)
}

// discardLine empties a line and removes its images.
func (g *Grid) discardLine(y int, bg colour.Colour) {
	g.FreeLines(y, 1)
	g.EmptyLine(y, bg)
	g.unwrap(y - 1)
}

// moveLines moves lines together with their images.
func (g *Grid) moveLines(dy, y, n int, bg colour.Colour, scroll bool) {
	g.saveImages(dy, y, n, scroll, func() { g.MoveLines(dy, y, n, bg) })
}

// ScrollUp moves the lines from upper to lower up by one. The first one goes
// into the history when the grid has one.
func (v View) ScrollUp(upper, lower int, bg colour.Colour) {
	g, n := v.g, lower-upper
	if g.History {
		g.CollectHistory(false)
		if upper == 0 && lower == g.SY-1 {
			g.ScrollHistory(bg)
			return
		}
		upper += g.HSize
		g.saveImages(upper, upper+1, n, true, func() { g.ScrollHistoryRegion(upper, upper+n, bg) })
		return
	}
	upper += g.HSize
	if n == 0 {
		g.discardLine(upper, bg)
		return
	}
	g.moveLines(upper, upper+1, n, bg, true)
}

// ScrollDown moves the lines from upper to lower down by one. The last one goes
// away.
func (v View) ScrollDown(upper, lower int, bg colour.Colour) {
	n := lower - upper
	upper += v.g.HSize
	if n == 0 {
		v.g.discardLine(upper, bg)
		return
	}
	v.g.moveLines(upper+1, upper, n, bg, true)
}

// InsertLines puts n empty lines before the line y.
func (v View) InsertLines(y, n int, bg colour.Colour) {
	v.g.moveLines(v.g.HSize+y+n, v.g.HSize+y, v.g.SY-y-n, bg, false)
}

// InsertLinesRegion puts n empty lines before the line y, and the lines after
// lower stay.
func (v View) InsertLinesRegion(lower, y, n int, bg colour.Colour) {
	left := lower + 1 - y - n
	y += v.g.HSize
	v.g.moveLines(y+n, y, left, bg, false)
	v.g.Clear(0, y+left, v.g.SX, n-left, bg)
}

// DeleteLines removes n lines from the line y.
func (v View) DeleteLines(y, n int, bg colour.Colour) {
	v.g.moveLines(v.g.HSize+y, v.g.HSize+y+n, v.g.SY-y-n, bg, false)
	v.Clear(0, v.g.SY-n, v.g.SX, n, bg)
}

// DeleteLinesRegion removes n lines from the line y, and the lines after lower
// stay.
func (v View) DeleteLinesRegion(lower, y, n int, bg colour.Colour) {
	left := lower + 1 - y - n
	y += v.g.HSize
	v.g.moveLines(y, y+n, left, bg, false)
	v.g.Clear(0, y+left, v.g.SX, n-left, bg)
}

// InsertCells puts n empty cells at x in the line y.
func (v View) InsertCells(x, y, n int, bg colour.Colour) {
	v.g.MoveCells(x+n, x, v.g.HSize+y, v.g.SX-x-n, bg)
	v.Clear(x, y, n, 1, bg)
}

// DeleteCells removes n cells at x from the line y.
func (v View) DeleteCells(x, y, n int, bg colour.Colour) {
	v.g.MoveCells(x, x+n, v.g.HSize+y, v.g.SX-x-n, bg)
	v.Clear(v.g.SX-n, y, n, 1, bg)
}

// StringCells returns the text of n cells from x in the line y.
func (v View) StringCells(x, y, n int) string {
	return v.g.StringCells(x, v.g.HSize+y, n, nil, 0, nil)
}
