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

// This file translates image-fallback.c of tmux (D107).

package image

import (
	"math"

	"github.com/xo/hail/guests/tmux/internal/char"
	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/grid"
)

// sample returns the mean colour and the brightness of the part x, y of an image
// that has sx times sy parts.
func (im *image) sample(x, y, sx, sy uint32) (c colour.Colour, brightness uint8) {
	b, ok := im.geom.bounds(x, y, 1, 1, sx, sy)
	if !ok {
		return colour.RGB(0, 0, 0), 0
	}
	pixels := im.part()
	var red, green, blue, sum float64
	for py := uint32(b.top); py < uint32(math.Ceil(b.bottom)); py++ {
		wy := min(float64(py+1), b.bottom) - max(float64(py), b.top)
		for px := uint32(b.left); px < uint32(math.Ceil(b.right)); px++ {
			at := uint64(py)*im.stride + uint64(px)*4
			p := pixels[at : at+4 : at+4]
			wx := min(float64(px+1), b.right) - max(float64(px), b.left)
			weight := float64(wx * wy)
			r, g, b, a := uint32(p[0]), uint32(p[1]), uint32(p[2]), uint32(p[3])
			red += float64(float64(r*a/255) * weight)
			green += float64(float64(g*a/255) * weight)
			blue += float64(float64(b*a/255) * weight)
			sum += float64(float64((2126*r+7152*g+722*b)/10000*a/255) * weight)
		}
	}
	return colour.RGB(uint8(red/b.area), uint8(green/b.area), uint8(blue/b.area)), uint8(sum / b.area)
}

// glyph returns the data of a character that takes one column.
func glyph(s string) char.Data {
	d := char.Data{Have: uint8(len(s)), Size: uint8(len(s)), Width: 1}
	copy(d.Bytes[:], s)
	return d
}

// The characters for a level of brightness.
const (
	asciiShades = " .:-=+*#%@"
	lowerHalf   = "▄"
)

func shade(level int) char.Data {
	switch level {
	case 0:
		return char.OneByte(' ')
	case 1:
		return glyph("░")
	case 2:
		return glyph("▒")
	case 3:
		return glyph("▓")
	}
	return glyph("█")
}

// textCell makes c show the cell x, y of an image.
func (im *image) textCell(caps *Caps, x, y uint32, c *grid.Cell) {
	c.Flags &= grid.FlagSelected
	c.Attr = 0
	c.Link = 0
	sx, sy := im.geom.sx, im.geom.sy
	if x >= sx || y >= sy {
		c.Data = char.OneByte(' ')
		return
	}

	if caps.NoUTF8 {
		_, brightness := im.sample(x, y, sx, sy)
		c.Data = char.OneByte(asciiShades[int(brightness)*(len(asciiShades)-1)/255])
		return
	}
	if uint32(caps.Colours) >= 16 {
		c.BG, _ = im.sample(x, y*2, sx, sy*2)
		c.FG, _ = im.sample(x, y*2+1, sx, sy*2)
		c.Data = glyph(lowerHalf)
		return
	}

	_, brightness := im.sample(x, y, sx, sy)
	c.FG, c.BG = 7, 0
	if caps.NoBright {
		c.Data = shade((int(brightness)*4 + 127) / 255)
		return
	}
	// A bright colour gives three more levels.
	level := (int(brightness)*7 + 127) / 255
	c.Data = shade([8]int{0, 1, 1, 2, 2, 3, 4, 4}[level])
	if level == 2 || level == 4 || level == 7 {
		c.Attr = grid.AttrBright
	}
}
