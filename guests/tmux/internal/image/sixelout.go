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

// This file translates image-sixel.c of tmux (D107): the output.

package image

import (
	"bytes"
	"container/list"
	"fmt"
	"math"
	"strconv"
)

const (
	// maxPalette is the number of colours in the output.
	maxPalette = 256
	// levels is how many values each part of a colour has in a histogram.
	levels = 32
)

// appendRepeat adds c to out count times.
func appendRepeat(out []byte, count uint32, c byte) []byte {
	if count <= 3 {
		for range count {
			out = append(out, c)
		}
		return out
	}
	out = append(out, '!')
	out = strconv.AppendUint(out, uint64(count), 10)
	return append(out, c)
}

// plane is what one colour has in a band of six rows.
type plane struct {
	// x is the column after the last one with this colour, and band the number
	// of the last band with it.
	x, band uint32
	// count is how many times bits comes at the end, and it is not in out yet.
	// next collects the bits of the current column.
	count      uint32
	bits, next byte
	out        []byte
}

// addBand fills the planes for the six rows from y, and returns the colours that
// the rows have, in the order in which they come.
func (s *sixel) addBand(planes []plane, y uint32, active []uint16) []uint16 {
	band := y/6 + 1
	rows := s.lines[y:min(y+6, s.h)]
	for x := range s.w {
		var column [6]uint16
		for i, row := range rows {
			if x < uint32(len(row)) && row[x] != 0 {
				column[i] = row[x]
				planes[row[x]-1].next |= 1 << i
			}
		}
		for _, c := range column {
			if c == 0 {
				continue
			}
			p := &planes[c-1]
			if p.x == x+1 {
				continue
			}
			if p.band != band {
				p.band = band
				active = append(active, c-1)
			}
			if gap := x - p.x; p.bits != p.next || gap != 0 {
				p.out = appendRepeat(p.out, p.count, p.bits+0x3f)
				p.out = appendRepeat(p.out, gap, '?')
				p.bits, p.count = p.next, 0
			}
			p.count++
			p.next = 0
			p.x = x + 1
		}
	}
	return active
}

// encode returns the sequence that draws the image, or nil without a colour.
func (s *sixel) encode() []byte {
	if s.used == 0 {
		return nil
	}
	out := fmt.Appendf(nil, "\x1bP9;1q\"1;1;%d;%d", s.rasterW, s.rasterH)
	for i, c := range s.colours {
		out = fmt.Appendf(out, "#%d;%d;%d;%d;%d", i, c>>25, c>>16&0x1ff, c>>8&0xff, c&0xff)
	}
	planes := make([]plane, s.used)
	var active []uint16
	for y := uint32(0); y < s.h; y += 6 {
		active = s.addBand(planes, y, active[:0])
		for _, c := range active {
			p := &planes[c]
			out = append(out, '#')
			out = strconv.AppendUint(out, uint64(c), 10)
			out = append(out, p.out...)
			out = appendRepeat(out, p.count, p.bits+0x3f)
			out = append(out, '$')
			p.out, p.x, p.count = p.out[:0], 0, 0
		}
		out = append(bytes.TrimSuffix(out, []byte("$")), '-')
	}
	return append(bytes.TrimSuffix(out, []byte("-")), "\x1b\\"...)
}

// bin counts the pixels whose colours are near each other, and adds their parts.
type bin struct {
	count   uint32
	r, g, b uint64
}

type histogram [levels * levels * levels]bin

func binOf(r, g, b uint8) int {
	return int(r>>3)<<10 | int(g>>3)<<5 | int(b>>3)
}

// box is a part of the histogram. Each part of a colour goes from low to high.
type box struct {
	low, high [3]int
	count     uint32
}

// each calls f for each bin of the box.
func (b *box) each(h *histogram, f func(at [3]int, bin *bin)) {
	for r := b.low[0]; r <= b.high[0]; r++ {
		for g := b.low[1]; g <= b.high[1]; g++ {
			for d := b.low[2]; d <= b.high[2]; d++ {
				f([3]int{r, g, d}, &h[r<<10|g<<5|d])
			}
		}
	}
}

// shrink counts the pixels and moves the sides to the outer ones.
func (b *box) shrink(h *histogram) {
	low, high := [3]int{levels, levels, levels}, [3]int{}
	count := uint32(0)
	b.each(h, func(at [3]int, bin *bin) {
		if bin.count == 0 {
			return
		}
		for i, v := range at {
			low[i], high[i] = min(low[i], v), max(high[i], v)
		}
		count += bin.count
	})
	b.count = count
	if count != 0 {
		b.low, b.high = low, high
	}
}

// split halves the box on its longest side, at the median of the pixels. It
// returns the upper half.
func (b *box) split(h *histogram) (upper box, ok bool) {
	var size [3]int
	for i := range size {
		size[i] = b.high[i] - b.low[i]
	}
	if size == [3]int{} {
		return upper, false
	}
	// Green counts most when two sides are equal, and blue least.
	side := 2
	if size[1] >= size[0] && size[1] >= size[2] {
		side = 1
	} else if size[0] >= size[2] {
		side = 0
	}
	var counts [levels]uint32
	b.each(h, func(at [3]int, bin *bin) { counts[at[side]] += bin.count })

	level, count := b.low[side], uint32(0)
	for ; level < b.high[side]; level++ {
		if count += counts[level]; count >= b.count/2 {
			break
		}
	}
	if level == b.high[side] {
		level--
	}
	upper = *b
	b.high[side], upper.low[side] = level, level+1
	b.shrink(h)
	upper.shrink(h)
	return upper, b.count != 0 && upper.count != 0
}

// palette returns at most maxPalette colours for the pixels of the histogram.
func (h *histogram) palette() [][3]uint8 {
	first := box{high: [3]int{levels - 1, levels - 1, levels - 1}}
	first.shrink(h)
	if first.count == 0 {
		return nil
	}
	boxes := []box{first}
	for len(boxes) < maxPalette {
		best, score := -1, uint64(0)
		for i := range boxes {
			b := &boxes[i]
			sum := 0
			for j := range b.low {
				sum += (b.high[j] - b.low[j]) * (b.high[j] - b.low[j])
			}
			if v := uint64(b.count) * uint64(sum); v > score {
				best, score = i, v
			}
		}
		if best < 0 {
			break
		}
		upper, ok := boxes[best].split(h)
		if !ok {
			break
		}
		boxes = append(boxes, upper)
	}

	colours := make([][3]uint8, len(boxes))
	for i := range boxes {
		var r, g, b, count uint64
		boxes[i].each(h, func(_ [3]int, bin *bin) {
			r += bin.r
			g += bin.g
			b += bin.b
			count += uint64(bin.count)
		})
		half := count / 2
		colours[i] = [3]uint8{uint8((r + half) / count), uint8((g + half) / count), uint8((b + half) / count)}
	}
	return colours
}

// ditherer chooses the colours of an image. An error goes to the pixels beside
// and below, in parts of sixteen: 7 to the right, and 3, 5 and 1 below.
type ditherer struct {
	palette [][3]uint8
	// nearest holds the number of the nearest colour plus one for each bin.
	nearest []uint16
	// current and next are the errors of two rows, with four numbers for each
	// pixel and one pixel more at each end.
	current, next []int32
}

func newDitherer(palette [][3]uint8, width uint32) *ditherer {
	return &ditherer{
		palette: palette,
		nearest: make([]uint16, levels*levels*levels),
		current: make([]int32, (width+2)*4),
		next:    make([]int32, (width+2)*4),
	}
}

func (d *ditherer) endRow() {
	d.current, d.next = d.next, d.current
	clear(d.next)
}

// find returns the number of the colour that is the nearest to c. All colours of
// a bin get the one of the first of them.
func (d *ditherer) find(c [3]int32) uint16 {
	near := &d.nearest[binOf(uint8(c[0]), uint8(c[1]), uint8(c[2]))]
	if *near != 0 {
		return *near - 1
	}
	best := int32(math.MaxInt32)
	for i, p := range d.palette {
		r, g, b := c[0]-int32(p[0]), c[1]-int32(p[1]), c[2]-int32(p[2])
		if distance := 3*r*r + 6*g*g + b*b; distance < best {
			best = distance
			*near = uint16(i) + 1
		}
	}
	return *near - 1
}

// spread gives an error of the part i of the pixel x to the pixels around it.
func (d *ditherer) spread(x uint32, i int, err int32) {
	at := int(x+1)*4 + i
	d.current[at+4] += err * 7
	d.next[at-4] += err * 3
	d.next[at] += err * 5
	d.next[at+4] += err
}

// pixel returns the number of the colour of the pixel x plus one, or 0 for a
// transparent one.
func (d *ditherer) pixel(x uint32, pixel [4]byte) uint16 {
	var v [4]int32
	for i := range v {
		v[i] = min(max(int32(pixel[i])+d.current[int(x+1)*4+i]/16, 0), 255)
	}
	if v[3] < 128 {
		d.spread(x, 3, v[3])
		return 0
	}
	d.spread(x, 3, v[3]-255)
	n := d.find([3]int32(v[:3]))
	for i, p := range d.palette[n] {
		d.spread(x, i, v[i]-int32(p))
	}
	return n + 1
}

// cellRect is an area in cells.
type cellRect struct{ x, y, sx, sy uint32 }

// toSIXEL draws the cells r of the image for cells of cw times ch pixels. It
// returns nil when nothing shows or the result is too large.
func (im *image) toSIXEL(r cellRect, cw, ch uint32) *sixel {
	g := &im.geom
	outW, outH := uint64(g.sx)*uint64(cw), uint64(g.sy)*uint64(ch)
	if outW > math.MaxUint32 || outH > math.MaxUint32 {
		return nil
	}
	// The picture can end before the last cell does.
	right := math.Ceil((float64(g.xoff) + g.scaledW) * float64(outW) / float64(g.canvasW))
	bottom := math.Ceil((float64(g.yoff) + g.scaledH) * float64(outH) / float64(g.canvasH))
	left, top := uint64(r.x)*uint64(cw), uint64(r.y)*uint64(ch)
	endX := min((uint64(r.x)+uint64(r.sx))*uint64(cw), outW, uint64(right))
	endY := min((uint64(r.y)+uint64(r.sy))*uint64(ch), outH, uint64(bottom))
	if endX <= left || endY <= top || endX-left > maxSIXELSide || endY-top > maxSIXELSide {
		return nil
	}
	w, h := uint32(endX-left), uint32(endY-top)
	limit := uint64(im.store.Limits.Size)
	if uint64(w*h) > limit/4 {
		return nil
	}

	var hist histogram
	for y := range h {
		for x := range w {
			p := im.pixel(uint32(left)+x, uint32(top)+y, uint32(outW), uint32(outH))
			if p[3] == 0 {
				continue
			}
			b := &hist[binOf(p[0], p[1], p[2])]
			b.count++
			b.r += uint64(p[0])
			b.g += uint64(p[1])
			b.b += uint64(p[2])
		}
	}
	palette := hist.palette()
	if len(palette) == 0 {
		return nil
	}

	six := &sixel{limit: limit, used: uint32(len(palette)), colours: make([]uint32, len(palette))}
	for i, c := range palette {
		six.colours[i] = registerRGB << 25
		for j, v := range c {
			six.colours[i] |= (uint32(v)*100 + 127) / 255 << (16 - 8*j)
		}
	}
	d := newDitherer(palette, w)
	for y := range h {
		for x := range w {
			p := im.pixel(uint32(left)+x, uint32(top)+y, uint32(outW), uint32(outH))
			if c := d.pixel(x, p); c != 0 && !six.set(x, y, c) {
				return nil
			}
		}
		d.endRow()
	}
	// The size stays, even when the last pixels are transparent.
	six.rasterW, six.rasterH = w, h
	return six
}

// crop returns the cells r of an image that toSIXEL made.
func (s *sixel) crop(r cellRect, cw, ch uint32) *sixel {
	left, top := uint64(r.x)*uint64(cw), uint64(r.y)*uint64(ch)
	right := min((uint64(r.x)+uint64(r.sx))*uint64(cw), uint64(s.rasterW))
	bottom := min((uint64(r.y)+uint64(r.sy))*uint64(ch), uint64(s.rasterH))
	if right <= left || bottom <= top {
		return nil
	}
	w, h := uint32(right-left), uint32(bottom-top)
	c := &sixel{w: w, h: h, rasterW: w, rasterH: h, used: s.used, colours: s.colours, lines: make([][]uint16, h)}
	for i := range c.lines {
		if y := top + uint64(i); y < uint64(s.h) {
			line := s.lines[y]
			c.lines[i] = line[min(left, uint64(len(line))):min(right, uint64(len(line)))]
		}
	}
	return c
}

// The cache keeps whole images as SIXEL. An image that is too large for it gets
// a palette for each part that is drawn, so the sizes are those of the structs of
// C tmux on a system with 64 bits.
const (
	maxSIXELCache   = 64 << 20
	sizeofCacheItem = 80
	sizeofSIXEL     = 80
	sizeofSIXELLine = 16
)

type sixelKey struct{ id, cw, ch uint32 }

type sixelItem struct {
	key   sixelKey
	sixel *sixel
	size  uint64
}

// sixelCache holds images as SIXEL for a size of the cells.
type sixelCache struct {
	items map[sixelKey]*list.Element
	// order holds each *sixelItem, and the last used one is last.
	order *list.List
	size  uint64
}

func newSIXELCache() sixelCache {
	return sixelCache{items: map[sixelKey]*list.Element{}, order: list.New()}
}

func (c *sixelCache) remove(e *list.Element) {
	item := c.order.Remove(e).(*sixelItem)
	delete(c.items, item.key)
	c.size -= item.size
}

// cachedSIXEL returns all of the image as SIXEL, or nil when it is too large.
func (s *Store) cachedSIXEL(im *image, cw, ch uint32) *sixel {
	c := &s.sixels
	key := sixelKey{im.id, cw, ch}
	if e := c.items[key]; e != nil {
		c.order.MoveToBack(e)
		return e.Value.(*sixelItem).sixel
	}
	six := im.toSIXEL(cellRect{sx: im.geom.sx, sy: im.geom.sy}, cw, ch)
	if six == nil {
		return nil
	}
	size := sizeofCacheItem + sizeofSIXEL + uint64(six.h)*sizeofSIXELLine + six.allocated + uint64(len(six.colours))*4
	if size > maxSIXELCache {
		return nil
	}
	if c.size > maxSIXELCache-size {
		for e := c.order.Front(); e != nil; {
			next := e.Next()
			if s.images[e.Value.(*sixelItem).key.id] == nil {
				c.remove(e)
			}
			e = next
		}
	}
	for c.size > maxSIXELCache-size {
		c.remove(c.order.Front())
	}
	c.items[key] = c.order.PushBack(&sixelItem{key, six, size})
	c.size += size
	return six
}

// sixelData returns the sequence that draws the cells r of an image, or nil.
func (s *Store) sixelData(im *image, r cellRect, cw, ch uint32) []byte {
	var six *sixel
	if whole := s.cachedSIXEL(im, cw, ch); whole != nil {
		six = whole.crop(r, cw, ch)
	} else {
		six = im.toSIXEL(r, cw, ch)
	}
	if six == nil {
		return nil
	}
	return six.encode()
}

// sixelOutput draws on a terminal with SIXEL. The rows of an image come one by
// one, and it keeps them until it has them all.
type sixelOutput struct {
	*Output
	// image is what waits, or nil. src is its cells, and x and y are the place
	// on the terminal.
	image *image
	src   cellRect
	x, y  int
}

func (o *sixelOutput) start(x, y, sx, sy int) {
	for i := range sy {
		o.term.MoveTo(x, y+i)
		o.term.Erase(sx)
	}
}

func (o *sixelOutput) draw(r rect) {
	if o.image == r.image && o.src.x == r.src.x && o.src.sx == r.src.sx && o.x == r.x &&
		o.src.y+o.src.sy == r.src.y && o.y+int(o.src.sy) == r.y {
		o.src.sy += r.src.sy
		return
	}
	r.image.refs++
	o.flush()
	o.image, o.src, o.x, o.y = r.image, r.src, r.x, r.y
}

func (o *sixelOutput) flush() {
	im := o.image
	if im == nil {
		return
	}
	o.image = nil
	caps := o.term.Caps()
	if data := o.store.sixelData(im, o.src, uint32(caps.Cell.X), uint32(caps.Cell.Y)); data != nil {
		o.term.SIXEL(o.x, o.y, data)
	}
	im.release()
}

func (o *sixelOutput) finish() {}

func (o *sixelOutput) scroll(int, int, int, int, int) {}

func (o *sixelOutput) free(bool) {
	if o.image != nil {
		o.image.release()
		o.image = nil
	}
}
