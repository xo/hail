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

// This file translates the parts of grid.c of tmux that change the lines and
// the cells of a grid (D107).

// Package grid holds what a pane shows and its history.
//
// A [Grid] has a line for each row of the history and then of the screen. The
// row 0 is the oldest one, and the screen starts at the row HSize. The methods
// of Grid count rows from the start of the history, and the ones of [View]
// from the top of the screen.
//
// The grids of one server share a [Pool] (D102).
package grid

import (
	"slices"
	"time"

	"github.com/xo/hail/guests/tmux/internal/char"
	"github.com/xo/hail/guests/tmux/internal/colour"
)

// compactTime is how long one call of Compact works.
const compactTime = 5 * time.Millisecond

// Pool is what the grids of one server share. One goroutine uses it and its
// grids.
type Pool struct {
	// Chars holds the characters that do not fit in a cell.
	Chars *char.Table
	// Start is the time at which the server started, and Now the time of the
	// current event. While Now is zero, a line gets no time.
	Start, Now time.Time

	// queue holds the grids with new lines in the history to compact.
	queue []*Grid
}

// NewPool returns a pool for a server that started at this time.
func NewPool(chars *char.Table, start time.Time) *Pool {
	return &Pool{Chars: chars, Start: start}
}

// Grid is the history and the screen of a pane.
type Grid struct {
	// SX and SY are the columns and the rows of the screen.
	SX, SY int
	// History says that a line that scrolls off the screen goes into the
	// history.
	History bool

	// HScrolled is the number of lines that scrolled off the screen and can
	// come back when it grows. HSize is the number of lines of the history, and
	// HLimit the limit of it.
	HScrolled, HSize, HLimit int

	// ScrollAdded and ScrollCollected count the lines that the history got and
	// lost. The generations change when a copy of the grid must start again.
	ScrollAdded, ScrollCollected       uint32
	ScrollGeneration, ResizeGeneration uint32

	// Images holds the images of the grid, or nil.
	Images Images

	pool  *Pool
	lines []Line
	// uncompacted counts the newest lines of the history that wait for
	// Compact, and queued says that the grid is in the queue of the pool.
	uncompacted int
	queued      bool
}

// New returns an empty grid with a history of at most limit lines.
func (p *Pool) New(sx, sy, limit int) *Grid {
	return &Grid{SX: sx, SY: sy, History: limit != 0, HLimit: limit, pool: p, lines: make([]Line, sy)}
}

// Free removes the grid from its pool and frees its images. The memory needs
// no call.
func (g *Grid) Free() {
	if g.queued {
		g.pool.queue = slices.DeleteFunc(g.pool.queue, func(q *Grid) bool { return q == g })
		g.queued = false
	}
	g.FreeLines(0, g.Rows())
	if g.Images != nil {
		g.Images.Free()
		g.Images = nil
	}
	g.lines = nil
}

// Pool returns the pool of the grid.
func (g *Grid) Pool() *Pool {
	return g.pool
}

// Rows returns the number of rows of the history and the screen.
func (g *Grid) Rows() int {
	return g.HSize + g.SY
}

func (g *Grid) has(y int) bool {
	return y >= 0 && y < g.Rows()
}

// hasAll reports whether the grid has the n rows from y. A negative n is a
// number too, because C tmux only compares the first and the last row.
func (g *Grid) hasAll(y, n int) bool {
	return n != 0 && g.has(y) && g.has(y+n-1)
}

// NeedsCompact reports whether Compact has work.
func (p *Pool) NeedsCompact() bool {
	return len(p.queue) > 0
}

// Compact gives back memory of new lines in the history, for a short time. The
// rest waits for the next call.
func (p *Pool) Compact() {
	start := time.Now()
	expired := false
	for n := 0; len(p.queue) > 0 && !expired; {
		g := p.queue[0]
		// A line goes to the end of the history, so the ones that wait are the
		// newest.
		g.uncompacted = min(g.uncompacted, g.HSize)
		for g.uncompacted > 0 && !expired {
			g.lines[g.HSize-g.uncompacted].compact()
			g.uncompacted--
			n++
			expired = n%100 == 0 && time.Since(start) >= compactTime
		}
		if g.uncompacted == 0 {
			g.queued = false
			p.queue = slices.Delete(p.queue, 0, 1)
		}
	}
}

// CompactHistory says that the n newest lines of the history can be compacted.
func (g *Grid) CompactHistory(n int) {
	if n <= 0 {
		return
	}
	g.uncompacted = min(g.uncompacted+n, g.HSize)
	if !g.queued {
		g.queued = true
		g.pool.queue = append(g.pool.queue, g)
	}
}

// Line returns the line y, or nil when the grid does not have it. The pointer
// is good until the number of lines changes.
func (g *Grid) Line(y int) *Line {
	if y < 0 || y >= len(g.lines) {
		return nil
	}
	return &g.lines[y]
}

// LineTime returns the time at which the line went into the history, or the
// zero time.
func (g *Grid) LineTime(l *Line) time.Time {
	if l.time == 0 {
		return time.Time{}
	}
	return time.Unix(g.pool.Start.Unix()+int64(l.time)-1, 0)
}

func (g *Grid) setTime(l *Line) {
	l.time = 0
	if !g.pool.Now.IsZero() {
		l.time = uint32(g.pool.Now.Unix() - g.pool.Start.Unix() + 1)
	}
}

// ResizeLines sets the number of lines without a change to HSize or SY, for the
// caller that then changes these. A new line is empty.
func (g *Grid) ResizeLines(n int) {
	if n <= len(g.lines) {
		clear(g.lines[n:])
		g.lines = g.lines[:n]
		return
	}
	g.lines = append(g.lines, make([]Line, n-len(g.lines))...)
}

// FreeLines empties n lines from y.
func (g *Grid) FreeLines(y, n int) {
	for ; n > 0; n-- {
		l := &g.lines[y]
		if l.Images != nil && g.Images != nil {
			g.Images.FreeLine(l)
		}
		*l = Line{}
		y++
	}
}

// Same reports whether the two grids have the same size and the same first SY
// lines.
func (g *Grid) Same(o *Grid) bool {
	if g.SX != o.SX || g.SY != o.SY {
		return false
	}
	for y := range g.SY {
		if g.lines[y].Size() != o.lines[y].Size() {
			return false
		}
		for x := range g.lines[y].Size() {
			a, b := g.Cell(x, y), o.Cell(x, y)
			if !a.Equal(&b) {
				return false
			}
		}
	}
	return true
}

// TrimHistory removes the n oldest lines and puts as many empty ones at the
// end. It does not change HSize.
func (g *Grid) TrimHistory(n int) {
	g.FreeLines(0, n)
	rows := g.Rows()
	copy(g.lines, g.lines[n:rows])
	clear(g.lines[rows-n : rows])
}

// CollectHistory makes room in a full history. It removes the oldest tenth, or
// with all only the lines over the limit.
func (g *Grid) CollectHistory(all bool) {
	if g.HSize == 0 || g.HSize < g.HLimit {
		return
	}
	n := g.HLimit / 10
	if all {
		n = g.HSize - g.HLimit
	}
	n = min(max(n, 1), g.HSize)
	g.TrimHistory(n)
	g.HSize -= n
	g.ScrollCollected += uint32(n)
	g.HScrolled = min(g.HScrolled, g.HSize)
}

// RemoveHistory removes n lines from the end of the grid, and the screen moves
// up into the history.
func (g *Grid) RemoveHistory(n int) {
	if n > g.HSize {
		return
	}
	g.FreeLines(g.Rows()-n, n)
	g.HSize -= n
	g.HScrolled = max(g.HScrolled-n, 0)
}

// added counts a new line in the history.
func (g *Grid) added() {
	g.HScrolled++
	g.HSize++
	g.ScrollAdded++
	g.CompactHistory(1)
}

// ScrollHistory moves the top line of the screen into the history. The new line
// at the bottom has the background bg.
func (g *Grid) ScrollHistory(bg colour.Colour) {
	rows := g.Rows()
	g.ResizeLines(rows + 1)
	g.EmptyLine(rows, bg)
	g.setTime(&g.lines[g.HSize])
	g.added()
}

// ScrollHistoryRegion moves the line upper into the history, and the lines after
// it up to lower move up by one. Both count from the start of the history.
func (g *Grid) ScrollHistoryRegion(upper, lower int, bg colour.Colour) {
	rows := g.Rows()
	g.ResizeLines(rows + 1)
	// The screen moves down for the new line of the history.
	copy(g.lines[g.HSize+1:], g.lines[g.HSize:rows])
	upper++
	lower++
	g.lines[g.HSize] = g.lines[upper]
	g.setTime(&g.lines[g.HSize])
	copy(g.lines[upper:lower], g.lines[upper+1:lower+1])
	g.EmptyLine(lower, bg)
	g.added()
}

// ClearHistory removes the history.
func (g *Grid) ClearHistory() {
	g.TrimHistory(g.HSize)
	g.HScrolled, g.HSize = 0, 0
	g.ScrollGeneration++
	// A copy gives the memory of the history back.
	g.lines = exact(g.lines[:g.SY])
}

// clampCells limits n cells from x to the longest line.
func clampCells(x, n int) int {
	if x < 0 {
		return 0
	}
	return max(min(n, maxCells-x), 0)
}

// allocate makes the line y hold size cells or more. A line has a quarter, half
// or all of the columns of the screen, or more.
func (g *Grid) allocate(y, size int) {
	switch {
	case size < g.SX/4:
		size = g.SX / 4
	case size < g.SX/2:
		size = g.SX / 2
	default:
		size = max(size, g.SX)
	}
	g.lines[y].grow(min(size, maxCells))
}

// expand makes the line y hold size cells or more. The new cells have the
// background bg.
func (g *Grid) expand(y, size int, bg colour.Colour) {
	l := &g.lines[y]
	if old := len(l.cells); size > old {
		g.allocate(y, size)
		l.clear(old, len(l.cells)-old, bg, false)
	}
}

// EmptyLine makes the line y a new one with the background bg. It does not free
// the images of the old one, which the caller moved away.
func (g *Grid) EmptyLine(y int, bg colour.Colour) {
	g.lines[y] = Line{}
	if !bg.IsDefault() {
		g.expand(y, g.SX, bg)
	}
}

// Cell returns the cell at x and y. It is the default one where the grid has
// none.
func (g *Grid) Cell(x, y int) Cell {
	if !g.has(y) || x < 0 || x >= len(g.lines[y].cells) {
		return DefaultCell()
	}
	return g.lines[y].cell(g.pool.Chars, x)
}

// SetCell stores c at x and y.
func (g *Grid) SetCell(x, y int, c *Cell) {
	if x < 0 || x >= maxCells || !g.has(y) {
		return
	}
	g.expand(y, x+1, colour.Default)
	l := &g.lines[y]
	l.used = max(l.used, uint16(x+1))
	l.set(g.pool.Chars, x, c)
}

// SetPadding stores a column of a wide character after its first one.
func (g *Grid) SetPadding(x, y int, bg colour.Colour) {
	c := paddingCell()
	c.BG = bg
	g.SetCell(x, y, &c)
}

// SetCells stores each byte of s as a cell with the style of c. With check, it
// does not write the cells at both ends that are the same already. It returns
// the place and the number of the cells that it wrote, and whether it wrote
// any.
func (g *Grid) SetCells(x, y int, c *Cell, s []byte, check bool) (wx, wn int, written bool) {
	if !g.has(y) {
		return x, len(s), true
	}
	end := clampCells(x, len(s))
	if end == 0 {
		return x, 0, false
	}
	wx, wn = x, end
	l := &g.lines[y]
	var style *entry
	if !needsLong(c) {
		e := toEntry(c, 0)
		style = &e
	}

	i := 0
	if check && x+end <= l.Used() && l.Flags&LineWrapped == 0 &&
		(y <= g.HSize || g.lines[y-1].Flags&LineWrapped == 0) {
		long := toPacked(c, 0)
		for i < end && l.matches(x+i, style, &long, s[i]) {
			i++
		}
		if i == end {
			return x, end, false
		}
		for end > i+1 && l.matches(x+end-1, style, &long, s[end-1]) {
			end--
		}
		wx, wn = x+i, end-i
	}

	g.expand(y, x+end, colour.Default)
	l.used = max(l.used, uint16(x+end))
	for ; i < end; i++ {
		if style == nil || l.cells[x+i].extended() {
			l.setLong(x+i, c, char.One(s[i]))
		} else {
			l.cells[x+i] = style.withByte(s[i])
		}
	}
	return wx, wn, true
}

// Clear erases an area with the background bg.
func (g *Grid) Clear(x, y, sx, sy int, bg colour.Colour) {
	if sx <= 0 || sy == 0 {
		return
	}
	if x == 0 && sx == g.SX {
		g.ClearLines(y, sy, bg)
		return
	}
	sx = clampCells(x, sx)
	if sx == 0 || sy < 0 || !g.hasAll(y, sy) {
		return
	}
	g.overwriteImages(x, y, sx, sy)

	for ; sy > 0; sy-- {
		l := &g.lines[y]
		if x+sx >= g.SX {
			l.Flags &^= LineWrapped
		}
		n := sx
		if bg.IsDefault() {
			// The cells after the end of the line have this background.
			n = min(n, min(g.SX, len(l.cells))-x)
		}
		if n > 0 {
			g.expand(y, x+n, colour.Default)
			l.clear(x, n, bg, true)
		}
		y++
	}
}

// ClearLines erases n lines from y, and the line before them is then not wrapped.
// The view gives a negative n when a region has more lines than it inserts or
// deletes. C tmux then erases nothing, but removes the mark of the line before.
func (g *Grid) ClearLines(y, n int, bg colour.Colour) {
	if !g.hasAll(y, n) {
		return
	}
	for i := y; i < y+n; i++ {
		g.overwriteImages(0, i, g.SX, 1)
		images := g.lines[i].Images
		g.EmptyLine(i, bg)
		g.lines[i].Images = images
	}
	g.unwrap(y - 1)
}

// unwrap removes the mark of a wrapped line from the line y.
func (g *Grid) unwrap(y int) {
	if y >= 0 {
		g.lines[y].Flags &^= LineWrapped
	}
}

// MoveLines moves n lines from y to dy. The lines that they leave are empty,
// with the background bg.
func (g *Grid) MoveLines(dy, y, n int, bg colour.Colour) {
	if n <= 0 || y == dy || !g.hasAll(y, n) || !g.hasAll(dy, n) {
		return
	}
	// The lines over which the move goes, and the ones that it leaves.
	var over, left int
	size := min(max(y-dy, dy-y), n)
	if dy < y {
		over, left = dy, y+n-size
	} else {
		over, left = dy+n-size, y
	}
	g.FreeLines(over, size)
	g.unwrap(dy - 1)
	copy(g.lines[dy:dy+n], g.lines[y:y+n])
	for i := range size {
		g.EmptyLine(left+i, bg)
	}
	if y < dy || y >= dy+n {
		g.unwrap(y - 1)
	}
}

// MoveCells moves n cells of the line y from x to dx. The cells that they leave
// are erased with the background bg.
func (g *Grid) MoveCells(dx, x, y, n int, bg colour.Colour) {
	n = clampCells(max(x, dx), n)
	if n == 0 || x == dx || !g.has(y) {
		return
	}
	g.expand(y, x+n, colour.Default)
	g.expand(y, dx+n, colour.Default)
	if g.Images != nil {
		g.Images.MoveCells(dx, x, y, n)
	}
	l := &g.lines[y]
	if len(l.long) > 0 {
		l.Flags |= LineNeedsCompact
	}
	copy(l.cells[dx:dx+n], l.cells[x:x+n])
	l.used = max(l.used, uint16(dx+n))

	end := x + n
	if dx > x {
		end = min(end, dx)
	} else {
		x = max(x, dx+n)
	}
	l.clear(x, end-x, bg, false)
}

// DuplicateLines copies n lines from the line sy of src to the line dy. The two
// grids are of one pool.
func (g *Grid) DuplicateLines(dy int, src *Grid, sy, n int) {
	n = min(n, g.Rows()-dy, src.Rows()-sy)
	if n <= 0 {
		return
	}
	g.FreeLines(dy, n)
	for i := range n {
		g.lines[dy+i] = src.lines[sy+i].duplicate()
	}
	if src.Images != nil {
		src.Images.DuplicateLines(g, dy, sy, n)
	}
}

// LineLength returns the number of columns of the line y up to the last one
// that is not a space.
func (g *Grid) LineLength(y int) int {
	x := min(g.Line(y).Size(), g.SX)
	for ; x > 0; x-- {
		c := g.Cell(x-1, y)
		if c.Flags&FlagPadding != 0 || !c.Data.Is(" ") {
			break
		}
	}
	return x
}

// LineLimit returns the first column of the last character in the line y.
func (g *Grid) LineLimit(y int) int {
	x := max(g.LineLength(y)-1, 0)
	for x > 0 && g.isPadding(x, y) {
		x--
	}
	return x
}

func (g *Grid) isPadding(x, y int) bool {
	c := g.Cell(x, y)
	return c.Flags&FlagPadding != 0
}

// InSet returns 0 when the character at x and y is not in the set. For a tab
// and white space it returns the number of columns up to the end of it, and for
// another character 1.
func (g *Grid) InSet(x, y int, set string) int {
	var tab, space bool
	for i := range len(set) {
		tab = tab || set[i] == '\t'
		space = space || set[i] == ' '
	}
	c := g.Cell(x, y)
	if c.Flags&FlagPadding != 0 {
		if !tab && !space {
			return 0
		}
		first := x - 1
		c = g.Cell(first, y)
		for first > 0 && c.Flags&FlagPadding != 0 {
			first--
			c = g.Cell(first, y)
		}
		if c.Flags&FlagTab != 0 || space && c.Data.HasSpace() {
			return int(c.Data.Width) - (x - first)
		}
		return 0
	}
	switch {
	case (tab || space) && c.Flags&FlagTab != 0:
		return int(c.Data.Width)
	case space && c.Data.HasSpace():
		return max(int(c.Data.Width), 1)
	case c.Data.Has(set):
		return 1
	}
	return 0
}
