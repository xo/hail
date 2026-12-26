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

// This file translates struct grid_line of tmux.h and the functions of grid.c
// of tmux that store and load the cells of a line (D107).

package grid

import (
	"github.com/xo/hail/guests/tmux/internal/char"
	"github.com/xo/hail/guests/tmux/internal/colour"
)

// maxCells is the limit of the columns of a line.
const maxCells = 1<<16 - 1

// entry is a cell in its compact form. value holds the attributes, the two
// colours and the character, each in a byte from the lowest one. With
// FlagExtended, value is the place of the long form in Line.long.
type entry struct {
	value uint32
	flags uint8
}

func compact(attr Attr, fg, bg colour.Colour, ch byte) uint32 {
	return uint32(uint8(attr)) | uint32(uint8(fg))<<8 | uint32(uint8(bg))<<16 | uint32(ch)<<24
}

func (e entry) extended() bool {
	return CellFlags(e.flags)&FlagExtended != 0
}

// withByte returns e with another character.
func (e entry) withByte(ch byte) entry {
	e.value = e.value&0xffffff | uint32(ch)<<24
	return e
}

// clearedEntry is a cell that was erased with the default background.
func clearedEntry() entry {
	return entry{value: compact(0, colour.Default, colour.Default, ' '), flags: uint8(FlagCleared)}
}

// Packed is a cell in its long form, in which the character takes 32 bits. The
// character of a tab is only the width.
type Packed struct {
	Char       char.Char
	Attr       Attr
	Flags      CellFlags
	FG, BG, US colour.Colour
	Link       uint32
}

// Line is one line of a grid. It holds only the cells up to the last one that
// needs a place.
type Line struct {
	// OSC133 holds the marks that Flags names.
	OSC133 OSC133
	Flags  LineFlags
	// Images holds the images of the line, or nil.
	Images LineImages

	// used is one more than the last column that was written.
	used  uint16
	time  uint32
	cells []entry
	// long has the capacity of the array in C, because the format
	// history_bytes shows it.
	long []Packed
}

// Used returns the number of columns up to the last one that was written.
func (l *Line) Used() int {
	return int(l.used)
}

// Size returns the number of columns that the line holds.
func (l *Line) Size() int {
	return len(l.cells)
}

// LongAlloc returns the number of long cells for which C tmux has memory.
func (l *Line) LongAlloc() int {
	return cap(l.long)
}

// Peek returns the cell at x without the bytes of its character. This is much
// faster than [Grid.Cell]. extended says whether the grid keeps the cell in its
// long form. ok is false when the line does not hold x.
func (l *Line) Peek(x int) (p Packed, extended, ok bool) {
	if x < 0 || x >= len(l.cells) {
		return Packed{}, false, false
	}
	e := l.cells[x]
	if e.extended() {
		if int(e.value) >= len(l.long) {
			return Packed{Char: char.One(' '), FG: colour.Default, BG: colour.Default, US: colour.Default}, false, true
		}
		return l.long[e.value], true, true
	}
	p = Packed{
		Char:  char.One(byte(e.value >> 24)),
		Attr:  Attr(e.value & 0xff),
		Flags: CellFlags(e.flags) &^ (FlagFG256 | FlagBG256),
		FG:    colour.Colour(e.value >> 8 & 0xff),
		BG:    colour.Colour(e.value >> 16 & 0xff),
		US:    colour.Default,
	}
	if CellFlags(e.flags)&FlagFG256 != 0 {
		p.FG |= colour.Flag256
	}
	if CellFlags(e.flags)&FlagBG256 != 0 {
		p.BG |= colour.Flag256
	}
	return p, false, true
}

// EntryFlags returns the flags in the short form of the cell at x, which the line
// holds. For a cell with a long form, they are from the time that it got one, as
// in C, and say what the cell was then.
func (l *Line) EntryFlags(x int) CellFlags { return CellFlags(l.cells[x].flags) }

// cell returns the cell at x, which the line holds.
func (l *Line) cell(t *char.Table, x int) Cell {
	p, extended, _ := l.Peek(x)
	c := Cell{Attr: p.Attr, Flags: p.Flags, FG: p.FG, BG: p.BG, US: p.US, Link: p.Link}
	switch {
	case extended && p.Flags&FlagTab != 0:
		c.SetTab(int(p.Char))
	case !extended && p.Flags&FlagPadding != 0:
		c.Data = paddingData()
	default:
		c.Data = t.Unpack(p.Char)
	}
	return c
}

// needsLong reports whether c does not fit in the compact form.
func needsLong(c *Cell) bool {
	const both = colour.FlagRGB | colour.FlagTheme
	return c.Attr > 0xff || c.Flags > 0xff || c.Data.Size > 1 || c.Data.Width > 1 || (c.FG|c.BG)&both != 0 ||
		c.US != colour.Default || c.Link != 0 || c.Flags&FlagTab != 0
}

// toEntry returns c in the compact form, with the character ch.
func toEntry(c *Cell, ch byte) entry {
	flags := c.Flags &^ FlagCleared
	if c.FG&colour.Flag256 != 0 {
		flags |= FlagFG256
	}
	if c.BG&colour.Flag256 != 0 {
		flags |= FlagBG256
	}
	return entry{value: compact(c.Attr, c.FG, c.BG, ch), flags: uint8(flags)}
}

// toPacked returns c in the long form, with the character ch.
func toPacked(c *Cell, ch char.Char) Packed {
	return Packed{Char: ch, Attr: c.Attr, Flags: c.Flags &^ FlagCleared, FG: c.FG, BG: c.BG, US: c.US, Link: c.Link}
}

// reserve adds n long cells and returns the place of the first one.
func (l *Line) reserve(n int) int {
	at := len(l.long)
	if size := at + n; size > cap(l.long) {
		grown := cap(l.long)
		if grown == 0 {
			grown = 8
		}
		for grown < size {
			grown *= 2
		}
		long := make([]Packed, at, grown)
		copy(long, l.long)
		l.long = long
	}
	l.long = l.long[:at+n]
	return at
}

// addLong gives the cell at x a place for its long form.
func (l *Line) addLong(x int, flags CellFlags) {
	l.cells[x] = entry{value: uint32(l.reserve(1)), flags: uint8(flags | FlagExtended)}
}

// setLong stores c at x in the long form, with the character ch.
func (l *Line) setLong(x int, c *Cell, ch char.Char) {
	if !l.cells[x].extended() {
		l.addLong(x, c.Flags&^FlagCleared)
	}
	l.Flags |= LineExtended
	if c.Link != 0 {
		l.Flags |= LineHyperlink
	}
	l.long[l.cells[x].value] = toPacked(c, ch)
}

// set stores c at x. A cell that has a long form keeps it.
func (l *Line) set(t *char.Table, x int, c *Cell) {
	if !l.cells[x].extended() && !needsLong(c) {
		l.cells[x] = toEntry(c, c.Data.Bytes[0])
		return
	}
	ch := char.Char(c.Data.Width)
	if c.Flags&FlagTab == 0 {
		// A full table gives a space, as in C.
		ch, _ = t.Pack(&c.Data)
	}
	l.setLong(x, c, ch)
}

// clear erases n cells from x with the background bg. With keep, a cell that
// has a long form keeps it.
func (l *Line) clear(x, n int, bg colour.Colour, keep bool) {
	keep = keep && len(l.long) > 0
	cells := l.cells[x : x+n]
	needsLong := bg&(colour.FlagRGB|colour.FlagTheme) != 0

	blank := entry{value: compact(0, colour.Default, bg, ' '), flags: uint8(FlagCleared)}
	if bg&colour.Flag256 != 0 {
		blank.flags |= uint8(FlagBG256)
	}
	if !needsLong && !keep {
		for i := range cells {
			cells[i] = blank
		}
		return
	}

	long := Packed{Char: char.One(' '), FG: colour.Default, BG: bg, US: colour.Default}
	if !keep {
		at := l.reserve(n)
		l.Flags |= LineExtended
		for i := range cells {
			cells[i] = entry{value: uint32(at + i), flags: uint8(FlagCleared | FlagExtended)}
			l.long[at+i] = long
		}
		return
	}
	for i := range cells {
		switch {
		case cells[i].extended() && int(cells[i].value) < len(l.long):
			cells[i].flags = uint8(FlagCleared | FlagExtended)
		case needsLong:
			l.addLong(x+i, FlagCleared)
		default:
			cells[i] = blank
			continue
		}
		l.Flags |= LineExtended
		l.long[cells[i].value] = long
	}
}

// compact gives back the memory that the line does not need. A wrapped line
// keeps its full size for the copy mode, and another one loses the cells at its
// end that were erased with the default background.
func (l *Line) compact() {
	size := len(l.cells)
	if l.Flags&LineWrapped == 0 {
		for size > int(l.used) && l.cells[size-1] == clearedEntry() {
			size--
		}
	}
	if size != cap(l.cells) {
		l.cells = exact(l.cells[:size])
	}

	if len(l.long) == 0 {
		return
	}
	n := len(l.long)
	if l.Flags&LineNeedsCompact != 0 {
		n = 0
		for _, e := range l.cells {
			if e.extended() {
				n++
			}
		}
	}
	l.Flags &^= LineNeedsCompact
	switch n {
	case len(l.long):
		if cap(l.long) != n {
			l.long = exact(l.long)
		}
		return
	case 0:
		l.long = nil
		return
	}
	long := make([]Packed, 0, n)
	for i, e := range l.cells {
		if e.extended() {
			long = append(long, l.long[e.value])
			l.cells[i].value = uint32(len(long) - 1)
		}
	}
	l.long = long
}

// exact returns a copy of s without more capacity than it needs.
func exact[T any](s []T) []T {
	if len(s) == 0 {
		return nil
	}
	c := make([]T, len(s))
	copy(c, s)
	return c
}

// duplicate returns a copy of l without its images.
func (l *Line) duplicate() Line {
	d := *l
	d.Images = nil
	d.cells, d.long = exact(l.cells), exact(l.long)
	return d
}

// matches reports whether the cell at x is the byte ch with the style of e or
// of p. e is nil when the style needs the long form.
func (l *Line) matches(x int, e *entry, p *Packed, ch byte) bool {
	old := l.cells[x]
	if old.extended() {
		p.Char = char.One(ch)
		return int(old.value) < len(l.long) && l.long[old.value] == *p
	}
	return e != nil && old == e.withByte(ch)
}

// grow makes room for size cells.
func (l *Line) grow(size int) {
	if size <= cap(l.cells) {
		l.cells = l.cells[:size]
		return
	}
	cells := make([]entry, size)
	copy(cells, l.cells)
	l.cells = cells
}
