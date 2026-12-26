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
	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/image"
	"github.com/xo/hail/guests/tmux/internal/input"
	"github.com/xo/hail/guests/tmux/internal/screen"
)

// images gives the images in the output of a pane to the store of the server.
type images struct {
	pane  *pane
	kitty *image.Input
}

func (p *pane) newImages() input.Images { return &images{pane: p, kitty: p.srv().images.NewInput()} }

// ready returns the size of a cell.
func (i *images) ready() image.CellSize {
	w := i.pane.window
	return image.CellSize{X: w.xpixel, Y: w.ypixel}
}

// SIXEL draws an image at the cursor.
func (i *images) SIXEL(w *screen.Writer, data []byte, background int, bg colour.Colour) {
	i.pane.srv().images.WriteSIXEL(&imageScreen{w, i.pane}, data, background, i.ready(), bg)
}

// Kitty runs a sequence of the graphics protocol of Kitty.
func (i *images) Kitty(w *screen.Writer, data []byte, bg colour.Colour) string {
	return i.kitty.Parse(&imageScreen{w, i.pane}, data, i.ready(), bg)
}

// Close forgets the images that the program sent and did not show.
func (i *images) Close() { i.kitty.Close() }

// imageScreen is the writer of a pane, as an image sees it.
type imageScreen struct {
	*screen.Writer
	pane *pane
}

// Position returns the cursor.
func (s *imageScreen) Position() (x, y int) { return s.Screen().X, s.Screen().Y }

// Region returns the first and the last row of the scroll region.
func (s *imageScreen) Region() (upper, lower int) { return s.Screen().Upper, s.Screen().Lower }

// MoveTo moves the cursor.
func (s *imageScreen) MoveTo(x, y int) { s.MoveCursor(x, y, false) }

// Grid returns the grid that the program writes to.
func (s *imageScreen) Grid() *grid.Grid { return s.Screen().Grid }

// SavedGrid returns the grid under the alternate screen, or nil.
func (s *imageScreen) SavedGrid() *grid.Grid { return s.Screen().SavedGrid() }

// Damage draws an area again later. A pane in a mode does not show the image.
func (s *imageScreen) Damage(x, y, sx, sy int) {
	if s.Pane() != nil {
		s.pane.Damage(x, y, sx, sy)
	}
}

// Redraw draws the whole pane again later.
func (s *imageScreen) Redraw() {
	if s.Pane() != nil {
		s.pane.Redraw()
	}
}

func (s *server) startImages() {
	s.images = image.NewStore(image.DefaultLimits())
	s.images.Redraw = func() {
		for _, c := range s.clients {
			c.redraw()
		}
	}
}

// updateImageLimits reads the options for the limits of images. The store uses
// them at each redraw too, and not only for a new image.
func (s *server) updateImageLimits() {
	o := s.options
	s.images.Limits = image.Limits{
		Size: o.Number("image-size-limit"), TotalCount: o.Number("image-total-count-limit"),
		TotalSize: o.Number("image-total-size-limit"),
	}
}
