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

// This file translates tty-draw.c of tmux (D107).

package tty

import (
	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/screen"
)

// maxRun is the size of the buffer for cells with one style.
const maxRun = 1000

// lineState is what the last cell of a line was.
type lineState uint8

const (
	lineFirst lineState = iota
	// lineFlush writes the cells because the buffer is full, and lineNew1 and
	// lineNew2 because the style changed. There are two so that each change
	// makes another state.
	lineFlush
	lineNew1
	lineNew2
	lineEmpty
	lineSame
	lineDone
)

// line is a line that DrawLine draws.
type line struct {
	t     *TTY
	style *Style
	// x and y are the place on the terminal.
	x, y uint32
	// run holds the characters that wait, and width their columns.
	run   []byte
	width int
	// last is the cell before the next one.
	last grid.Cell
	// wrapped says that the line goes on from the one before, so the cursor
	// needs no move.
	wrapped bool
}

// DrawLine draws n cells of the row py of s from the column px, at the column x
// and the row y of the terminal. A nil style changes only the hyperlinks.
func (t *TTY) DrawLine(s *screen.Screen, px, py, n, x, y int, style *Style) {
	if style == nil {
		d := DefaultStyle()
		d.Links = s.Links
		style = &d
	}
	if uint32(x) >= uint32(t.SX) {
		return
	}
	if uint32(x)+uint32(n) >= uint32(t.SX) {
		n = t.SX - x
	}
	g := s.Grid
	row := g.HSize + py
	gl := g.Line(row)
	if n <= 0 || gl == nil {
		return
	}
	// Cells after the last used one can have a background.
	ex := min(s.SX(), gl.Size())

	hidden := t.Flags & FlagNoCursor
	t.Flags |= FlagNoCursor
	t.UpdateMode(t.Mode, s)
	t.RegionOff()
	t.MarginOff()

	l := line{t: t, style: style, x: uint32(x), y: uint32(y), last: grid.DefaultCell()}
	l.last.BG = style.BG
	if cut := t.clearPadding(s, px, row, n, x, y, style); cut == 0 || cut != ex {
		px, n = px+cut, n-cut
		l.x += uint32(cut)
		if py != 0 && l.x == 0 && t.cx >= uint32(t.SX) && t.cy != unknown && t.cy+1 == l.y && n == t.SX {
			before := g.Line(row - 1)
			l.wrapped = before != nil && before.Flags&grid.LineWrapped != 0
		}
		l.draw(s, gl, px, row, n, ex)
	}

	t.Flags = t.Flags&^FlagNoCursor | hidden
	t.UpdateMode(t.Mode, s)
}

// clearPadding erases the columns at the start that belong to a wide character
// before the start. It returns the number of them.
func (t *TTY) clearPadding(s *screen.Screen, px, row, n, x, y int, style *Style) int {
	g := s.Grid
	cut := 0
	for ; cut < n; cut++ {
		c := g.Cell(px+cut, row)
		if c.Flags&grid.FlagPadding == 0 || t.Images != nil && t.Images.HasAt(g, px+cut, row) {
			break
		}
	}
	if cut == 0 {
		return 0
	}
	c := grid.DefaultCell()
	c.FG, c.BG = style.FG, style.BG
	for i := px; i >= 0; i-- {
		if start := g.Cell(i, row); start.Flags&grid.FlagPadding == 0 {
			c = start
			break
		}
	}
	if c.Flags&grid.FlagSelected != 0 {
		c, _ = s.SelectedCell(&c)
	}
	t.ClearLine(&c, x, y, cut, false, style)
	return cut
}

// draw draws n cells from px, where the line has cells up to ex.
func (l *line) draw(s *screen.Screen, gl *grid.Line, px, row, n, ex int) {
	t, g := l.t, s.Grid
	end := min(px+n, ex)
	state := lineFirst
	// from is the first cell of the state.
	from := 0
	for i := 0; ; {
		c := grid.DefaultCell()
		empty, next := 0, lineDone
		if i < n {
			if px+i >= ex {
				empty = n - i
				c = t.mapImage(g, px+i, row, c, &empty)
				// The background changes before the erase.
				if empty != 0 && c.BG != l.last.BG {
					empty = 0
				}
			} else {
				c = t.mapImage(g, px+i, row, g.Cell(px+i, row), nil)
				if empty = l.countEmpty(&c, n-i); empty == 0 {
					c = t.fitCharacter(&c)
				}
				if c.Flags&grid.FlagSelected != 0 {
					c, _ = s.SelectedCell(&c)
				}
			}
			next = l.next(state, &c, empty)
		}

		// A character that does not fit also ends a run of spaces.
		if next != state || empty != 0 && int(c.Data.Width) > n-i {
			if state == lineEmpty {
				t.ClearLine(&l.last, int(l.x+uint32(from)), int(l.y), i-from, l.wrapped, l.style)
				l.wrapped = false
			} else if next != lineSame {
				l.flush(i)
			}
			from = i
		}
		if next == lineDone {
			return
		}
		if next != lineEmpty {
			l.run = append(l.run, c.Data.Bytes[:c.Data.Size]...)
			l.width += int(c.Data.Width)
		}

		state, l.last = next, c
		if empty != 0 {
			i += empty
			if m := countSpaces(gl, px+i, end, &c); m != 0 {
				i += m
				l.last = g.Cell(px+i-1, row)
			}
			continue
		}
		i += max(int(c.Data.Width), 1)
		if c.Data.Size == 1 && c.Data.Width == 1 {
			if m := l.collect(gl, px+i-1, end); m != 0 {
				i += m
				l.width += m
				l.last.Data.Bytes[0] = l.run[len(l.run)-1]
				state = lineSame
			}
		}
	}
}

// mapImage returns the cell that shows a part of an image, or c.
func (t *TTY) mapImage(g *grid.Grid, x, row int, c grid.Cell, empty *int) grid.Cell {
	if t.Images == nil {
		return c
	}
	return *t.Images.MapCell(g, x, row, &c, empty)
}

// next returns the state for the cell c.
func (l *line) next(state lineState, c *grid.Cell, empty int) lineState {
	switch {
	case empty != 0:
		return lineEmpty
	case state == lineFirst:
		return lineSame
	case c.LooksEqual(&l.last):
		if int(c.Data.Size) > maxRun-len(l.run) {
			return lineFlush
		}
		return lineSame
	case state == lineNew1:
		return lineNew2
	}
	return lineNew1
}

// flush writes the characters that wait. They end before the column i.
func (l *line) flush(i int) {
	if len(l.run) == 0 {
		return
	}
	t := l.t
	t.Attributes(&l.last, l.style)
	if x := l.x + uint32(i-l.width); x != 0 || !l.wrapped {
		t.cursor(x, l.y)
	}
	if l.last.Attr&grid.AttrCharset == 0 {
		t.putn(l.run, l.width)
	} else {
		for _, c := range l.run {
			t.putc(c)
		}
	}
	l.run, l.width, l.wrapped = l.run[:0], 0, false
}

// countEmpty returns the number of columns of c that an erase can draw, where n
// columns are left.
func (l *line) countEmpty(c *grid.Cell, n int) int {
	width := int(c.Data.Width)
	switch {
	case width > n:
		return n
	case c.Flags&grid.FlagPadding != 0, width == 0:
		return 1
	case c.Flags&(grid.FlagSelected|grid.FlagNoErase) != 0, c.BG != l.last.BG, c.Attr != 0, c.Link != 0:
		return 0
	case c.Flags&grid.FlagCleared != 0:
		return 1
	case c.Flags&grid.FlagTab != 0:
		return width
	case c.Data.Size == 1 && c.Data.Bytes[0] == ' ':
		return 1
	}
	return 0
}

// countSpaces returns the number of cells from px that are empty in the same way
// as c. It does not need the whole cells.
func countSpaces(gl *grid.Line, px, end int, c *grid.Cell) int {
	if c.Attr != 0 || c.Link != 0 || c.Flags&^(grid.FlagNoPalette|grid.FlagCleared) != 0 || gl.Images != nil {
		return 0
	}
	flags := c.Flags & grid.FlagNoPalette
	n := 0
	for x := px; x < end; x++ {
		p, long, ok := gl.Peek(x)
		if !ok || p.Attr != 0 || p.Link != 0 || p.BG != c.BG {
			break
		}
		// As in C, an erased cell in its long form ends the run.
		if long && (p.Flags != flags || !p.Char.Is(' ')) ||
			!long && (p.Flags&^grid.FlagCleared != flags || p.Flags&grid.FlagCleared == 0 && !p.Char.Is(' ')) {
			break
		}
		n++
	}
	return n
}

// collect adds the characters of ASCII after px that have the style of the one
// at px. It returns the number of them.
func (l *line) collect(gl *grid.Line, px, end int) int {
	most := min(end-px-1, maxRun-len(l.run))
	if most <= 0 || gl.Images != nil {
		return 0
	}
	first, long, ok := gl.Peek(px)
	if !ok || first.Flags&^grid.FlagNoPalette != 0 || first.Attr&grid.AttrCharset != 0 {
		return 0
	}
	if b, ok := first.Char.Byte(); !ok || b < 0x20 || b > 0x7e {
		return 0
	}
	plain := first.Attr == 0 && first.Link == 0
	n := 0
	for ; n < most; n++ {
		p, pl, ok := gl.Peek(px + 1 + n)
		if !ok || pl != long || p.Flags != first.Flags || p.Attr != first.Attr || p.FG != first.FG ||
			p.BG != first.BG || p.US != first.US || p.Link != first.Link {
			break
		}
		b, ok := p.Char.Byte()
		if !ok || b < 0x20 || b > 0x7e || b == ' ' && plain {
			break
		}
		l.run = append(l.run, b)
	}
	return n
}
