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

package server

import (
	"github.com/xo/hail/guests/tmux/internal/feature"
	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/image"
	"github.com/xo/hail/guests/tmux/internal/tty"
)

// terminalImages shows images on the terminal of a client. It stands between
// the driver of the terminal and the package image, which do not know each
// other.
type terminalImages struct {
	terminal *clientTTY
	out      *image.Output
}

func newTerminalImages(t *clientTTY) *terminalImages {
	m := &terminalImages{terminal: t}
	m.out = t.client.srv.images.NewOutput(m)
	return m
}

func (m *terminalImages) close() {
	if m != nil {
		m.out.Close()
	}
}

// Update chooses the way to show images again.
func (m *terminalImages) Update() bool { return m.out.Update() }

// MapCell returns the cell that shows a part of an image.
func (m *terminalImages) MapCell(g *grid.Grid, x, y int, c *grid.Cell, empty *int) *grid.Cell {
	shown := *c
	switch m.out.MapCell(g, x, y, &shown) {
	case image.CellImage:
		if empty != nil {
			*empty = 0
		}
		return &shown
	case image.CellEmpty:
		if empty != nil {
			*empty = 1
		}
	}
	return c
}

// HasAt reports whether an image shows at a place.
func (m *terminalImages) HasAt(g *grid.Grid, x, y int) bool { return image.Covered(g, x, y) }

// Scroll follows a scroll of the terminal.
func (m *terminalImages) Scroll(x, y, sx, sy, n int) { m.out.Scroll(x, y, sx, sy, n) }

// SizeChanged forgets what the terminal has.
func (m *terminalImages) SizeChanged() {
	if m.terminal.isOpen() {
		m.out.Resize()
	}
}

// Free forgets it too, and can remove the images from the terminal.
func (m *terminalImages) Free(send bool) { m.out.Release(send) }

// Caps returns what the terminal can do.
func (m *terminalImages) Caps() image.Caps {
	t := m.terminal.tty
	d := t.Term()
	if d == nil {
		return image.Caps{}
	}
	colours := 256
	if d.Flags()&(feature.ColoursRGB|feature.Colours256) == 0 {
		colours = d.Number(tty.CapCOLORS)
	}
	return image.Caps{
		Kitty: d.Flags()&feature.KittyGraphics != 0, SIXEL: d.Flags()&feature.Sixel != 0,
		Scrolls: d.Has(tty.CapISCRL), Cell: image.CellSize{X: t.XPixel, Y: t.YPixel},
		NoUTF8: t.NeedsACS(), Colours: colours, NoBright: d.Has(tty.CapNOBR),
	}
}

// MoveTo moves the cursor.
func (m *terminalImages) MoveTo(x, y int) { m.terminal.tty.Cursor(x, y) }

// Erase erases n columns from the cursor.
func (m *terminalImages) Erase(n int) {
	t := m.terminal.tty
	if t.Term().Has(tty.CapECH) {
		t.Puts(t.Term().Expand(tty.CapECH, n))
	} else {
		t.PutSpaces(n)
	}
}

// Puts writes a sequence.
func (m *terminalImages) Puts(s string) {
	if m.terminal.isStarted() {
		m.terminal.tty.Puts(s)
	} else {
		m.terminal.tty.Raw(s)
	}
}

// Putn writes data that does not move the cursor.
func (m *terminalImages) Putn(data []byte) { m.Puts(string(data)) }

// SIXEL draws an image. The place of the cursor is not known after it.
func (m *terminalImages) SIXEL(x, y int, data []byte) {
	t := m.terminal.tty
	t.RegionOff()
	t.MarginOff()
	t.Cursor(x, y)
	t.Flags |= tty.FlagNoBlock
	t.Puts(string(data))
	t.ForgetCursor()
}
