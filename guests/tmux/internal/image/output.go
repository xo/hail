/*
 * Copyright (c) 2026 Michael Grant <mgrant@grant.org>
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

// This file translates image-grid.c of tmux (D107): the choice of how a terminal
// shows images, and the steps of a redraw.

package image

import "github.com/xo/hail/guests/tmux/internal/grid"

// Caps is what the terminal of a client can do. The zero value is a terminal
// that is not open yet.
type Caps struct {
	// Kitty and SIXEL say that the terminal has the features kittygraphics and
	// sixel (TERM_KITTYGRAPHICS and TERM_SIXEL).
	Kitty, SIXEL bool
	// Scrolls says that images move with the text in a scroll (TTYC_ISCRL).
	Scrolls bool
	// Cell is the size of a cell. Without it there is no SIXEL.
	Cell CellSize

	// NoUTF8 says that the terminal needs ASCII (tty_acs_needed).
	NoUTF8 bool
	// Colours is the number of colours. It is 256 for a terminal with the
	// feature 256 or RGB, and else what the database of terminals says.
	Colours int
	// NoBright says that the bright colours are not bold (TTYC_NOBR).
	NoBright bool
}

// Terminal is the writer to the terminal of a client. All coordinates are cells
// of the terminal.
type Terminal interface {
	Caps() Caps
	// MoveTo moves the cursor (tty_cursor).
	MoveTo(x, y int)
	// Erase erases n columns from the cursor: with ECH if the terminal has it
	// (tty_putcode_i), and else with spaces (tty_repeat_space).
	Erase(n int)
	// Puts writes a string that does not move the cursor. It is tty_puts, or
	// tty_raw before the terminal started and after it stopped.
	Puts(s string)
	// Putn is Puts for data. It is tty_putn with the width 0, which writes less
	// in the last line of a terminal without automatic margins.
	Putn(data []byte)
	// SIXEL draws an image at x, y. The writer turns the scroll region and the
	// margins off, moves the cursor, sets TTY_NOBLOCK, and writes data as Putn
	// does. It then does not know where the cursor is.
	SIXEL(x, y int, data []byte)
}

// rect is a part of an image to draw. src is in cells of the image, and x and y
// are the place on the terminal.
type rect struct {
	image *image
	// index is the one of the placement.
	index uint64
	src   cellRect
	x, y  int
}

// backend is a way to draw images as graphics.
type backend interface {
	// start gets an area ready for a redraw.
	start(x, y, sx, sy int)
	draw(r rect)
	// flush writes what waits, and finish ends a redraw.
	flush()
	finish()
	// scroll says that the terminal moved an area up by n lines.
	scroll(x, y, sx, sy, n int)
	// free forgets everything. With send, it removes the images from the
	// terminal too.
	free(send bool)
}

type protocol uint8

const (
	// protocolNone is what an Output has until it is used.
	protocolNone protocol = iota
	protocolText
	protocolSIXEL
	protocolKitty
)

// Output shows images on the terminal of a client. The server makes one for each
// client.
type Output struct {
	store    *Store
	term     Terminal
	protocol protocol
	// backend is nil when images are text.
	backend backend
}

// NewOutput returns the Output for a terminal. Close it when the client goes away.
func (s *Store) NewOutput(t Terminal) *Output {
	o := &Output{store: s, term: t}
	s.outputs = append(s.outputs, o)
	return o
}

// Close releases the Output and takes it out of the Store.
func (o *Output) Close() {
	o.Release(false)
	o.store.outputs = without(o.store.outputs, o)
}

// Update chooses how the terminal shows images: Kitty before SIXEL before text.
// It reports whether that is new, and then the terminal must be drawn again
// (image_tty_update).
func (o *Output) Update() bool {
	caps := o.term.Caps()
	return o.update(&caps)
}

func (o *Output) update(caps *Caps) bool {
	p := protocolText
	switch {
	case caps.Kitty:
		p = protocolKitty
	case caps.SIXEL && caps.Cell.X != 0 && caps.Cell.Y != 0:
		p = protocolSIXEL
	}
	if p == o.protocol {
		return false
	}
	o.Release(true)
	o.protocol = p
	switch p {
	case protocolKitty:
		o.backend = &kittyOutput{Output: o}
	case protocolSIXEL:
		o.backend = &sixelOutput{Output: o}
	}
	return true
}

// Release forgets what the terminal shows (image_tty_free). With send, it also
// removes the images from the terminal. The next use of the Output starts again.
func (o *Output) Release(send bool) {
	if o.backend != nil {
		o.backend.free(send)
	}
	o.backend = nil
	o.protocol = protocolNone
}

// Resize forgets what the terminal shows, because its size or the size of a cell
// changed (image_tty_size_changed).
func (o *Output) Resize() {
	if !o.Update() && o.backend != nil {
		o.backend.free(true)
	}
}

// Scrolls reports whether images move with the text when the terminal scrolls
// (IMAGE_BACKEND_SCROLLS). If not, a scroll needs a redraw.
func (o *Output) Scrolls() bool {
	caps := o.term.Caps()
	o.update(&caps)
	return o.protocol == protocolText || caps.Scrolls
}

// CellState says what [Output.MapCell] found.
type CellState uint8

const (
	// CellPlain is a cell of a line without images, or a terminal that draws
	// the images itself.
	CellPlain CellState = iota
	// CellEmpty is a cell without an image in a line with images. If the text
	// ends before it, the writer erases only this column and looks at the
	// next one.
	CellEmpty
	// CellImage is a cell that now shows a part of an image.
	CellImage
)

// MapCell changes the cell c to the text that shows the image over it, if the
// terminal cannot draw images (image_map_cell). The row y counts from the start
// of the history of g.
func (o *Output) MapCell(g *grid.Grid, x, y int, c *grid.Cell) CellState {
	caps := o.term.Caps()
	o.update(&caps)
	if o.protocol != protocolText {
		return CellPlain
	}
	im, srcX, srcY, hasLine := at(g, x, y)
	switch {
	case im != nil:
		im.textCell(&caps, srcX, srcY, c)
		return CellImage
	case hasLine:
		return CellEmpty
	}
	return CellPlain
}

// Start gets an area of the terminal ready for a redraw (image_redraw_start).
func (o *Output) Start(x, y, sx, sy int) {
	if o.Update(); o.backend != nil {
		o.backend.start(x, y, sx, sy)
	}
}

// DrawLine draws the images of the n columns from x in the row y, after the text.
// The row counts from the start of the history of g. The place on the terminal
// is atX, atY (image_draw_line).
func (o *Output) DrawLine(g *grid.Grid, x, y, n, atX, atY int) {
	o.Update()
	l := imagesOf(g.Line(y))
	if o.backend == nil || y >= g.Rows() || l == nil {
		return
	}
	for _, s := range l.spans {
		start, end := max(s.x, x), min(s.x+s.n, x+n)
		if start >= end {
			continue
		}
		s.place.image.touch()
		o.backend.draw(rect{
			image: s.place.image,
			index: s.place.index,
			src:   cellRect{uint32(s.srcX + start - s.x), uint32(s.srcY), uint32(end - start), 1},
			x:     atX + start - x,
			y:     atY,
		})
	}
}

// Flush writes the images that wait. The text that covers an image comes after it
// (image_draw_flush).
func (o *Output) Flush() {
	if o.Update(); o.backend != nil {
		o.backend.flush()
	}
}

// Finish ends a redraw (image_redraw_finish).
func (o *Output) Finish() {
	if o.Update(); o.backend != nil {
		o.backend.finish()
	}
}

// Scroll says that the terminal moved the text of an area up by n lines, or down
// if n is negative (image_scroll).
func (o *Output) Scroll(x, y, sx, sy, n int) {
	if o.Update(); o.backend != nil {
		o.backend.scroll(x, y, sx, sy, n)
	}
}
