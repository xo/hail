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

// This file translates screen-write.c of tmux (D107): the cells.

package screen

import (
	"github.com/xo/hail/guests/tmux/internal/char"
	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/grid"
)

// End stores the text that Add and AddText kept.
func (w *Writer) End() {
	s, v := w.s, w.s.Grid.View()
	if w.text.used == 0 {
		return
	}
	it := w.text
	w.text = item{}
	start, end := s.X, s.X+it.used
	redrawn := s.isRedrawn(s.Y)

	check := w.pane != nil && w.Input && !it.wrapped
	for _, x := range []int{start, end} {
		if x >= s.SX() || v.Cell(x, s.Y).Flags&grid.FlagPadding == 0 {
			continue
		}
		// The text cuts a wide character or a tab.
		check = false
		first := x
		var c grid.Cell
		for first > 0 {
			first--
			if c = v.Cell(first, s.Y); c.Flags&grid.FlagPadding == 0 {
				break
			}
		}
		after := first + int(c.Data.Width)
		w.clearPadding(x)
		if c.Flags&grid.FlagTab == 0 {
			if first < start {
				w.collectClearCells(first, start-first)
			}
			if after > end {
				w.collectClearCells(end, after-end)
			}
		}
	}
	if s.Grid.Images != nil {
		check = false
	}
	w.damageImages(s.X, s.Y, it.used, 1)

	text := s.pending.lines[s.Y].text[start:end]
	var changed bool
	it.x, it.used, changed = v.SetCells(start, s.Y, &it.cell, text, check)
	if changed && !redrawn {
		s.collectInsert(it, s.Y, w.keepPending())
	}
	w.setCursor(end, -1)
}

// textBuffer returns the buffer for the text of the row of the cursor.
func (w *Writer) textBuffer() []byte {
	l := &w.s.pending.lines[w.s.Y]
	if l.text == nil {
		l.text = make([]byte, w.s.SX())
	}
	return l.text
}

// AddText is [Writer.Add] for each printable character of ASCII at the start of
// text, in the style of c. It returns the number of bytes that it took. This is
// 0 when Add must take the next one.
func (w *Writer) AddText(c *grid.Cell, text []byte) int {
	s, sx := w.s, w.s.SX()
	if c.Flags&grid.FlagTab != 0 || c.Attr&grid.AttrCharset != 0 || s.Mode&ModeInsert != 0 || s.selection != nil {
		return 0
	}
	room := sx - s.X - w.text.used
	if room <= 0 {
		return 0
	}
	if s.Mode&ModeWrap == 0 {
		// Cell writes the last column.
		room--
	}
	n := 0
	for n < min(len(text), room) && text[n] >= 0x20 && text[n] <= 0x7e {
		n++
	}
	if n == 0 {
		return 0
	}
	if w.text.used == 0 {
		w.text.cell = *c
		w.text.cell.Data = char.OneByte(text[0])
	}
	copy(w.textBuffer()[s.X+w.text.used:], text[:n])
	w.text.used += n
	return n
}

// Add writes the cell c at the cursor. It keeps a printable character of ASCII,
// to write it together with the next ones. The caller calls [Writer.End] when
// the style of the cell changes.
func (w *Writer) Add(c *grid.Cell) {
	s, sx := w.s, w.s.SX()
	// Without ModeWrap, Cell writes the last column, because the cursor stays
	// there.
	if c.Data.Width != 1 || c.Data.Size != 1 || c.Data.Bytes[0] >= 0x7f || c.Flags&grid.FlagTab != 0 ||
		c.Attr&grid.AttrCharset != 0 || s.Mode&ModeWrap == 0 && s.X+w.text.used >= sx-1 ||
		s.Mode&ModeInsert != 0 || s.selection != nil {
		w.End()
		w.flush(false)
		w.Cell(c)
		return
	}

	if s.X+w.text.used > sx-1 {
		w.End()
	}
	if s.X > sx-1 {
		w.text.wrapped = true
		w.Linefeed(true, colour.Default)
		w.setCursor(0, -1)
	}
	if w.text.used == 0 {
		w.text.cell = *c
	}
	w.textBuffer()[s.X+w.text.used] = c.Data.Bytes[0]
	w.text.used++
}

// isUnchanged reports whether the cell at the cursor is c already. wide also
// looks at a character of two or three bytes.
func (w *Writer) isUnchanged(l *grid.Line, c *grid.Cell, wide bool) bool {
	x := w.s.X
	p, extended, ok := l.Peek(x)
	if !ok {
		d := grid.DefaultCell()
		return c.Equal(&d)
	}
	if !extended {
		// C tmux does not find a cell with one of the 256 colours. It also
		// does not look at the colour of the underscore and the hyperlink of
		// c, so a cell that differs only in these is not written.
		b, one := p.Char.Byte()
		return one && (p.FG|p.BG)&colour.Flag256 == 0 && c.Flags == p.Flags && c.Attr == p.Attr && c.FG == p.FG &&
			c.BG == p.BG && c.Data.Width == 1 && c.Data.Size == 1 && c.Data.Bytes[0] == b
	}
	if !wide || w.pane == nil || !w.Input || x >= l.Used() ||
		c.Flags&(grid.FlagTab|grid.FlagPadding|grid.FlagSelected) != 0 ||
		c.Data.Width != 1 || c.Data.Size < 2 || c.Data.Size > 3 {
		return false
	}
	packed, _ := w.s.Grid.Pool().Chars.Pack(&c.Data)
	return p == grid.Packed{Char: packed, Attr: c.Attr, Flags: c.Flags, FG: c.FG, BG: c.BG, US: c.US, Link: c.Link}
}

// Cell writes the cell c at the cursor and sends it. A character that joins the
// one before it goes into its cell.
func (w *Writer) Cell(c *grid.Cell) {
	if c.Flags&grid.FlagPadding == 0 && !w.combine(c) {
		w.write(c, 0)
	}
}

// write is Cell for a character that has a cell of its own. The first oldWidth
// columns of it are on the screen already.
func (w *Writer) write(c *grid.Cell, oldWidth int) {
	s, v := w.s, w.s.Grid.View()
	sx, width := s.SX(), int(c.Data.Width)
	wraps := s.Mode&ModeWrap != 0
	if width > sx {
		return
	}
	w.flush(true)
	if !wraps && width > 1 && s.X != sx && s.X > sx-width {
		return
	}

	// added is the number of columns that the mode ModeInsert inserts.
	added := width
	if s.X <= sx-width {
		added -= oldWidth
	}
	wrapped := wraps && s.X > sx-width
	if wrapped {
		w.Linefeed(true, colour.Default)
		w.setCursor(0, -1)
		w.flush(false)
	}
	if s.X > sx-width || s.Y > s.SY()-1 {
		return
	}

	insert := s.Mode&ModeInsert != 0 && added != 0
	skip, redraw := true, false
	if insert {
		at := s.X + width - added
		redraw = w.clearPadding(at)
		redraw = w.clearPadding(sx-added) || redraw
		v.InsertCells(at, s.Y, added, colour.Default)
		skip = false
	}
	x := s.X

	if s.Grid.Images != nil {
		skip = false
		w.damageImages(x, s.Y, width, 1)
	}

	// The cell can cut a tab or a wide character at both ends.
	l := w.line(s.Y)
	if l.Flags&grid.LineExtended != 0 {
		cut := w.clearPadding(x)
		cut = w.clearPadding(x+width) || cut
		if cut {
			redraw, skip = true, false
		}
	}
	for i := x + 1; i < x+width; i++ {
		v.SetPadding(i, s.Y, c.BG)
		skip = false
	}
	skip = skip && w.isUnchanged(l, c, oldWidth == 0 && !wrapped)

	selected := s.IsSelected(x, s.Y)
	if selected != (c.Flags&grid.FlagSelected != 0) {
		marked := *c
		marked.Flags ^= grid.FlagSelected
		v.SetCell(x, s.Y, &marked)
	} else if !skip {
		v.SetCell(x, s.Y, c)
	}

	// Without ModeWrap, the cursor stays in the last column.
	last := sx
	if !wraps {
		last--
	}
	w.setCursor(min(x+width, last), -1)

	if skip && !selected {
		return
	}
	if insert {
		w.flush(false)
	}
	if insert || redraw {
		if !w.shouldDrawLines(s.Y, 1) {
			return
		}
	} else if !w.shouldDraw(x, s.Y, width, 1) {
		return
	}
	if w.pane != nil {
		w.drawCell(c, x, width, oldWidth, added, insert, redraw, selected)
	}
}

// drawCell sends the cell that write stored at x.
func (w *Writer) drawCell(c *grid.Cell, x, width, oldWidth, added int, insert, redraw, selected bool) {
	s := w.s
	cmd := w.command(OpCell, false, false)
	cmd.X = x
	cmd.Invalidate = oldWidth != 0
	if insert {
		if w.isObscured() {
			w.redrawLine(cmd, s.Y)
			return
		}
		// The background is the colour 0, as in C tmux. The cell then covers
		// the new columns.
		cmd.Op, cmd.X, cmd.N = OpInsertCharacter, x+width-added, added
		w.host.Draw(cmd)
		cmd.Op, cmd.X = OpCell, x
	}
	if redraw {
		w.redrawLine(cmd, s.Y)
		return
	}

	cell := *c
	if selected {
		cell, _ = s.SelectedCell(c)
	}
	cmd.Cell = &cell
	spans := w.host.Visible(x, s.Y, width)
	if visibleColumns(spans) >= width {
		w.host.Draw(cmd)
		return
	}
	// The columns that show of a wide character are spaces.
	cell.Data = char.OneByte(' ')
	for _, r := range spans {
		for i := range r.N {
			cmd.X = r.X + i
			w.host.Draw(cmd)
		}
	}
}

func visibleColumns(spans []Span) int {
	n := 0
	for _, r := range spans {
		n += r.N
	}
	return n
}

// combine adds the character of c to the cell before the cursor, when the two
// make one. It reports false when c needs a cell of its own.
func (w *Writer) combine(c *grid.Cell) bool {
	s, v := w.s, w.s.Grid.View()
	chars := s.Grid.Pool().Chars
	d := &c.Data
	x, y := s.X, s.Y

	if d.IsHangulFiller() {
		return true
	}
	// Such a character has no use without another one.
	variation := d.IsVariation()
	alone := d.IsJoiner() || variation || d.Width == 0
	force := variation && s.shared.VariationWide
	if d.Size < 2 || x == 0 {
		return alone
	}

	n := 1
	last := v.Cell(x-1, y)
	if x != 1 && last.Flags&grid.FlagPadding != 0 {
		n = 2
		last = v.Cell(x-2, y)
	}
	if n != int(last.Data.Width) || last.Flags&grid.FlagPadding != 0 {
		return alone
	}

	if width, ok := chars.Join(&last.Data, d); ok {
		force = force || width > int(last.Data.Width)
	} else if !alone {
		switch d.Jamo(&last.Data) {
		case char.NotComposable:
			return true
		case char.Choseong:
			return false
		case char.NotJamo:
			if d.ShouldCombine(&last.Data) {
				force = true
			} else if !last.Data.HasJoiner() {
				return false
			}
		}
	}
	if int(last.Data.Size)+int(d.Size) > char.Size {
		return alone
	}

	w.flush(false)
	copy(last.Data.Bytes[last.Data.Size:], d.Bytes[:d.Size])
	last.Data.Size += d.Size

	if last.Data.Width == 1 && force {
		sx := s.SX()
		if sx < 2 || x == sx && s.Mode&ModeWrap == 0 {
			return true
		}
		last.Data.Width = 2
		if x == sx {
			// The character moves to the next line, and a space takes its
			// place.
			blank := last
			blank.Data = char.OneByte(' ')
			w.setCursor(x-1, y)
			w.write(&blank, 1)
		}
		w.setCursor(x-1, y)
		w.write(&last, 1)
		return true
	}

	w.damageImages(x-n, y, n, 1)
	v.SetCell(x-n, y, &last)
	if w.pane != nil && visibleColumns(w.host.Visible(x-n, y, n)) < n {
		return true
	}

	w.setCursor(x-n, y)
	cmd := w.command(OpCell, false, false)
	cmd.Cell = &last
	if w.shouldDrawLines(y, 1) {
		w.draw(cmd)
	}
	w.setCursor(x, y)
	return true
}
