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

// This file translates screen-write.c of tmux (D107): the texts and the copies of
// other screens.

package screen

import (
	"math"
	"strings"

	"github.com/xo/hail/guests/tmux/internal/char"
	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/grid"
)

// PutByte writes the character b in the style of c.
func (w *Writer) PutByte(c *grid.Cell, b byte) {
	cell := *c
	cell.Data = char.OneByte(b)
	w.Cell(&cell)
}

// nextCharacter reads a character of two or more bytes from the start of s, and
// the ones that join it. It returns the rest of s. ok is false when the bytes
// are not a character, and end when s ends inside one.
func nextCharacter(t *char.Table, d *char.Data, s string) (rest string, ok, end bool) {
	if len(s) < int(d.Size) {
		return "", false, true
	}
	i, state := 1, char.More
	for ; i < len(s) && state == char.More; i++ {
		state = t.Append(d, s[i])
	}
	if state != char.Done {
		return s[i:], false, false
	}
	return t.JoinCluster(d, s[i:]), true, false
}

// untilNUL returns the part of s that is a string in C.
func untilNUL(s string) string {
	s, _, _ = strings.Cut(s, "\x00")
	return s
}

// TextWidth returns the number of columns that Puts writes for s
// (screen_write_strlen).
func (sh *Shared) TextWidth(s string) int {
	n := 0
	for s = untilNUL(s); s != ""; {
		b := s[0]
		var d char.Data
		if b > 0x7f && d.Open(b) == char.More {
			rest, ok, end := nextCharacter(sh.Pool.Chars, &d, s)
			if end {
				break
			}
			if ok {
				n += int(d.Width)
			}
			s = rest
			continue
		}
		if b == '\t' || b > 0x1f && b < 0x7f {
			n++
		}
		s = s[1:]
	}
	return n
}

// Puts writes a text at the cursor in the style of c. The byte 1 starts and
// ends the alternative character set.
func (w *Writer) Puts(c *grid.Cell, s string) { w.PutsLimit(0, c, s) }

// PutsLimit is [Writer.Puts] for at most limit columns. A limit of 0 or less is
// none.
func (w *Writer) PutsLimit(limit int, c *grid.Cell, s string) {
	cell := *c
	size := 0
	for s = untilNUL(s); s != ""; {
		b := s[0]
		if b > 0x7f && cell.Data.Open(b) == char.More {
			rest, ok, end := nextCharacter(w.s.Grid.Pool().Chars, &cell.Data, s)
			if end {
				return
			}
			s = rest
			if !ok {
				continue
			}
			if limit > 0 && size+int(cell.Data.Width) > limit {
				for ; size < limit; size++ {
					w.PutByte(&cell, ' ')
				}
				return
			}
			size += int(cell.Data.Width)
			w.Cell(&cell)
			continue
		}
		if limit > 0 && size+1 > limit {
			return
		}
		switch {
		case b == 1:
			cell.Attr ^= grid.AttrCharset
		case b == '\n':
			w.Linefeed(false, colour.Default)
			w.CarriageReturn()
		case b == '\t' || b > 0x1f && b < 0x7f:
			size++
			w.PutByte(&cell, b)
		}
		s = s[1:]
	}
}

// Text writes a text into an area that starts at the column x and the row of
// the cursor, and wraps it at spaces. With more, another text follows on the
// same line. It reports false when the text does not fit, or when the area is
// full.
func (w *Writer) Text(x, width, lines int, more bool, c *grid.Cell, s string) bool {
	screen := w.s
	cell := *c
	text := screen.Grid.Pool().Chars.Split(untilNUL(s))
	first := screen.Y
	is := func(i int, b byte) bool { return text[i].Size == 1 && text[i].Bytes[0] == b }

	left := x + width - screen.X
	if left < 0 {
		// The number is unsigned in C tmux, so there is no limit.
		left = math.MaxInt
	}
	at := 0
	for {
		end, used := at, 0
		for end < len(text) && !is(end, '\n') && used+int(text[end].Width) <= left {
			used += int(text[end].Width)
			end++
		}
		next := end
		switch {
		case end == len(text):
		case is(end, '\n') || is(end, ' '):
			next = end + 1
		default:
			for i := end; i > at; i-- {
				if is(i, ' ') {
					next, end = i+1, i
					break
				}
			}
		}
		for i := at; i < end; i++ {
			cell.Data = text[i]
			w.Cell(&cell)
		}

		// C tmux does not end when a character is wider than the area and the
		// area is longer than the screen.
		stuck := next == at && screen.Y == screen.SY()-1
		at = next
		if screen.Y == first+lines-1 || at == len(text) || stuck {
			break
		}
		w.MoveCursor(x, screen.Y+1, false)
		left = width
	}

	full := screen.X == x+width
	if screen.Y == first+lines-1 && (!more || full) || at < len(text) {
		return false
	}
	if !more || full {
		w.MoveCursor(x, screen.Y+1, false)
	}
	return true
}

// Copy writes an area of another screen at the cursor, without its selection.
// The row y counts from the start of the history of src. The area must fit. The
// cursor stays.
func (w *Writer) Copy(src *Screen, x, y, nx, ny int) {
	s, g := w.s, src.Grid
	if nx <= 0 || ny <= 0 {
		return
	}
	startX, startY := s.X, s.Y
	for row := max(y, 0); row < y+ny && row < g.Rows(); row++ {
		s.X = startX
		cmd := w.command(OpCell, false, false)
		var spans []Span
		if w.pane != nil {
			spans = w.host.Visible(s.X, s.Y, nx)
		}
		from := g.Line(row)
		for column := x; column < x+nx; column++ {
			// C tmux takes the line of the grid that has the number of the
			// row, which can be one of the history.
			if to := s.Grid.Line(s.Y); column >= from.Size() && (to == nil || s.X >= to.Size()) {
				break
			}
			c := g.Cell(column, row)
			if column+int(c.Data.Width) > x+nx {
				break
			}
			if w.Input {
				w.damageImages(s.X, s.Y, 1, 1)
			}
			s.Grid.View().SetCell(s.X, s.Y, &c)
			if w.pane != nil {
				w.drawCopied(cmd, spans, &c)
			}
			s.X++
		}
		s.Y++
	}
	s.X, s.Y = startX, startY
}

// drawCopied sends a cell at the cursor. Of a wide character or a tab that is
// not visible in full, the columns that show are spaces.
func (w *Writer) drawCopied(cmd *Command, spans []Span, c *grid.Cell) {
	if c.Flags&grid.FlagPadding != 0 {
		return
	}
	visible := func(x int) bool {
		for _, r := range spans {
			if x >= r.X && x < r.X+r.N {
				return true
			}
		}
		return false
	}
	x, width, n := w.s.X, max(int(c.Data.Width), 1), 0
	for i := range width {
		if visible(x + i) {
			n++
		}
	}
	cmd.Cell = c
	if n == width {
		cmd.X = x
		w.host.Draw(cmd)
		return
	}
	c.Data = char.OneByte(' ')
	c.Flags &^= grid.FlagTab
	for i := range width {
		if visible(x + i) {
			cmd.X = x + i
			w.host.Draw(cmd)
		}
	}
}

// previewStart returns the first column or row of a preview of n ones around
// the cursor.
func previewStart(cursor, n, size int) int {
	start := cursor - n/3
	if cursor < n/3 {
		start = 0
	}
	if start+n > size {
		start = max(size-n, 0)
	}
	return start
}

// Preview writes a part of another screen at the cursor. It is the part around
// the cursor of src when that shows, and else the top left. The area must fit
// and be empty.
func (w *Writer) Preview(src *Screen, nx, ny int) {
	x, y := w.s.X, w.s.Y
	px, py := 0, 0
	if src.Mode&ModeCursor != 0 {
		px, py = previewStart(src.X, nx, src.SX()), previewStart(src.Y, ny, src.SY())
	}
	w.Copy(src, px, src.Grid.HSize+py, nx, ny)
	if src.Mode&ModeCursor != 0 {
		c := src.Grid.View().Cell(src.X, src.Y)
		c.Attr |= grid.AttrReverse
		w.setCursor(x+src.X-px, y+src.Y-py)
		w.Cell(&c)
	}
}
