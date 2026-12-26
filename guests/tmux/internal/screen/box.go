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

// This file translates screen-write.c of tmux (D107): the lines, the boxes and
// the menus.

package screen

import (
	"github.com/xo/hail/guests/tmux/internal/char"
	"github.com/xo/hail/guests/tmux/internal/grid"
)

// BoxLines is the kind of the lines of a box, in the order of the options
// menu-border-lines and pane-border-lines.
type BoxLines int8

// The kinds of lines.
const (
	BoxDefault BoxLines = iota - 1
	BoxSingle
	BoxDouble
	BoxHeavy
	BoxSimple
	BoxRounded
	BoxPadded
	BoxNone
)

// SetBorder gives c the character of a line. kind is one of the kinds of the
// package grid, such as [grid.CellLR]. BoxNone changes nothing.
func (sh *Shared) SetBorder(c *grid.Cell, lines BoxLines, kind int) {
	if kind < 0 || kind > grid.CellNone {
		return
	}
	switch lines {
	case BoxDouble, BoxHeavy, BoxRounded:
		if sh.Pool.Chars.AmbiguousWide() {
			lines = BoxDefault
		}
	}
	switch lines {
	case BoxNone:
		return
	case BoxSingle, BoxDefault:
		c.Attr |= grid.AttrCharset
		c.Data = char.OneByte(grid.CellBorders[kind])
		return
	case BoxDouble:
		c.Data = borderCharacter(doubleBorders, kind)
	case BoxHeavy:
		c.Data = borderCharacter(heavyBorders, kind)
	case BoxRounded:
		c.Data = borderCharacter(roundedBorders, kind)
	case BoxSimple:
		c.Data = char.OneByte(grid.SimpleBorders[kind])
	case BoxPadded:
		c.Data = char.OneByte(grid.PaddedBorders[kind])
	}
	c.Attr &^= grid.AttrCharset
}

// lineCell returns a copy of c, or of the default cell, for a line.
func lineCell(c *grid.Cell) grid.Cell {
	d := grid.DefaultCell()
	if c != nil {
		d = *c
	}
	d.Attr |= grid.AttrCharset
	return d
}

// row writes a line of n cells, with other kinds of cells at the ends.
func (w *Writer) row(c *grid.Cell, lines BoxLines, n, left, right int) {
	put := func(kind, n int) {
		w.s.shared.SetBorder(c, lines, kind)
		for range n {
			w.Cell(c)
		}
	}
	put(left, 1)
	put(grid.CellLR, max(n-2, 0))
	put(right, 1)
}

// HLine writes a horizontal line of n columns from the cursor. left and right
// say that the line joins another one there. c is the style, or nil. The cursor
// stays.
func (w *Writer) HLine(n int, left, right bool, lines BoxLines, c *grid.Cell) {
	x, y := w.s.X, w.s.Y
	cell := lineCell(c)
	first, last := grid.CellLR, grid.CellLR
	if left {
		first = grid.CellURD
	}
	if right {
		last = grid.CellULD
	}
	w.row(&cell, lines, n, first, last)
	w.setCursor(x, y)
}

// VLine writes a vertical line of n rows from the cursor. top and bottom say
// that the line joins another one there. c is the style, or nil. The cursor
// stays.
func (w *Writer) VLine(n int, top, bottom bool, c *grid.Cell) {
	x, y := w.s.X, w.s.Y
	cell := lineCell(c)
	put := func(joins bool, b byte) {
		if !joins {
			b = 'x'
		}
		w.PutByte(&cell, b)
	}
	put(top, 'w')
	for i := 1; i < n-1; i++ {
		w.setCursor(x, y+i)
		put(false, 0)
	}
	w.setCursor(x, y+n-1)
	put(bottom, 'v')
	w.setCursor(x, y)
}

func (w *Writer) drawText(base *grid.Cell, width int, text string) {
	if draw := w.s.shared.DrawText; draw != nil {
		draw(w, base, width, text)
	} else if width > 0 {
		w.PutsLimit(width, base, text)
	}
}

// Box writes a box of nx columns and ny rows from the cursor, with a title at
// the top when it is not empty. c is the style, or nil. The cursor stays.
func (w *Writer) Box(nx, ny int, lines BoxLines, c *grid.Cell, title string) {
	x, y := w.s.X, w.s.Y
	cell := lineCell(c)
	cell.Flags |= grid.FlagNoPalette

	w.row(&cell, lines, nx, grid.CellRD, grid.CellLD)
	w.setCursor(x, y+ny-1)
	w.row(&cell, lines, nx, grid.CellRU, grid.CellLU)

	w.s.shared.SetBorder(&cell, lines, grid.CellUD)
	for i := 1; i < ny-1; i++ {
		w.setCursor(x, y+i)
		w.Cell(&cell)
		w.setCursor(x+nx-1, y+i)
		w.Cell(&cell)
	}

	if title != "" {
		cell.Attr &^= grid.AttrCharset
		w.MoveCursor(x+2, y, false)
		w.drawText(&cell, nx-4, title)
	}
	w.setCursor(x, y)
}

// Menu is what [Writer.Menu] draws.
type Menu struct {
	Title string
	Items []MenuItem
	// Width is the width of the widest item or of the title, and ItemWidth of
	// the widest item.
	Width, ItemWidth int
}

// MenuItem is a line of a menu.
type MenuItem struct {
	// Name is a text with styles. When it starts with a minus sign, nobody can
	// choose the item.
	Name string
	// Separator makes the item a line between the others.
	Separator bool
}

// MenuStyle is how a menu looks.
type MenuStyle struct {
	Lines BoxLines
	// Item, Border and Choice are the styles of an item, the lines and the
	// item that the user is on.
	Item, Border, Choice grid.Cell
}

// Menu writes a menu at the cursor. choice is the number of the item that the
// user is on, or -1. The cursor stays.
func (w *Writer) Menu(m *Menu, choice int, style *MenuStyle) {
	x, y := w.s.X, w.s.Y
	item := style.Item
	border, width := 0, m.ItemWidth
	if style.Lines != BoxNone {
		border, width = 1, m.Width
		w.Box(width+4, len(m.Items)+2, style.Lines, &style.Border, m.Title)
	}
	for i, it := range m.Items {
		row := y + border + i
		if it.Separator {
			w.MoveCursor(x, row, false)
			w.HLine(width+2+2*border, true, true, style.Lines, &style.Border)
			continue
		}
		off := it.Name != "" && it.Name[0] == '-'
		cell, name := item, it.Name
		if i == choice && !off {
			cell = style.Choice
		}

		w.MoveCursor(x+border, row, false)
		for range width + 2 {
			w.PutByte(&cell, ' ')
		}
		w.MoveCursor(x+border+1, row, false)
		if off {
			cell.Attr |= grid.AttrDim
			name = name[1:]
			// The items after it lose the attribute too, as in C tmux.
			item.Attr &^= grid.AttrDim
		}
		w.drawText(&cell, width, name)
	}
	w.setCursor(x, y)
}
