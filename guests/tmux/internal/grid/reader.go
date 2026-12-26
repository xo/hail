/*
 * Copyright (c) 2020 Anindya Mukherjee <anindya49@hotmail.com>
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

// This file translates grid-reader.c of tmux (D107).

package grid

import "github.com/xo/hail/guests/tmux/internal/char"

// Reader is a cursor that moves over the text of a grid, for the copy mode. Its
// row counts from the start of the history.
type Reader struct {
	Grid *Grid
	X, Y int
}

// NewReader returns a cursor at x and y.
func NewReader(g *Grid, x, y int) *Reader {
	return &Reader{Grid: g, X: x, Y: y}
}

// lastRow returns the last row of the grid.
func (r *Reader) lastRow() int {
	return r.Grid.Rows() - 1
}

func (r *Reader) wrapped(y int) bool {
	return r.Grid.lines[y].Flags&LineWrapped != 0
}

// LineLength returns the length of the line of the cursor.
func (r *Reader) LineLength() int {
	return r.Grid.LineLength(r.Y)
}

// leavePadding moves the cursor to the first column of a wide character.
func (r *Reader) leavePadding() {
	for r.X > 0 && r.Grid.isPadding(r.X, r.Y) {
		r.X--
	}
}

// Right moves the cursor to the next character. With wrap, it goes on in the
// next line. With all, it can go to the last column of the screen, and with
// onemore after the last character.
func (r *Reader) Right(wrap, all, onemore bool) {
	var end int
	switch {
	case all:
		end = r.Grid.SX
	case onemore:
		end = r.LineLength()
	default:
		end = r.Grid.LineLimit(r.Y)
	}
	if wrap && r.X >= end && r.Y < r.lastRow() {
		r.StartOfLine(false)
		r.Down()
	} else if r.X < end {
		r.X++
		for r.X < end && r.Grid.isPadding(r.X, r.Y) {
			r.X++
		}
	}
}

// Left moves the cursor to the character before it. With wrap, it goes on in the
// line before, and without it only when that line is wrapped.
func (r *Reader) Left(wrap bool) {
	r.leavePadding()
	if r.X == 0 && r.Y > 0 && (wrap || r.wrapped(r.Y-1)) {
		r.Up()
		r.EndOfLine(false, false)
	} else if r.X > 0 {
		r.X--
		r.leavePadding()
	}
}

// Down moves the cursor to the next line.
func (r *Reader) Down() {
	if r.Y < r.lastRow() {
		r.Y++
	}
	r.leavePadding()
}

// Up moves the cursor to the line before.
func (r *Reader) Up() {
	if r.Y > 0 {
		r.Y--
	}
	r.leavePadding()
}

// StartOfLine moves the cursor to the first column. With wrap, it goes to the
// first line of a wrapped one.
func (r *Reader) StartOfLine(wrap bool) {
	for wrap && r.Y > 0 && r.wrapped(r.Y-1) {
		r.Y--
	}
	r.X = 0
}

// EndOfLine moves the cursor after the last character, or with all after the
// last column. With wrap, it goes to the last line of a wrapped one.
func (r *Reader) EndOfLine(wrap, all bool) {
	for wrap && r.Y < r.lastRow() && r.wrapped(r.Y) {
		r.Y++
	}
	if all {
		r.X = r.Grid.SX
	} else {
		r.X = r.LineLength()
	}
}

// InSet is [Grid.InSet] for the character under the cursor.
func (r *Reader) InSet(set string) int {
	return r.Grid.InSet(r.X, r.Y, set)
}

func (r *Reader) in(set string) bool {
	return r.InSet(set) != 0
}

// lineEnd returns the last column in which a word of the line of the cursor can
// be. A wrapped line does not end a word.
func (r *Reader) lineEnd() int {
	if r.wrapped(r.Y) {
		return r.Grid.SX - 1
	}
	return r.LineLength()
}

// wrapLine moves the cursor to the next line while it is after end. It reports
// false at the end of the grid.
func (r *Reader) wrapLine(end *int) bool {
	for r.X > *end {
		if r.Y == r.lastRow() {
			return false
		}
		r.StartOfLine(false)
		r.Down()
		*end = r.lineEnd()
	}
	return true
}

// skipWord moves the cursor after the characters of the same kind as the one
// under it: separators, or the characters of a word.
func (r *Reader) skipWord(end *int, separators string) {
	kind := r.in(separators)
	for {
		r.X++
		if !r.wrapLine(end) || r.in(Whitespace) || r.in(separators) != kind {
			return
		}
	}
}

// NextWord moves the cursor to the start of the next word. Characters of
// separators next to each other are a word of their own.
func (r *Reader) NextWord(separators string) {
	end := r.lineEnd()
	if !r.wrapLine(&end) {
		return
	}
	if !r.in(Whitespace) {
		r.skipWord(&end, separators)
	}
	for r.wrapLine(&end) {
		n := r.InSet(Whitespace)
		if n == 0 {
			return
		}
		r.X += n
	}
}

// NextWordEnd moves the cursor after the end of the next word.
func (r *Reader) NextWordEnd(separators string) {
	end := r.lineEnd()
	for r.wrapLine(&end) {
		if !r.in(Whitespace) {
			r.skipWord(&end, separators)
			return
		}
		r.X++
	}
}

// PreviousWord moves the cursor to the start of its word. With already, it goes
// to the word before. With stopAtEOL, the end of a line after white space is a
// place to stop.
func (r *Reader) PreviousWord(separators string, already, stopAtEOL bool) {
	var letters bool
	if already || r.in(Whitespace) {
		var ok bool
		if letters, ok = r.backToWord(separators, stopAtEOL); !ok {
			return
		}
	} else {
		letters = !r.in(separators)
	}
	for {
		x, y := r.X, r.Y
		if r.X == 0 {
			if r.Y == 0 || !r.wrapped(r.Y-1) {
				return
			}
			r.Up()
			r.EndOfLine(false, true)
		}
		if r.X > 0 {
			r.X--
		}
		if r.in(Whitespace) || r.in(separators) == letters {
			r.X, r.Y = x, y
			return
		}
	}
}

// backToWord moves the cursor back to the end of a word. It returns whether the
// word has no separators, and false at the start of the grid.
func (r *Reader) backToWord(separators string, stopAtEOL bool) (letters, ok bool) {
	for {
		if r.X > 0 {
			r.X--
			if !r.in(Whitespace) {
				return !r.in(separators), true
			}
			continue
		}
		if r.Y == 0 {
			return false, false
		}
		r.Up()
		r.EndOfLine(false, false)
		if stopAtEOL && r.X > 0 && r.Grid.InSet(r.X-1, r.Y, Whitespace) != 0 {
			return false, true
		}
	}
}

// holds reports whether the cell at x and y is the character d.
func (r *Reader) holds(x, y int, d *char.Data) bool {
	c := r.Grid.Cell(x, y)
	switch {
	case c.Flags&FlagPadding != 0:
		return false
	case c.Flags&FlagTab != 0 && d.Is("\t"):
		return true
	}
	return c.Data.Is(d.String())
}

// Jump moves the cursor to the first place of d from the cursor to the end of
// the wrapped line. It reports false when there is none.
func (r *Reader) Jump(d *char.Data) bool {
	x := r.X
	for y := r.Y; y <= r.lastRow(); y++ {
		for end := r.Grid.LineLength(y); x < end; x++ {
			if r.holds(x, y, d) {
				r.X, r.Y = x, y
				return true
			}
		}
		if !r.wrapped(y) {
			return false
		}
		x = 0
	}
	return false
}

// JumpBack moves the cursor to the last place of d from the start of the wrapped
// line to the cursor. It reports false when there is none.
func (r *Reader) JumpBack(d *char.Data) bool {
	x := r.X
	for y := r.Y; ; y-- {
		for ; x >= 0; x-- {
			if r.holds(x, y, d) {
				r.X, r.Y = x, y
				return true
			}
		}
		if y == 0 || !r.wrapped(y-1) {
			return false
		}
		x = r.Grid.LineLength(y-1) - 1
	}
}

// BackToIndentation moves the cursor to the first character of the wrapped line
// that is not blank. Without one, it stays.
func (r *Reader) BackToIndentation() {
	start := *r
	r.StartOfLine(true)
	for y := r.Y; y <= r.lastRow(); y++ {
		for x := range r.Grid.LineLength(y) {
			c := r.Grid.Cell(x, y)
			if !c.Data.Is(" ") && c.Flags&(FlagTab|FlagPadding) == 0 {
				r.X, r.Y = x, y
				return
			}
		}
		if !r.wrapped(y) {
			break
		}
	}
	*r = start
}
