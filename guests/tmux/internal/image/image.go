/*
 * Copyright (c) 2007 Nicholas Marriott <nicholas.marriott@gmail.com>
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

// This file translates image.c of tmux (D107).

// Package image holds the images that programs put in a pane, and draws them on
// the terminal of a client: as Kitty graphics, as SIXEL, or as text.
//
// # Who uses it
//
// The server owns one [Store]. It sets [Store.Limits] at the start and each time
// that one of the options image-size-limit, image-total-count-limit and
// image-total-size-limit changes. One goroutine uses the Store and all that
// comes from it (D102).
//
// The parser of the output of a program gives each sequence with an image to the
// Store, together with a [Screen], which the writer of the screen implements:
//
//   - At the end of a DCS without an intermediate byte that starts with q, it
//     calls [Store.WriteSIXEL]. The parser gives the second parameter of the
//     sequence, or 0.
//   - At the end of an APC of more than one byte that starts with G, it calls
//     [Input.Parse] and sends the result to the program. Each parser has one
//     [Input], and calls [Input.Close] when it goes away.
//   - The answer to the query of the SIXEL attributes uses [ColourRegisters].
//
// Only the parser of a pane does this. A parser without a pane, such as the one
// of a popup, ignores images.
//
// The images are in the Images fields of the grid and of its lines. The package
// grid calls the methods there when lines and cells move, and the writer of the
// screen calls three more: HasImages, AreaHasImages and MarkScroll. The window
// calls [ResizeWidth] after a pane got more columns, and copy mode calls
// [CopyArea].
//
// The writer to the terminal of a client has one [Output] and implements
// [Terminal]. A redraw of an area has these steps:
//
//  1. [Output.Start] for each span of the area.
//  2. Draw the text. [Output.MapCell] changes each cell first, and
//     [Covered] says that a cell without text shows an image.
//  3. [Output.DrawLine] for each span of a pane, and then [Output.Flush].
//  4. [Output.Finish] once at the end.
//
// After it scrolled a region, the writer calls [Output.Scroll]. It calls
// [Output.Resize] when the size of the terminal or of its cells changed,
// [Output.Update] when its features changed, and [Output.Release] when it stops.
package image

import (
	"container/list"
	"math"
)

// ColourRegisters is the number of colours that a SIXEL can define, as the
// answer to a query gives it.
const ColourRegisters = 1024

// CellSize is the size of a cell in pixels. A size of 0 is not known, and 8 or
// 16 stands for it.
type CellSize struct{ X, Y int }

// orDefault returns the size with a number for what is not known.
func (c CellSize) orDefault() (x, y uint32) {
	x, y = uint32(c.X), uint32(c.Y)
	if x == 0 {
		x = 8
	}
	if y == 0 {
		y = 16
	}
	return x, y
}

// Limits is the options of the server that limit the images.
type Limits struct {
	// Size is the option image-size-limit: the bytes of one image, or of the
	// data that a program sends for it.
	Size int64
	// TotalCount and TotalSize are the options image-total-count-limit and
	// image-total-size-limit.
	TotalCount, TotalSize int64
}

// DefaultLimits returns the defaults of the three options.
func DefaultLimits() Limits {
	return Limits{Size: 64 << 20, TotalCount: 1000, TotalSize: 1 << 30}
}

// Store is all images of a server.
type Store struct {
	// Limits is what the images can take. A change has an effect when the
	// next image arrives.
	Limits Limits
	// Redraw draws every client again, because the Store removed images to make
	// room. It can be nil.
	Redraw func()

	images map[uint32]*image
	// recent holds the images, and the last used one is first.
	recent *list.List
	size   uint64
	lastID uint32

	// grids holds the placements of every grid that has some.
	grids []*placements
	// lastIndex is the index of the newest placement.
	lastIndex uint64

	inputs  []*Input
	outputs []*Output
	sixels  sixelCache
}

// NewStore returns a Store without images.
func NewStore(limits Limits) *Store {
	return &Store{Limits: limits, images: map[uint32]*image{}, recent: list.New(), sixels: newSIXELCache()}
}

type kind uint8

const (
	kindSIXEL kind = iota
	kindKitty
)

// geometry says which part of the pixels an image shows and where. The numbers
// have 32 bits as in C, because the pixels of a canvas need them all.
type geometry struct {
	// The part of the pixels of the source.
	srcX, srcY, srcW, srcH uint32
	// The size of all cells in pixels, and the place of the picture in it.
	canvasW, canvasH uint32
	xoff, yoff       uint32
	// The size of the picture on the canvas.
	scaledW, scaledH float64
	// The size in cells.
	sx, sy uint32
}

// image is pixels and a geometry. A child has the pixels of its parent.
//
// The references count who needs the image, because the limits and the names of
// a program depend on the time at which it goes away.
type image struct {
	store    *Store
	id       uint32
	kind     kind
	refs     int
	geom     geometry
	parent   *image
	children []*image
	// order says which image is above another one.
	order uint32

	// pixels has four bytes for each pixel, and stride bytes for each row.
	pixels []byte
	stride uint64
	size   uint64

	recent *list.Element
}

// touch makes the image and its parents the last used ones.
func (im *image) touch() {
	for ; im != nil; im = im.parent {
		im.store.recent.MoveToFront(im.recent)
	}
}

// source returns the image that has the pixels.
func (im *image) source() *image {
	for im.parent != nil {
		im = im.parent
	}
	return im
}

// removeAll takes an image and its children out of every place.
func (s *Store) removeAll(im *image) {
	im.refs++
	for len(im.children) > 0 {
		s.removeAll(im.children[0])
	}
	s.removePlacements(im)
	for _, in := range s.inputs {
		in.remove(im)
	}
	im.release()
}

func (s *Store) fits(size uint64) bool {
	limit := uint64(s.Limits.TotalSize)
	return int64(len(s.images)) < s.Limits.TotalCount && s.size <= limit && size <= limit-s.size
}

// oldest returns the image that must go first to make room for size bytes. It is
// not keep or a parent of it.
func (s *Store) oldest(keep *image, size uint64) *image {
	limit := uint64(s.Limits.TotalSize)
	for e := s.recent.Back(); e != nil; e = e.Prev() {
		im := e.Value.(*image)
		if im.parent != nil && (s.size > limit || size > limit-s.size) {
			// It has no pixels of its own.
			continue
		}
		p := keep
		for p != nil && p != im {
			p = p.parent
		}
		if p == nil {
			return im
		}
	}
	return nil
}

// makeRoom removes old images until one more of size bytes fits.
func (s *Store) makeRoom(keep *image, size uint64) bool {
	if size > uint64(s.Limits.TotalSize) {
		return false
	}
	if s.fits(size) {
		return true
	}
	for _, o := range s.outputs {
		o.Release(true)
	}
	for !s.fits(size) {
		im := s.oldest(keep, size)
		if im == nil {
			break
		}
		s.removeAll(im)
	}
	if s.Redraw != nil {
		s.Redraw()
	}
	return s.fits(size)
}

// create returns a new image with one reference, or nil when a limit is reached.
// A child has the pixels of parent, or parent is nil.
func (s *Store) create(k kind, parent *image, g geometry, stride uint64, pixels []byte) *image {
	limit := uint64(s.Limits.Size)
	switch {
	case g.srcW == 0 || g.srcH == 0 || g.canvasW == 0 || g.canvasH == 0 || g.sx == 0 || g.sy == 0:
		return nil
	case uint64(g.srcW)*uint64(g.srcH) > limit/4:
		return nil
	case g.sx > math.MaxUint16 || g.sy > math.MaxUint16 || uint64(g.sx*g.sy) > limit:
		return nil
	case g.scaledW <= 0 || g.scaledH <= 0:
		return nil
	}
	size := uint64(g.srcH-1)*stride + uint64(g.srcW)*4
	needed := size
	if parent != nil {
		needed = 0
	}
	if !s.makeRoom(parent, needed) {
		return nil
	}

	for {
		s.lastID++
		if s.lastID != 0 && s.images[s.lastID] == nil {
			break
		}
	}
	im := &image{
		store: s, id: s.lastID, kind: k, refs: 1, geom: g, parent: parent, order: s.lastID,
		pixels: pixels, stride: stride, size: size,
	}
	s.images[im.id] = im
	if parent == nil {
		s.size += size
	} else {
		im.order = parent.order
		parent.children = append(parent.children, im)
		parent.refs++
	}
	im.recent = s.recent.PushFront(im)
	im.touch()
	return im
}

// release gives a reference back. The image goes away with the last one.
func (im *image) release() {
	im.refs--
	if im.refs != 0 {
		return
	}
	s := im.store
	delete(s.images, im.id)
	s.recent.Remove(im.recent)
	if im.parent == nil {
		s.size -= im.size
		return
	}
	im.parent.children = without(im.parent.children, im)
	im.parent.release()
}

// without removes the first v from list.
func without[T comparable](list []T, v T) []T {
	for i := range list {
		if list[i] == v {
			copy(list[i:], list[i+1:])
			var zero T
			list[len(list)-1] = zero
			return list[:len(list)-1]
		}
	}
	return list
}

// part returns the pixels from the first one of the geometry.
func (im *image) part() []byte {
	return im.pixels[uint64(im.geom.srcY)*im.stride+uint64(im.geom.srcX)*4:]
}

// The conversions to float64 in this package stop the compiler from joining a
// multiplication and an addition. On some processors that gives another result
// than C tmux on Linux (D108).

// mapX returns the place in the source of the column x of an output with w
// columns.
func (g *geometry) mapX(x, w uint32) float64 {
	p := float64(float64(x) * float64(g.canvasW))
	p -= float64(float64(g.xoff) * float64(w))
	p *= float64(g.srcW)
	return p / float64(float64(w)*g.scaledW)
}

// mapY is mapX for a row.
func (g *geometry) mapY(y, h uint32) float64 {
	p := float64(float64(y)*float64(g.canvasH)) - float64(float64(g.yoff)*float64(h))
	return float64(p*float64(g.srcH)) / float64(float64(h)*g.scaledH)
}

// bounds is an area of the source in pixels.
type bounds struct {
	left, top, right, bottom float64
	// area is the size before the limit to the source.
	area float64
}

// bounds returns the area of the source for the area x, y, w, h of an output of
// the size sx, sy. ok is false when there is none.
func (g *geometry) bounds(x, y, w, h, sx, sy uint32) (b bounds, ok bool) {
	if x >= sx || y >= sy || w == 0 || h == 0 {
		return b, false
	}
	w, h = min(w, sx-x), min(h, sy-y)

	b.left, b.top = g.mapX(x, sx), g.mapY(y, sy)
	b.right, b.bottom = g.mapX(x+w, sx), g.mapY(y+h, sy)
	srcW, srcH := float64(g.srcW), float64(g.srcH)
	if b.left >= srcW || b.top >= srcH || b.right <= 0 || b.bottom <= 0 {
		return b, false
	}
	b.area = float64(b.right-b.left) * float64(b.bottom-b.top)
	b.left, b.top = max(b.left, 0), max(b.top, 0)
	b.right, b.bottom = min(b.right, srcW), min(b.bottom, srcH)
	return b, true
}

// cell returns the pixels of the source under the cell x, y.
func (g *geometry) cell(x, y uint32) (px, py, pw, ph uint32) {
	b, ok := g.bounds(x, y, 1, 1, g.sx, g.sy)
	if !ok {
		return 0, 0, 0, 0
	}
	px, py = uint32(b.left), uint32(b.top)
	return px, py, uint32(math.Ceil(b.right)) - px, uint32(math.Ceil(b.bottom)) - py
}

// pixel returns the four bytes for the place x, y of an output of the size w, h.
func (im *image) pixel(x, y, w, h uint32) [4]byte {
	g := &im.geom
	px, py := g.mapX(x, w), g.mapY(y, h)
	if px < 0 || py < 0 || px >= float64(g.srcW) || py >= float64(g.srcH) {
		return [4]byte{}
	}
	at := uint64(uint32(py)+g.srcY)*im.stride + uint64(uint32(px)+g.srcX)*4
	return [4]byte(im.pixels[at:])
}

// sizeInCells returns the cells that w times h pixels need.
func sizeInCells(w, h, cw, ch uint32) (sx, sy uint32) {
	sx, sy = w/cw, h/ch
	if w%cw != 0 {
		sx++
	}
	if h%ch != 0 {
		sy++
	}
	return sx, sy
}
