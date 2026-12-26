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

// This file translates the parts of grid.c of tmux that fit the lines to a new
// width (D107).

package grid

import (
	"math"

	"github.com/xo/hail/guests/tmux/internal/colour"
)

// addLines adds n empty lines at the end and returns the place of the first
// one.
func (g *Grid) addLines(n int) int {
	at := g.SY
	g.ResizeLines(at + n)
	g.SY += n
	return at
}

// take moves the line l to the end of g and returns its place.
func (g *Grid) take(l *Line) int {
	at := g.addLines(1)
	g.lines[at] = *l
	*l = Line{Flags: LineDead}
	return at
}

// takeMarks moves the marks of OSC 133 in the first count columns of from to l,
// where these columns start at col. With last, it moves all of them. The marks
// that stay move to the left.
func (l *Line) takeMarks(from *Line, col, count int, last bool) {
	if from.Flags&LineOSC133 == 0 {
		return
	}
	src, dst := &from.OSC133, &l.OSC133
	for _, m := range [...]struct {
		flags    LineFlags
		src, dst *uint16
	}{
		{LineStartPrompt | LineSecondPrompt, &src.PromptCol, &dst.PromptCol},
		{LineStartCommand, &src.CommandCol, &dst.CommandCol},
		{LineStartOutput, &src.OutputStartCol, &dst.OutputStartCol},
		{LineEndOutput, &src.OutputEndCol, &dst.OutputEndCol},
	} {
		flag := from.Flags & m.flags
		if flag == 0 {
			continue
		}
		if !last && int(*m.src) >= count {
			*m.src -= uint16(count)
			continue
		}
		*m.dst = uint16(col) + *m.src
		*m.src = 0
		l.Flags |= flag
		from.Flags &^= flag
		if flag == LineEndOutput {
			l.Flags = l.Flags&^LineEndOutputStatus | from.Flags&LineEndOutputStatus
			from.Flags &^= LineEndOutputStatus
			dst.ExitStatus, src.ExitStatus = src.ExitStatus, 0
		}
	}
}

// cellWidth returns the columns of the cell at x, which the line holds.
func (l *Line) cellWidth(x int) int {
	p, extended, _ := l.Peek(x)
	switch {
	case p.Flags&FlagTab != 0 && extended:
		return int(uint8(p.Char))
	case p.Flags&FlagPadding != 0 && !extended:
		return 0
	}
	return p.Char.Width()
}

// join puts as much as fits of the lines after y at the end of a line of target.
// That line is the last one with already, and else the line y. It has this
// width.
func (g *Grid) join(target *Grid, sx, y, width int, already bool) {
	to := target.SY - 1
	if !already {
		to = target.take(&g.lines[y])
	}
	l := &target.lines[to]
	at := l.Used()

	chars := g.pool.Chars
	var from *Line
	want, lines := 0, 0
	for wrapped := true; y+1+lines < g.Rows(); {
		next := &g.lines[y+1+lines]
		if next.hasImages() {
			break
		}
		wrapped = wrapped && next.Flags&LineWrapped != 0

		// An empty line goes away, with its marks.
		if next.used == 0 {
			if !wrapped && next.Flags&LineOSC133 == 0 {
				break
			}
			from, want = next, 0
			l.takeMarks(from, at, 0, true)
			lines++
			if !wrapped {
				break
			}
			continue
		}

		// When the first character does not fit, from stays the line before.
		if width+next.cellWidth(0) > sx {
			break
		}
		from = next
		for want = 0; want < from.Used(); want++ {
			w := from.cellWidth(want)
			if width+w > sx {
				break
			}
			width += w
			c := from.cell(chars, want)
			target.SetCell(at, to, &c)
			at++
		}
		l.takeMarks(from, at-want, want, want == from.Used())
		lines++

		if !wrapped || want != from.Used() || width == sx {
			break
		}
	}
	if lines == 0 || from == nil {
		return
	}

	if left := from.Used() - want; left != 0 {
		// The rest of the last line stays.
		g.MoveCells(0, want, y+lines, left, colour.Default)
		from.cells = from.cells[:left]
		from.used = uint16(left)
		lines--
	} else if from.Flags&LineWrapped == 0 {
		l.Flags &^= LineWrapped
	}

	for i := y + 1; i < y+1+lines; i++ {
		g.FreeLines(i, 1)
		g.lines[i].Flags = LineDead
	}

	if g.HScrolled > to+lines {
		g.HScrolled -= lines
	} else if g.HScrolled > to {
		g.HScrolled = to
	}
}

// split puts the line y into two or more lines of target. The first one gets at
// cells.
func (g *Grid) split(target *Grid, sx, y, at int) {
	l := &g.lines[y]
	used, flags := l.Used(), l.Flags

	lines := 2
	if flags&LineExtended == 0 {
		lines = 1 + (used-1)/sx
	} else {
		width := 0
		for i := at; i < used; i++ {
			w := l.cellWidth(i)
			if width+w > sx {
				lines++
				width = 0
			}
			width += w
		}
	}
	to := target.addLines(lines)

	first := &target.lines[to]
	*first = *l
	first.cells = first.cells[:at]
	first.used = uint16(at)
	if len(first.long) != 0 {
		first.Flags |= LineNeedsCompact
	}
	first.Flags = first.Flags&^LineOSC133 | LineWrapped
	first.OSC133 = OSC133{}
	first.takeMarks(l, 0, at, false)

	to++
	width, x := 0, 0
	for i := at; i < used; i++ {
		w := l.cellWidth(i)
		if width+w > sx {
			target.lines[to].Flags |= LineWrapped
			target.lines[to].takeMarks(l, 0, x, false)
			to++
			width, x = 0, 0
		}
		width += w
		c := l.cell(g.pool.Chars, i)
		target.SetCell(x, to, &c)
		x++
	}
	target.lines[to].Flags |= flags & LineWrapped
	target.lines[to].takeMarks(l, 0, x, true)
	*l = Line{Flags: LineDead}

	if y <= g.HScrolled {
		g.HScrolled += lines - 1
	}

	// The last line can have room for the text of the next one.
	if width < sx && flags&LineWrapped != 0 {
		g.join(target, sx, y, width, true)
	}
}

// Reflow fits the lines to sx columns: it splits a line that is too long, and
// joins the parts of a wrapped line. The caller sets SX.
func (g *Grid) Reflow(sx int) {
	// The target only holds the lines.
	target := g.pool.New(g.SX, 0, 0)

	for y := range g.Rows() {
		l := &g.lines[y]
		if l.Flags&LineDead != 0 {
			continue
		}
		if l.hasImages() {
			target.take(l)
			continue
		}

		// width is the width of the line, and at the cell at which sx columns
		// are full.
		at, width := 0, 0
		if l.Flags&LineExtended == 0 {
			width = l.Used()
			at = min(width, sx)
		} else {
			for i := range l.Used() {
				w := l.cellWidth(i)
				if at == 0 && width+w > sx {
					at = i
				}
				width += w
			}
		}

		switch {
		case width > sx:
			g.split(target, sx, y, at)
		case width < sx && l.Flags&LineWrapped != 0:
			g.join(target, sx, y, width, false)
		default:
			target.take(l)
		}
	}

	if target.SY < g.SY {
		target.addLines(g.SY - target.SY)
	}
	g.HSize = target.SY - g.SY
	g.HScrolled = min(g.HScrolled, g.HSize)
	g.lines = target.lines
	g.uncompacted = 0
	g.CompactHistory(g.HSize)
	g.ScrollGeneration++
}

// WrapEnd is the column of a place after the text of its line.
const WrapEnd = math.MaxInt

// WrapPosition returns the place of x and y when each wrapped line counts as one
// with the lines after it. Reflow does not change that place. The column is
// WrapEnd after the end of the text.
func (g *Grid) WrapPosition(x, y int) (wx, wy int) {
	for i := range y {
		if g.lines[i].Flags&LineWrapped != 0 {
			wx += g.lines[i].Used()
		} else {
			wx = 0
			wy++
		}
	}
	if x >= g.lines[y].Used() {
		return WrapEnd, wy
	}
	return wx + x, wy
}

// UnwrapPosition returns the place that WrapPosition gave as wx and wy.
func (g *Grid) UnwrapPosition(wx, wy int) (x, y int) {
	last := g.Rows() - 1
	for at := 0; y < last && at != wy; y++ {
		if g.lines[y].Flags&LineWrapped == 0 {
			at++
		}
	}
	// C tmux does not stop at the last line when wx is a number, and reads past
	// the end when that line is wrapped.
	for y < last && g.lines[y].Flags&LineWrapped != 0 && (wx == WrapEnd || wx >= g.lines[y].Used()) {
		if wx != WrapEnd {
			wx -= g.lines[y].Used()
		}
		y++
	}
	if wx == WrapEnd {
		wx = g.lines[y].Used()
	}
	return wx, y
}
