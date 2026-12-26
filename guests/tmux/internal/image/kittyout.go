/*
 * Copyright (c) 2026 Michael Grant <mgrant@grant.org>
 *
 * Permission to use, copy, modify, and distribute this software for any
 * purpose with or without fee is hereby granted, provided that the above
 * copyright notice and this permission notice appear in all copies.
 *
 * THE SOFTWARE IS PROVIDED "AS IS" AND THE AUTHOR DISCLAIMS ALL WARRANTIES
 * WITH REGARD TO THIS SOFTWARE INCLUDING ALL IMPLIED WARRANTIES OF
 * MERCHANTABILITY, FITNESS AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHOR
 * BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER IN AN ACTION
 * OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH
 * THIS SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.
 */

// This file translates image-kitty.c of tmux (D107): the output.

package image

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"fmt"
	"math"
	"slices"
)

const (
	// kittyChunk is the bytes of the pixels in one sequence.
	kittyChunk = 3072
	// maxKittySide is the largest width and height that Kitty and Ghostty take.
	maxKittySide = 10000
)

// uploadGeometry says which pixels a terminal gets.
type uploadGeometry struct {
	// id is the image with the pixels, and w and h are its size on the
	// terminal.
	id   uint32
	w, h uint32
	// x, y, sx and sy are the part that the terminal gets.
	x, y, sx, sy uint32
	// With srcW, the source of the image is scaled from srcW times srcH to
	// dstW times dstH, and every part of it can use the upload.
	srcW, srcH, dstW, dstH uint32
}

// kittyUpload is pixels that a terminal has.
type kittyUpload struct {
	geom uploadGeometry
	size uint64
	// id is the number for the terminal, or 0 when it does not have them yet.
	id uint32
	// refs counts the entries with this upload.
	refs int
	// lastPlace is the number of the last place on the terminal.
	lastPlace uint32
}

// kittyEntry is a part of a placement of an image, and where the terminal shows
// it.
type kittyEntry struct {
	id, source uint32
	geom       geometry
	order      uint32
	index      uint64
	// replace says that the terminal must get the image again, because the
	// newer one of two images is above the other one.
	replace bool
	cw, ch  uint32

	// part is the cells of the image in the upload, and srcX and srcY the
	// first pixel of the image there.
	part       cellRect
	srcX, srcY uint32
	upload     *kittyUpload
	// places holds the newest one last.
	places []*kittyPlace
}

// kittyPlace is an area of the terminal. srcX and srcY are the first pixel in the
// upload.
type kittyPlace struct {
	// id is 0 until the terminal has it.
	id           uint32
	x, y, sx, sy int
	srcX, srcY   uint32
	remove       bool
}

func (a *kittyPlace) overlaps(b *kittyPlace) bool {
	return a.x < b.x+b.sx && b.x < a.x+a.sx && a.y < b.y+b.sy && b.y < a.y+a.sy
}

// kittyOutput draws on a terminal with the graphics protocol of Kitty. It keeps
// what the terminal has. A redraw marks the old places, and finish removes them
// after the text and sends the new ones.
type kittyOutput struct {
	*Output
	// entries is in the order in which the images are drawn.
	entries []*kittyEntry
	uploads []*kittyUpload
	size    uint64
	lastID  uint32
	changed bool
}

// scalesWhole reports whether the picture fills the canvas, so that its parts can
// share pixels.
func (g *geometry) scalesWhole() bool {
	return g.xoff == 0 && g.yoff == 0 && g.scaledW == float64(g.canvasW) && g.scaledH == float64(g.canvasH)
}

// shareSource changes the entry and u to an upload of the whole source, if
// another part of it is there at the same scale and the pixels agree.
func (o *kittyOutput) shareSource(e *kittyEntry, im *image, u *uploadGeometry) {
	src := im.source()
	g, sg := &im.geom, &src.geom
	if src == im || !g.scalesWhole() {
		return
	}
	x, y := uint64(g.srcX)*uint64(u.dstW), uint64(g.srcY)*uint64(u.dstH)
	w := (uint64(sg.srcW)*uint64(u.dstW) + uint64(g.srcW) - 1) / uint64(g.srcW)
	h := (uint64(sg.srcH)*uint64(u.dstH) + uint64(g.srcH) - 1) / uint64(g.srcH)
	if x%uint64(g.srcW) != 0 || y%uint64(g.srcH) != 0 || w > maxKittySide || h > maxKittySide ||
		w*h > uint64(o.store.Limits.Size)/4 {
		return
	}
	whole := g.srcW == sg.srcW && g.srcH == sg.srcH
	if !whole && !slices.ContainsFunc(o.entries, func(b *kittyEntry) bool { return b.sharesScale(e.source, g, u) }) {
		return
	}
	u.id = e.source
	u.srcW, u.srcH = g.srcW, g.srcH
	e.srcX, e.srcY = uint32(x/uint64(g.srcW)), uint32(y/uint64(g.srcH))
	u.x, u.y = 0, 0
	u.w, u.h = uint32(w), uint32(h)
	u.sx, u.sy = u.w, u.h
}

// sharesScale reports whether e shows another part of the source at the scale
// that g has for u.
func (e *kittyEntry) sharesScale(source uint32, g *geometry, u *uploadGeometry) bool {
	b := &e.geom
	if e.source != source || !b.scalesWhole() {
		return false
	}
	bw, bh := uint64(b.sx)*uint64(e.cw), uint64(b.sy)*uint64(e.ch)
	return uint64(b.srcX)*bw%uint64(b.srcW) == 0 && uint64(b.srcY)*bh%uint64(b.srcH) == 0 &&
		uint64(b.srcW)*uint64(u.dstW) == uint64(g.srcW)*bw && uint64(b.srcH)*uint64(u.dstH) == uint64(g.srcH)*bh
}

// setUpload gives the entry an upload, and makes one if none fits. It returns
// false when the image is too large.
func (o *kittyOutput) setUpload(e *kittyEntry, im *image) bool {
	w, h := uint64(im.geom.sx)*uint64(e.cw), uint64(im.geom.sy)*uint64(e.ch)
	if w > math.MaxUint32 || h > math.MaxUint32 || w*h > uint64(o.store.Limits.Size)/4 {
		return false
	}
	u := uploadGeometry{
		id: im.id, w: uint32(w), h: uint32(h), dstW: uint32(w), dstH: uint32(h),
		x: e.part.x * e.cw, y: e.part.y * e.ch, sx: e.part.sx * e.cw, sy: e.part.sy * e.ch,
	}
	o.shareSource(e, im, &u)

	for _, have := range o.uploads {
		g := &have.geom
		if g.id != u.id || g.x != u.x || g.y != u.y || g.sx != u.sx || g.sy != u.sy {
			continue
		}
		if u.srcW != 0 && (uint64(g.srcW)*uint64(u.dstW) != uint64(u.srcW)*uint64(g.dstW) ||
			uint64(g.srcH)*uint64(u.dstH) != uint64(u.srcH)*uint64(g.dstH)) {
			continue
		}
		have.refs++
		e.upload = have
		return true
	}
	e.upload = &kittyUpload{geom: u, refs: 1}
	o.uploads = append(o.uploads, e.upload)
	return true
}

// entry returns the entry for the first cell of r, or nil when the image is too
// large.
func (o *kittyOutput) entry(im *image, index uint64, srcX, srcY uint32) *kittyEntry {
	cw, ch := o.term.Caps().Cell.orDefault()
	// An upload has at most maxKittySide pixels on each side.
	sx, sy := maxKittySide/cw, maxKittySide/ch
	if sx == 0 || sy == 0 {
		return nil
	}
	x, y := srcX/sx*sx, srcY/sy*sy
	for _, e := range o.entries {
		if e.id == im.id && e.index == index && e.part.x == x && e.part.y == y {
			return e
		}
	}

	// A program that moves an image often makes a new one from the same
	// source. The upload of the one that is gone is good for it.
	source := im.source().id
	i := slices.IndexFunc(o.entries, func(e *kittyEntry) bool {
		return e.source == source && e.part.x == x && e.part.y == y && e.geom == im.geom && o.store.images[e.id] == nil
	})
	var e *kittyEntry
	if i >= 0 {
		e = o.entries[i]
		o.entries = slices.Delete(o.entries, i, i+1)
		for _, p := range e.places {
			p.remove = true
		}
		e.id = im.id
		if e.upload.geom.srcW == 0 {
			e.upload.geom.id = im.id
		}
		e.order, e.index = im.order, index
	} else {
		e = &kittyEntry{
			id: im.id, source: source, geom: im.geom, order: im.order, index: index, cw: cw, ch: ch,
			part: cellRect{x, y, min(sx, im.geom.sx-x), min(sy, im.geom.sy-y)},
		}
		if !o.setUpload(e, im) {
			return nil
		}
	}

	i = slices.IndexFunc(o.entries, func(b *kittyEntry) bool {
		return e.order < b.order || e.order == b.order && e.index < b.index
	})
	if i < 0 {
		i = len(o.entries)
	}
	o.entries = slices.Insert(o.entries, i, e)
	return e
}

func (o *kittyOutput) draw(r rect) {
	for y := uint32(0); y < r.src.sy; {
		sy := uint32(0)
		for x := uint32(0); x < r.src.sx; {
			// The part ends where the upload ends.
			srcX, srcY := r.src.x+x, r.src.y+y
			e := o.entry(r.image, r.index, srcX, srcY)
			if e == nil {
				return
			}
			sx := min(e.part.x+e.part.sx-srcX, r.src.sx-x)
			sy = min(e.part.y+e.part.sy-srcY, r.src.sy-y)
			o.changed = true
			e.places = append(e.places, &kittyPlace{
				x: r.x + int(x), y: r.y + int(y), sx: int(sx), sy: int(sy),
				srcX: e.srcX + (srcX-e.part.x)*e.cw, srcY: e.srcY + (srcY-e.part.y)*e.ch,
			})
			x += sx
		}
		y += sy
	}
}

// keep adds the piece x, y, sx, sy of the place p as a place of its own.
func (e *kittyEntry) keep(p *kittyPlace, x, y, sx, sy int) {
	if sx == 0 || sy == 0 {
		return
	}
	e.places = append(e.places, &kittyPlace{
		x: x, y: y, sx: sx, sy: sy,
		srcX: p.srcX + uint32(x-p.x)*e.cw, srcY: p.srcY + uint32(y-p.y)*e.ch,
	})
}

func (o *kittyOutput) start(x, y, sx, sy int) {
	area := kittyPlace{x: x, y: y, sx: sx, sy: sy}
	for _, e := range o.entries {
		for i := len(e.places) - 1; i >= 0; i-- {
			p := e.places[i]
			if p.remove || !p.overlaps(&area) {
				continue
			}
			p.remove = true
			o.changed = true

			// What is outside of the area stays.
			endX, endY := p.x+p.sx, p.y+p.sy
			left, right := max(x, p.x), min(x+sx, endX)
			top, bottom := max(y, p.y), min(y+sy, endY)
			e.keep(p, p.x, p.y, p.sx, top-p.y)
			e.keep(p, p.x, bottom, p.sx, endY-bottom)
			e.keep(p, p.x, top, left-p.x, bottom-top)
			e.keep(p, right, top, endX-right, bottom-top)
		}
	}
}

func (o *kittyOutput) flush() {}

// deletePlace removes a place from the terminal, which keeps the pixels.
func (o *kittyOutput) deletePlace(e *kittyEntry, p *kittyPlace) {
	if e.upload.id != 0 && p.id != 0 {
		o.term.Puts(fmt.Sprintf("\x1b_Ga=d,d=i,i=%d,p=%d,q=2\x1b\\", e.upload.id, p.id))
	}
	p.id = 0
}

// removePlaces removes the places for which f is true, the newest one first.
func (o *kittyOutput) removePlaces(e *kittyEntry, f func(*kittyPlace) bool) bool {
	removed := false
	for i := len(e.places) - 1; i >= 0; i-- {
		if p := e.places[i]; f(p) {
			o.deletePlace(e, p)
			e.places[i] = nil
			removed = true
		}
	}
	if removed {
		e.places = slices.DeleteFunc(e.places, func(p *kittyPlace) bool { return p == nil })
	}
	return removed
}

func (o *kittyOutput) scroll(x, y, sx, sy, n int) {
	if !o.term.Caps().Scrolls {
		return
	}
	for _, e := range o.entries {
		removed := o.removePlaces(e, func(p *kittyPlace) bool {
			if p.x < x || p.x+p.sx > x+sx || p.y < y || p.y >= y+sy {
				return false
			}
			if p.y-n < y || p.y-n >= y+sy {
				return true
			}
			p.y -= n
			return false
		})
		o.changed = o.changed || removed
	}
}

// deleteUpload forgets the pixels that the terminal has, and with send it also
// removes them there.
func (o *kittyOutput) deleteUpload(u *kittyUpload, send bool) {
	if send && u.id != 0 {
		o.term.Puts(fmt.Sprintf("\x1b_Ga=d,d=I,i=%d,q=2\x1b\\", u.id))
	}
	o.size -= u.size
	u.size, u.id = 0, 0
}

// freeEntry forgets an entry that is not in the list any more.
func (o *kittyOutput) freeEntry(e *kittyEntry) {
	if e.upload.refs > 1 {
		o.removePlaces(e, func(*kittyPlace) bool { return true })
	}
	e.places = nil
	if e.upload.refs--; e.upload.refs == 0 {
		o.deleteUpload(e.upload, true)
		o.uploads = without(o.uploads, e.upload)
	}
}

func (o *kittyOutput) free(send bool) {
	for _, u := range o.uploads {
		o.deleteUpload(u, send)
	}
	*o = kittyOutput{Output: o.Output}
}

// freeStale forgets the images that the server does not have any more.
func (o *kittyOutput) freeStale() {
	o.entries = slices.DeleteFunc(o.entries, func(e *kittyEntry) bool {
		if o.store.images[e.source] == nil {
			o.freeEntry(e)
			o.changed = true
			return true
		}
		if o.store.images[e.id] == nil && len(e.places) > 0 {
			o.removePlaces(e, func(*kittyPlace) bool { return true })
			o.changed = true
		}
		return false
	})
}

// trim removes uploads that do not show, until the terminal has no more than the
// options for the server allow.
func (o *kittyOutput) trim() {
	limits := &o.store.Limits
	count := int64(len(o.entries))
	done := false
	o.entries = slices.DeleteFunc(o.entries, func(e *kittyEntry) bool {
		done = done || count <= limits.TotalCount && o.size <= uint64(limits.TotalSize)
		if done || len(e.places) > 0 {
			return false
		}
		o.freeEntry(e)
		count--
		return true
	})
}

// scale returns the pixels of an upload.
func (u *uploadGeometry) scale(im *image) []byte {
	out := make([]byte, uint64(u.sx)*uint64(u.sy)*4)
	at := 0
	if u.srcW == 0 {
		for y := range u.sy {
			for x := range u.sx {
				p := im.pixel(u.x+x, u.y+y, u.w, u.h)
				at += copy(out[at:], p[:])
			}
		}
		return out
	}
	pixels := im.part()
	for y := range u.sy {
		row := pixels[(uint64(y)+uint64(u.y))*uint64(u.srcH)/uint64(u.dstH)*im.stride:]
		for x := range u.sx {
			i := (uint64(x) + uint64(u.x)) * uint64(u.srcW) / uint64(u.dstW) * 4
			at += copy(out[at:], row[i:i+4])
		}
	}
	return out
}

// send gives the terminal the pixels of an upload. They have the size that they
// have on the screen, so that the terminal does not scale them.
func (o *kittyOutput) send(u *kittyUpload) bool {
	g := &u.geom
	im := o.store.images[g.id]
	if im == nil || g.sx > maxKittySide || g.sy > maxKittySide {
		return false
	}
	data := g.scale(im)
	u.size = uint64(len(data))
	o.size += u.size

	// The bytes are not those of zlib, which differ from one version of it to
	// the next one. The pixels are the same.
	compression := ""
	if packed := compress(data); packed != nil {
		data, compression = packed, "o=z,"
	}

	for u.id == 0 {
		o.lastID++
		u.id = o.lastID
	}
	first := true
	text := make([]byte, base64.StdEncoding.EncodedLen(kittyChunk))
	for len(data) > 0 {
		n := min(len(data), kittyChunk)
		more := 0
		if n < len(data) {
			more = 1
		}
		if first {
			o.term.Puts(fmt.Sprintf("\x1b_Ga=t,f=32,%ss=%d,v=%d,i=%d,q=2,m=%d;", compression, g.sx, g.sy, u.id, more))
		} else {
			o.term.Puts(fmt.Sprintf("\x1b_Gm=%d;", more))
		}
		base64.StdEncoding.Encode(text, data[:n])
		o.term.Putn(text[:base64.StdEncoding.EncodedLen(n)])
		o.term.Puts("\x1b\\")
		data = data[n:]
		first = false
	}
	return true
}

// sendPlace shows a part of an upload on the terminal.
func (o *kittyOutput) sendPlace(e *kittyEntry, p *kittyPlace) {
	u := e.upload
	for p.id == 0 {
		u.lastPlace++
		p.id = u.lastPlace
	}
	o.term.MoveTo(p.x, p.y)
	o.term.Puts(fmt.Sprintf("\x1b_Ga=p,i=%d,p=%d,x=%d,y=%d,w=%d,h=%d,c=%d,r=%d,C=1,q=2\x1b\\",
		u.id, p.id, p.srcX, p.srcY, uint32(p.sx)*e.cw, uint32(p.sy)*e.ch, p.sx, p.sy))
}

func (e *kittyEntry) overlaps(o *kittyEntry) bool {
	return slices.ContainsFunc(e.places, func(a *kittyPlace) bool {
		return slices.ContainsFunc(o.places, a.overlaps)
	})
}

// markReplaced finds the images that the terminal must get again. A terminal
// draws the image with the higher number above the other one, so the numbers of
// images that overlap must have the order of the entries.
func (o *kittyOutput) markReplaced() {
	for _, e := range o.entries {
		e.replace = false
	}
	for changed := true; changed; {
		changed = false
		for i, e := range o.entries {
			if len(e.places) == 0 {
				continue
			}
			for _, above := range o.entries[i+1:] {
				if len(above.places) == 0 || e.replace && above.replace || !e.overlaps(above) {
					continue
				}
				if id := e.upload.id; !e.replace && !above.replace && id != 0 && id < above.upload.id {
					continue
				}
				e.replace, above.replace = true, true
				changed = true
			}
		}
	}
}

func (o *kittyOutput) finish() {
	o.freeStale()
	if !o.changed {
		o.trim()
		return
	}
	o.changed = false
	for _, e := range o.entries {
		o.removePlaces(e, func(p *kittyPlace) bool { return p.remove })
	}

	// Each image that the terminal gets again has an upload of its own.
	o.markReplaced()
	for _, e := range o.entries {
		if !e.replace {
			continue
		}
		for _, p := range slices.Backward(e.places) {
			o.deletePlace(e, p)
		}
		u := e.upload
		if u.refs == 1 {
			o.deleteUpload(u, true)
			continue
		}
		u.refs--
		e.upload = &kittyUpload{geom: u.geom, refs: 1}
		o.uploads = append(o.uploads, e.upload)
	}

	for _, e := range o.entries {
		if len(e.places) == 0 || e.upload.id == 0 && !o.send(e.upload) {
			continue
		}
		for _, p := range slices.Backward(e.places) {
			if p.id == 0 {
				o.sendPlace(e, p)
			}
		}
	}
	o.trim()
}

// compress returns the zlib stream of data, or nil when it is not smaller than
// data. The fastest level of Go stores data without repeated parts as it is,
// where zlib still gives frequent bytes a short code. HuffmanOnly does that.
func compress(data []byte) []byte {
	for _, level := range []int{zlib.BestSpeed, zlib.HuffmanOnly} {
		var b bytes.Buffer
		z, err := zlib.NewWriterLevel(&b, level)
		if err != nil {
			return nil
		}
		if _, err = z.Write(data); err == nil && z.Close() == nil && b.Len() < len(data) {
			return b.Bytes()
		}
	}
	return nil
}
