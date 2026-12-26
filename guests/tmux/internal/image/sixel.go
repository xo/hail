/*
 * Copyright (c) 2019 Nicholas Marriott <nicholas.marriott@gmail.com>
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

// This file translates image-sixel.c of tmux (D107): the input.

package image

import (
	"math"
	"strconv"

	"github.com/xo/hail/guests/tmux/internal/colour"
)

// maxSIXELSide is the largest width and height of a SIXEL.
const maxSIXELSide = 10000

// The first byte of a register says how its colour is written.
const (
	registerHLS = 1
	registerRGB = 2
)

// sixel is an image with a palette. A pixel is the number of its colour plus one,
// or 0 when it is not set.
type sixel struct {
	w, h  uint32
	lines [][]uint16
	// colours holds the registers: the type, and then three numbers with 9, 8
	// and 8 bits.
	colours []uint32
	// used is the number of colours that the pixels can have, and rasterW and
	// rasterH are the size with the transparent pixels at the end. Only an
	// image for the output has them.
	used             uint32
	rasterW, rasterH uint32

	// allocated is the bytes of the pixels, and limit the largest size of the
	// image with four bytes for each pixel.
	allocated, limit uint64
}

// needLines makes the image at least h pixels high.
func (s *sixel) needLines(h uint32) bool {
	height := max(h, s.h)
	if height > maxSIXELSide || uint64(s.w*height) > s.limit/4 {
		return false
	}
	if h > s.h {
		s.lines = append(s.lines, make([][]uint16, h-s.h)...)
		s.h = h
	}
	return true
}

// needPixels makes the line y at least w pixels long.
func (s *sixel) needPixels(y, w uint32) bool {
	width, have := max(w, s.w), uint32(len(s.lines[y]))
	if width > maxSIXELSide || uint64(width*s.h) > s.limit/4 {
		return false
	}
	if w <= have {
		return true
	}
	added := uint64(width-have) * 2
	if added > s.limit/2-s.allocated {
		return false
	}
	s.w = width
	s.lines[y] = append(s.lines[y], make([]uint16, width-have)...)
	s.allocated += added
	return true
}

func (s *sixel) at(x, y uint32) uint16 {
	if y >= s.h || x >= uint32(len(s.lines[y])) {
		return 0
	}
	return s.lines[y][x]
}

func (s *sixel) set(x, y uint32, c uint16) bool {
	if x >= maxSIXELSide || y >= maxSIXELSide || !s.needLines(y+1) || !s.needPixels(y, x+1) {
		return false
	}
	s.lines[y][x] = c
	return true
}

// sixelParser reads a SIXEL. A place in data after its end holds a NUL, as in the
// buffer of C tmux.
type sixelParser struct {
	sixel
	data []byte
	i    int
	// x and y are the place of the next column, and c is the colour plus one.
	x, y uint32
	c    uint16
}

func isDigit(c byte) bool {
	return c >= '0' && c <= '9'
}

func (p *sixelParser) byteAt(i int) byte {
	if i < len(p.data) {
		return p.data[i]
	}
	return 0
}

// skipNumber returns the place after the number at i, which can have spaces and
// a sign before it as for strtoul.
func (p *sixelParser) skipNumber(i int) int {
	start := i
	for isSpace(p.byteAt(i)) {
		i++
	}
	if c := p.byteAt(i); c == '+' || c == '-' {
		i++
	}
	if !isDigit(p.byteAt(i)) {
		return start
	}
	for isDigit(p.byteAt(i)) {
		i++
	}
	return i
}

// number reads a number of 32 bits at i.
func (p *sixelParser) number(i int) (n uint32, next int, ok bool) {
	next = i
	for isDigit(p.byteAt(next)) {
		next++
	}
	v, err := strconv.ParseUint(string(p.data[min(i, len(p.data)):next]), 10, 32)
	return uint32(v), next, err == nil
}

// skipParameters returns the place after the digits and semicolons.
func (p *sixelParser) skipParameters() int {
	i := p.i
	for i < len(p.data) && (p.data[i] == ';' || isDigit(p.data[i])) {
		i++
	}
	return i
}

// numbers reads a semicolon and a number for each part of list. The numbers must
// end at end.
func (p *sixelParser) numbers(i, end int, list []uint32) bool {
	for j := range list {
		if i == end || p.byteAt(i) != ';' {
			return false
		}
		var ok bool
		if list[j], i, ok = p.number(i + 1); !ok {
			return false
		}
	}
	return i == end
}

// attributes reads the raster attributes, which give the size of the image.
func (p *sixelParser) attributes() bool {
	end := p.skipParameters()
	i := p.skipNumber(p.i)
	p.i = end
	if i == end || p.byteAt(i) != ';' {
		return true
	}
	if i = p.skipNumber(i + 1); i == end {
		return true
	}
	var size [2]uint32
	if !p.numbers(i, end, size[:]) || size[0] > maxSIXELSide || size[1] > maxSIXELSide {
		return false
	}
	p.w = size[0]
	return p.needLines(size[1])
}

// colour reads the choice of a register, which can also give it a colour.
func (p *sixelParser) colour() bool {
	end := p.skipParameters()
	n, i, ok := p.number(p.i)
	if !ok || n > ColourRegisters {
		return false
	}
	p.c = uint16(n + 1)
	p.i = end
	if i == end || p.byteAt(i) != ';' {
		return true
	}
	var v [4]uint32
	if !p.numbers(i, end, v[:]) {
		return false
	}
	switch {
	case v[0] == registerHLS && v[1] <= 360 && v[2] <= 100 && v[3] <= 100:
	case v[0] == registerRGB && v[1] <= 100 && v[2] <= 100 && v[3] <= 100:
	default:
		return false
	}
	if have := uint32(len(p.colours)); n >= have {
		p.colours = append(p.colours, make([]uint32, n+1-have)...)
	}
	p.colours[n] = v[0]<<25 | v[1]<<16 | v[2]<<8 | v[3]
	return true
}

// repeat reads a number and a column, and draws the column so many times.
func (p *sixelParser) repeat() bool {
	n, next, ok := p.number(p.i)
	// C tmux has a buffer for 30 digits.
	if !ok || next-p.i > 30 || next == len(p.data) || n == 0 || n > maxSIXELSide {
		return false
	}
	if p.x > maxSIXELSide || n > maxSIXELSide-p.x {
		return false
	}
	c := p.data[next]
	p.i = next + 1
	for range n {
		if !p.column(c - 0x3f) {
			return false
		}
	}
	return true
}

// column draws the pixels whose bits are set, and goes to the next column.
func (p *sixelParser) column(bits byte) bool {
	for i := range uint32(6) {
		if bits&(1<<i) != 0 && !p.set(p.x, p.y+i, p.c) {
			return false
		}
	}
	p.x++
	return true
}

// parseSIXEL reads the data of a SIXEL, which starts with q. limit is the option
// image-size-limit. The result is nil for data that is not good, and has a
// width and a height that are not 0.
func parseSIXEL(data []byte, limit uint64) *sixel {
	if len(data) < 2 || data[0] != 'q' {
		return nil
	}
	p := sixelParser{sixel: sixel{limit: limit}, data: data, i: 1}
	for p.i < len(data) {
		c := data[p.i]
		p.i++
		ok := true
		switch {
		case c == '"':
			ok = p.attributes()
		case c == '#':
			ok = p.colour()
		case c == '!':
			ok = p.repeat()
		case c == '-':
			p.x = 0
			p.y += 6
			ok = p.y <= maxSIXELSide
		case c == '$':
			p.x = 0
		case c >= 0x3f && c <= 0x7e:
			ok = p.column(c - 0x3f)
		}
		if !ok {
			return nil
		}
	}
	if p.w == 0 || p.h == 0 {
		return nil
	}
	return &p.sixel
}

// hue returns one part of a colour in RGB for the hue t.
func hue(p, q, t float64) float64 {
	if t < 0 {
		t++
	}
	if t > 1 {
		t--
	}
	switch {
	case t < 1./6:
		return p + float64((q-p)*6*t)
	case t < 1./2:
		return q
	case t < 2./3:
		return p + float64((q-p)*(2./3-t)*6)
	}
	return p
}

// registerRGBA returns the four bytes for a register.
func registerRGBA(c uint32) [4]byte {
	a, b, d := c>>16&0x1ff, c>>8&0xff, c&0xff
	switch c >> 25 {
	case registerRGB:
		return [4]byte{byte((a&0xff*255 + 50) / 100), byte((b*255 + 50) / 100), byte((d*255 + 50) / 100), 255}
	case registerHLS:
	default:
		return [4]byte{3: 255}
	}

	h, l, s := float64(a)/360, float64(b)/100, float64(d)/100
	if s == 0 {
		v := byte(float64(l*255) + 0.5)
		return [4]byte{v, v, v, 255}
	}
	q := l + s - float64(l*s)
	if l < 0.5 {
		q = l * (1 + s)
	}
	p := float64(2*l) - q
	// The hue 0 is blue, 120 is red and 240 is green.
	part := func(t float64) byte { return byte(float64(hue(p, q, t)*255) + 0.5) }
	return [4]byte{part(h), part(h - 1./3), part(h + 1./3), 255}
}

// WriteSIXEL draws a SIXEL at the cursor of w. data is what follows the
// parameters of the DCS, with the q. background is the second parameter, or 0:
// with 1, the pixels that are not set are transparent. cell is the size of a
// cell in the window, and bg the background for lines that scroll in. Nothing
// happens when the data is not good or a limit is reached.
func (s *Store) WriteSIXEL(w Screen, data []byte, background int, cell CellSize, bg colour.Colour) {
	six := parseSIXEL(data, uint64(s.Limits.Size))
	if six == nil {
		return
	}
	im := s.fromSIXEL(six, background == 1, cell)
	if im == nil {
		return
	}
	s.write(w, im, bg, false)
	im.release()
}

// fromSIXEL makes an image of six.
func (s *Store) fromSIXEL(six *sixel, transparent bool, cell CellSize) *image {
	if uint64(six.w)*uint64(six.h) > six.limit/4 {
		return nil
	}
	cw, ch := cell.orDefault()
	sx, sy := sizeInCells(six.w, six.h, cw, ch)
	if uint64(sx)*uint64(cw) > math.MaxUint32 || uint64(sy)*uint64(ch) > math.MaxUint32 {
		return nil
	}

	unset := [4]byte{3: 255}
	if transparent {
		unset = [4]byte{}
	}
	colours := make([][4]byte, len(six.colours))
	for i, c := range six.colours {
		colours[i] = registerRGBA(c)
	}
	pixels := make([]byte, six.w*six.h*4)
	at := 0
	for y := range six.h {
		for x := range six.w {
			c := unset
			if v := int(six.at(x, y)); v > len(colours) {
				c = [4]byte{3: 255}
			} else if v > 0 {
				c = colours[v-1]
			}
			at += copy(pixels[at:], c[:])
		}
	}
	return s.create(kindSIXEL, nil, geometry{
		srcW: six.w, srcH: six.h, scaledW: float64(six.w), scaledH: float64(six.h),
		canvasW: sx * cw, canvasH: sy * ch, sx: sx, sy: sy,
	}, uint64(six.w)*4, pixels)
}
