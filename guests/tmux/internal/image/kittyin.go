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

// This file translates image-kitty.c of tmux (D107): the input.

package image

import (
	"bytes"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/guests/tmux/internal/colour"
)

// The answers to a program.
const (
	replyOK           = "OK"
	replyInvalid      = "EINVAL"
	replyNotSupported = "ENOTSUP"
	replyNoImage      = "ENOENT"
)

// kittyControl is the keys and values of a sequence.
type kittyControl struct {
	action, medium, compression, remove byte

	format, dataSize                               uint32
	width, height                                  uint32
	sourceX, sourceY, sourceW, sourceH             uint32
	offsetX, offsetY, columns, rows                uint32
	imageID, imageNumber, placementID, quiet, more uint32
	noCursor                                       uint32
}

func newKittyControl() kittyControl {
	return kittyControl{action: 't', format: 32, medium: 'd', compression: 'o', remove: 'a'}
}

// number returns where the value of a key with a number goes.
func (c *kittyControl) number(key byte) *uint32 {
	switch key {
	case 'f':
		return &c.format
	case 's':
		return &c.width
	case 'v':
		return &c.height
	case 'i':
		return &c.imageID
	case 'I':
		return &c.imageNumber
	case 'p':
		return &c.placementID
	case 'q':
		return &c.quiet
	case 'm':
		return &c.more
	case 'S':
		return &c.dataSize
	case 'x':
		return &c.sourceX
	case 'y':
		return &c.sourceY
	case 'w':
		return &c.sourceW
	case 'h':
		return &c.sourceH
	case 'X':
		return &c.offsetX
	case 'Y':
		return &c.offsetY
	case 'c':
		return &c.columns
	case 'r':
		return &c.rows
	case 'C':
		return &c.noCursor
	}
	return nil
}

// letter returns where the value of a key with a letter goes.
func (c *kittyControl) letter(key byte) *byte {
	switch key {
	case 'a':
		return &c.action
	case 't':
		return &c.medium
	case 'o':
		return &c.compression
	case 'd':
		return &c.remove
	}
	return nil
}

// parseNumber reads a number as strtonum does: spaces and a sign can come first.
func parseNumber(s string, low, high int64) (int64, bool) {
	s = strings.TrimLeft(s, " \t\n\v\f\r")
	n, err := strconv.ParseInt(s, 10, 64)
	return n, err == nil && n >= low && n <= high
}

// parse reads the control data. A key that is not known has no effect. After a
// fault it goes on, because the answer needs the other keys, and it returns the
// answer for the first fault, or an empty string.
func (c *kittyControl) parse(data []byte) (fault string) {
	fail := func(m string) {
		if fault == "" {
			fault = m
		}
	}
	// The data is a string in C.
	if i := bytes.IndexByte(data, 0); i >= 0 {
		data = data[:i]
	}
	for more := true; more; {
		var item []byte
		item, data, more = bytes.Cut(data, []byte(","))
		if len(item) == 0 {
			if more {
				fail(replyInvalid)
			}
			continue
		}
		if len(item) < 3 || item[1] != '=' {
			fail(replyInvalid)
			continue
		}
		key, value := item[0], string(item[2:])

		if p := c.letter(key); p != nil {
			if len(value) != 1 {
				fail(replyInvalid)
				continue
			}
			*p = value[0]
			continue
		}
		if p := c.number(key); p != nil {
			n, ok := parseNumber(value, 0, math.MaxUint32)
			if !ok {
				fail(replyInvalid)
				continue
			}
			*p = uint32(n)
			continue
		}
		switch key {
		case 'z':
			// An image is always above the text.
			if n, ok := parseNumber(value, math.MinInt32, math.MaxInt32); !ok {
				fail(replyInvalid)
			} else if n != 0 {
				fail(replyNotSupported)
			}
		case 'U', 'P', 'Q', 'H', 'V':
			if n, ok := parseNumber(value, math.MinInt32, math.MaxUint32); !ok || n != 0 {
				fail(replyNotSupported)
			}
		}
	}
	return fault
}

// kittyPlacement is the number that a program gave to a placement, or 0, and the
// image of the placement.
type kittyPlacement struct{ kittyID, id uint32 }

// kittyImage is the number that a program gave to an image. The Input has a
// reference to the image.
type kittyImage struct {
	kittyID    uint32
	image      *image
	placements []kittyPlacement
}

// Input is the state of the graphics protocol of Kitty for one parser of the
// output of a program: the images that the program sent, and one image of which
// only a part arrived.
type Input struct {
	store   *Store
	control kittyControl
	data    []byte
	// images holds the newest one first.
	images []*kittyImage
}

// NewInput returns the state for a new parser. Close it when the parser goes
// away.
func (s *Store) NewInput() *Input {
	in := &Input{store: s}
	s.inputs = append(s.inputs, in)
	return in
}

// Close forgets the images of the program. The placements in a grid keep theirs.
func (in *Input) Close() {
	in.store.inputs = without(in.store.inputs, in)
	for _, m := range in.images {
		m.image.release()
	}
	in.images, in.data = nil, nil
}

// remove takes an image away from the program, because the Store needs room.
func (in *Input) remove(im *image) {
	in.images = slices.DeleteFunc(in.images, func(m *kittyImage) bool {
		if m.image == im {
			im.release()
			return true
		}
		m.placements = slices.DeleteFunc(m.placements, func(p kittyPlacement) bool { return p.id == im.id })
		return false
	})
}

func (in *Input) find(kittyID uint32) *kittyImage {
	for _, m := range in.images {
		if m.kittyID == kittyID {
			return m
		}
	}
	return nil
}

// name gives the number kittyID to an image, and removes the older image with it.
// It returns nil for the number 0.
func (in *Input) name(w Screen, kittyID uint32, im *image) *kittyImage {
	if kittyID == 0 {
		return nil
	}
	m := in.find(kittyID)
	if m == nil {
		m = &kittyImage{kittyID: kittyID}
		in.images = slices.Insert(in.images, 0, m)
	} else {
		im.order = m.image.order
		for _, p := range m.placements {
			clearImage(w, p.id)
		}
		m.placements = nil
		m.image.release()
	}
	im.refs++
	m.image = im
	return m
}

// namePlacement records the image im for a new placement of m. A placement with
// the same number goes away.
func (in *Input) namePlacement(w Screen, m *kittyImage, kittyID uint32, im *image) {
	if m == nil {
		return
	}
	for i := 0; i < len(m.placements); {
		p := &m.placements[i]
		if in.store.images[p.id] == nil {
			m.placements = slices.Delete(m.placements, i, i+1)
			continue
		}
		if kittyID != 0 && p.kittyID == kittyID {
			clearImage(w, p.id)
			p.id = im.id
			return
		}
		i++
	}
	m.placements = append(m.placements, kittyPlacement{kittyID, im.id})
}

// prune forgets the placements that are in neither of the two grids, and returns
// how many.
func (m *kittyImage) prune(g, saved *placements) int {
	n := len(m.placements)
	m.placements = slices.DeleteFunc(m.placements, func(p kittyPlacement) bool { return !g.has(p.id) && !saved.has(p.id) })
	return n - len(m.placements)
}

// removeImages does the action d.
func (in *Input) removeImages(w Screen) {
	c := &in.control
	how := c.remove
	// A capital letter also removes the pixels.
	release := how >= 'A' && how <= 'Z'
	if release {
		how += 'a' - 'A'
	}
	shown, saved := placementsOf(w.Grid()), placementsOf(w.SavedGrid())
	for _, m := range in.images {
		m.prune(shown, saved)
	}
	if how == 'a' {
		shown.clearVisible(kindKitty)
	}
	in.images = slices.DeleteFunc(in.images, func(m *kittyImage) bool {
		removed := 0
		if how == 'i' {
			if m.kittyID != c.imageID {
				return false
			}
			for _, p := range m.placements {
				if c.placementID == 0 || p.kittyID == c.placementID {
					removed += shown.clear(p.id)
				}
			}
			if c.placementID == 0 {
				removed++
			}
		}
		removed += m.prune(shown, saved)
		if !release || removed == 0 || len(m.placements) > 0 {
			return false
		}
		m.image.release()
		return true
	})
	w.Redraw()
}

// addData decodes a part of the data and keeps it.
func (in *Input) addData(data []byte) bool {
	limit := uint64(in.store.Limits.Size)
	if uint64(len(data)) > limit || uint64(len(in.data)) > limit {
		return false
	}
	d, ok := decodeBase64(data, limit)
	if !ok || uint64(len(d)) > limit-uint64(len(in.data)) {
		return false
	}
	in.data = append(in.data, d...)
	return true
}

// reply returns the answer m to the program, or an empty string if it wants none.
func (c *kittyControl) reply(m string) string {
	ok := m == replyOK
	if c.quiet >= 2 || ok && (c.quiet == 1 || c.action == 'd') {
		return ""
	}
	if c.imageID == 0 && c.imageNumber == 0 && c.action != 'q' {
		return ""
	}
	s := "\x1b_G"
	if c.imageID != 0 || c.imageNumber == 0 {
		s += fmt.Sprintf("i=%d", c.imageID)
		if c.imageNumber != 0 {
			s += ","
		}
	}
	if c.imageNumber != 0 {
		s += fmt.Sprintf("I=%d", c.imageNumber)
	}
	if c.placementID != 0 {
		s += fmt.Sprintf(",p=%d", c.placementID)
	}
	return s + ";" + m + "\x1b\\"
}

// place returns a new image that shows a part of src as the control data says, or
// nil.
func (c *kittyControl) place(src *image, cell CellSize) *image {
	sg := &src.geom
	if c.sourceX >= sg.srcW || c.sourceY >= sg.srcH {
		return nil
	}
	g := geometry{srcX: c.sourceX, srcY: c.sourceY, srcW: sg.srcW - c.sourceX, srcH: sg.srcH - c.sourceY}
	if c.sourceW != 0 {
		g.srcW = min(g.srcW, c.sourceW)
	}
	if c.sourceH != 0 {
		g.srcH = min(g.srcH, c.sourceH)
	}

	// An offset stays in the first cell.
	cw, ch := cell.orDefault()
	g.xoff, g.yoff = min(c.offsetX, cw-1), min(c.offsetY, ch-1)

	// width and height are what the cells leave for the picture.
	g.sx, g.sy = c.columns, c.rows
	width := float64(float64(g.sx)*float64(cw)) - float64(g.xoff)
	height := float64(float64(g.sy)*float64(ch)) - float64(g.yoff)
	srcW, srcH := float64(g.srcW), float64(g.srcH)
	switch {
	case g.sx == 0 && g.sy == 0:
		g.scaledW, g.scaledH = srcW, srcH
		if g.xoff > math.MaxUint32-g.srcW || g.yoff > math.MaxUint32-g.srcH {
			return nil
		}
		g.sx, g.sy = sizeInCells(g.srcW+g.xoff, g.srcH+g.yoff, cw, ch)
	case g.sy == 0:
		g.scaledW = width
		g.scaledH = srcH * width / srcW
		size := math.Ceil((g.scaledH + float64(g.yoff)) / float64(ch))
		if size > math.MaxUint16 {
			return nil
		}
		g.sy = uint32(size)
	case g.sx == 0:
		g.scaledH = height
		g.scaledW = srcW * height / srcH
		size := math.Ceil((g.scaledW + float64(g.xoff)) / float64(cw))
		if size > math.MaxUint16 {
			return nil
		}
		g.sx = uint32(size)
	default:
		g.scaledW, g.scaledH = width, height
	}
	if g.sx > math.MaxUint16 || g.sy > math.MaxUint16 || uint64(g.sx*g.sy) > uint64(src.store.Limits.Size) {
		return nil
	}

	// The cells of the program can have another size than those of a client.
	canvasW, canvasH := uint64(g.sx)*uint64(cw), uint64(g.sy)*uint64(ch)
	if canvasW > math.MaxUint32 || canvasH > math.MaxUint32 {
		return nil
	}
	g.canvasW, g.canvasH = uint32(canvasW), uint32(canvasH)
	return src.store.create(src.kind, src, g, src.stride, src.pixels)
}

// decode makes an image of the data that arrived, or returns nil.
func (in *Input) decode(cell CellSize) *image {
	c := &in.control
	compressed := c.compression == 'z'
	if !compressed && c.compression != 'o' {
		return nil
	}
	limit := uint64(in.store.Limits.Size)
	var pixels []byte
	switch c.format {
	case 24, 32:
		pixels = decodeRaw(in.data, limit, c.format, c.width, c.height, compressed)
	case 100:
		var w, h uint32
		if pixels, w, h = decodePNG(in.data, limit, compressed, c.dataSize); pixels != nil {
			c.width, c.height = w, h
		}
	}
	if pixels == nil {
		return nil
	}
	cw, ch := cell.orDefault()
	sx, sy := sizeInCells(c.width, c.height, cw, ch)
	canvasW, canvasH := uint64(sx)*uint64(cw), uint64(sy)*uint64(ch)
	if canvasW > math.MaxUint32 || canvasH > math.MaxUint32 {
		return nil
	}
	return in.store.create(kindKitty, nil, geometry{
		srcW: c.width, srcH: c.height, scaledW: float64(c.width), scaledH: float64(c.height),
		canvasW: uint32(canvasW), canvasH: uint32(canvasH), sx: sx, sy: sy,
	}, uint64(c.width)*4, pixels)
}

// Parse does what a sequence of the graphics protocol asks for, on the screen of
// w. data is the text of the APC and starts with G. cell is the size of a cell in
// the window, and bg the background for lines that scroll in. The result is the
// answer for the program, which can be empty.
func (in *Input) Parse(w Screen, data []byte, cell CellSize, bg colour.Colour) (reply string) {
	if len(data) == 0 {
		return ""
	}
	control, payload, _ := bytes.Cut(data[1:], []byte(";"))

	if in.control.more != 0 {
		// The action d stops an image that did not arrive in full.
		c := newKittyControl()
		if c.parse(control); c.action == 'd' {
			in.data = nil
			in.control.more = 0
		}
	}
	if in.control.more == 0 {
		in.control = newKittyControl()
	}
	in.control.more = 0

	reply, done := in.run(w, control, payload, cell, bg)
	if !done {
		return ""
	}
	in.data = nil
	in.control.more = 0
	return in.control.reply(reply)
}

// run does the work of Parse. It returns the text of the answer. done is false
// when more data must arrive.
func (in *Input) run(w Screen, control, payload []byte, cell CellSize, bg colour.Colour) (answer string, done bool) {
	c := &in.control
	if fault := c.parse(control); fault != "" {
		return fault, true
	}
	if c.imageID == 0 && c.imageNumber == 0 {
		c.placementID = 0
	}
	switch {
	case c.imageNumber != 0 && c.imageID != 0:
		return replyInvalid, true
	case c.imageNumber != 0, c.medium != 'd':
		return replyNotSupported, true
	}
	switch c.action {
	case 't', 'T', 'q', 'p':
	case 'd':
		switch c.remove {
		case 'a', 'A', 'i', 'I':
			in.removeImages(w)
			return replyOK, true
		}
		return replyNotSupported, true
	default:
		return replyNotSupported, true
	}

	if len(payload) > 0 && !in.addData(payload) {
		return replyInvalid, true
	}
	if c.more != 0 {
		return "", false
	}

	var src, im *image
	var named *kittyImage
	if c.action == 'p' {
		if named = in.find(c.imageID); named == nil {
			return replyNoImage, true
		}
		src = named.image
		src.refs++
	} else if src = in.decode(cell); src == nil {
		return replyInvalid, true
	}
	defer src.release()

	if c.action == 'p' || c.action == 'T' {
		if im = c.place(src, cell); im == nil {
			return replyInvalid, true
		}
		defer im.release()
	}
	if c.action == 't' || c.action == 'T' {
		named = in.name(w, c.imageID, src)
	}
	if im != nil {
		im.order = src.order
		in.namePlacement(w, named, c.placementID, im)
		in.store.write(w, im, bg, c.noCursor != 0)
	}
	return replyOK, true
}
