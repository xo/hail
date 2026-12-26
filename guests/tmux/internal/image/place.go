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

// This file translates image-grid.c of tmux (D107): the places of images in a
// grid.

package image

import (
	"container/list"
	"slices"

	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/grid"
)

// span is a run of cells of an image in one line of a grid. srcX and srcY are
// the first cell of it in the image.
type span struct {
	x, n       int
	srcX, srcY int

	line  *line
	place *placement
	// inPlace is the element of place.spans.
	inPlace *list.Element
}

// line is the images of one line of a grid. It is the value of the field Images
// of the line.
type line struct {
	// spans is in the order in which they are drawn.
	spans []*span
	// inRegion marks the lines of a scroll region while MarkScroll works.
	inRegion bool
}

// Empty reports whether no image is left (image_grid_line_has_images).
func (l *line) Empty() bool {
	return len(l.spans) == 0
}

// imagesOf returns the images of a line, or nil.
func imagesOf(l *grid.Line) *line {
	if l == nil {
		return nil
	}
	images, _ := l.Images.(*line)
	return images
}

// needImages is imagesOf, but it makes what is not there.
func needImages(l *grid.Line) *line {
	images := imagesOf(l)
	if images == nil {
		images = &line{}
		l.Images = images
	}
	return images
}

// scrollState says what a scroll does with a placement.
type scrollState uint8

const (
	scrollFixed scrollState = iota
	scrollMoves
	scrollUnknown
)

// placement is one place of an image in a grid. It can go over many lines.
type placement struct {
	grid  *placements
	image *image
	// index is the order in which the placements were made.
	index uint64
	// spans holds each *span, in the order in which they were added.
	spans *list.List

	// x is the first column, and recoverFrom the number of columns that fitted
	// in the grid, or 0 when the rest cannot come back.
	x, recoverFrom int
	scroll         scrollState
}

// placements is the images of a grid. It is the value of the field Images of
// the grid.
type placements struct {
	store *Store
	grid  *grid.Grid
	list  []*placement
}

func placementsOf(g *grid.Grid) *placements {
	if g == nil {
		return nil
	}
	p, _ := g.Images.(*placements)
	return p
}

// needPlacements is placementsOf, but it makes what is not there.
func (s *Store) needPlacements(g *grid.Grid) *placements {
	p := placementsOf(g)
	if p == nil {
		p = &placements{store: s, grid: g}
		g.Images = p
		s.grids = append(s.grids, p)
	}
	return p
}

// place adds a placement without spans to g.
func (s *Store) place(g *grid.Grid, im *image) *placement {
	p := s.needPlacements(g)
	s.lastIndex++
	pl := &placement{grid: p, image: im, index: s.lastIndex, spans: list.New()}
	p.list = append(p.list, pl)
	im.refs++
	im.touch()
	return pl
}

// after reports whether p is drawn after o.
func (p *placement) after(o *placement) bool {
	if p.image.order != o.image.order {
		return p.image.order > o.image.order
	}
	return p.index > o.index
}

// insert puts a span into the line, in the order of drawing.
func (l *line) insert(s *span) {
	s.line = l
	i := slices.IndexFunc(l.spans, func(at *span) bool {
		return at.place.after(s.place) || at.place == s.place && s.x < at.x
	})
	if i < 0 {
		i = len(l.spans)
	}
	l.spans = slices.Insert(l.spans, i, s)
}

// add puts n cells of an image into the line.
func (p *placement) add(l *line, x, n, srcX, srcY int) {
	if n == 0 {
		return
	}
	s := &span{x: x, n: n, srcX: srcX, srcY: srcY, place: p}
	l.insert(s)
	s.inPlace = p.spans.PushBack(s)
}

// detach takes the span out of its line and its placement.
func (s *span) detach() {
	s.line.spans = without(s.line.spans, s)
	s.place.spans.Remove(s.inPlace)
}

// prune removes the placements that have no span.
func (p *placements) prune() {
	if p == nil {
		return
	}
	p.list = slices.DeleteFunc(p.list, func(pl *placement) bool {
		if pl.spans.Len() != 0 {
			return false
		}
		pl.image.release()
		return true
	})
}

// removeIf removes the placements for which f is true, and returns how many.
func (p *placements) removeIf(f func(*placement) bool) int {
	if p == nil {
		return 0
	}
	n := len(p.list)
	p.list = slices.DeleteFunc(p.list, func(pl *placement) bool {
		if !f(pl) {
			return false
		}
		for e := pl.spans.Front(); e != nil; e = e.Next() {
			s := e.Value.(*span)
			s.line.spans = without(s.line.spans, s)
		}
		pl.spans.Init()
		pl.image.release()
		return true
	})
	return n - len(p.list)
}

// removePlacements removes every placement of an image.
func (s *Store) removePlacements(im *image) {
	for _, p := range s.grids {
		p.removeIf(func(pl *placement) bool { return pl.image == im })
	}
}

// clear removes the placements of the image with this ID.
func (p *placements) clear(id uint32) int {
	return p.removeIf(func(pl *placement) bool { return pl.image.id == id })
}

// clearVisible removes each placement of a kind that shows on the screen, also
// the part of it in the history.
func (p *placements) clearVisible(k kind) {
	p.removeIf(func(pl *placement) bool { return pl.image.kind == k && pl.isVisible() })
}

func (p *placement) isVisible() bool {
	g := p.grid.grid
	for y := g.HSize; y < g.Rows(); y++ {
		if l := imagesOf(g.Line(y)); l != nil {
			if slices.ContainsFunc(l.spans, func(s *span) bool { return s.place == p && s.x < g.SX }) {
				return true
			}
		}
	}
	return false
}

// has reports whether the grid has a placement of the image with this ID.
func (p *placements) has(id uint32) bool {
	return p != nil && slices.ContainsFunc(p.list, func(pl *placement) bool { return pl.image.id == id })
}

// cut removes the columns from x up to end from the span.
func (s *span) cut(x, end int) {
	last := s.x + s.n
	switch {
	case last <= x || s.x >= end:
	case s.x < x && last > end:
		s.n = x - s.x
		s.place.add(s.line, end, last-end, s.srcX+end-s.x, s.srcY)
	case s.x < x:
		s.n = x - s.x
	case last > end:
		s.srcX += end - s.x
		s.n = last - end
		s.x = end
	default:
		s.detach()
	}
}

// each calls f for each span. f can cut the span.
func (l *line) each(f func(*span)) {
	for i := 0; i < len(l.spans); {
		s := l.spans[i]
		f(s)
		if i < len(l.spans) && l.spans[i] == s {
			i++
		}
	}
}

// overwrite cuts n columns from x out of the images that text replaces. A
// program removes an image of Kitty itself.
func (l *line) overwrite(x, n int) {
	if l == nil || n == 0 {
		return
	}
	l.each(func(s *span) {
		if s.place.image.kind != kindKitty {
			s.cut(x, x+n)
		}
	})
}

// clip returns the rows from y that the grid has, at most n.
func clip(g *grid.Grid, y, n int) int {
	if y < 0 || n <= 0 {
		return 0
	}
	return max(min(n, g.Rows()-y), 0)
}

// Overwrite removes what a write or an erase covers (image_grid_overwrite).
func (p *placements) Overwrite(x, y, sx, sy int) {
	if sx <= 0 || clip(p.grid, y, sy) == 0 {
		return
	}
	for i := range clip(p.grid, y, sy) {
		imagesOf(p.grid.Line(y+i)).overwrite(x, sx)
	}
	p.prune()
}

// FreeLine removes the images of a line that goes away (image_grid_free_line).
func (p *placements) FreeLine(l *grid.Line) {
	images := imagesOf(l)
	if images == nil {
		return
	}
	for _, s := range images.spans {
		s.place.spans.Remove(s.inPlace)
	}
	images.spans = nil
	p.prune()
}

// Free releases what is left when the grid goes away (image_grid_free).
func (p *placements) Free() {
	p.prune()
	p.store.grids = without(p.store.grids, p)
}

// MoveCells moves the parts of images over n cells from x to dx in the line y
// (image_grid_move_cells).
func (p *placements) MoveCells(dx, x, y, n int) {
	l := imagesOf(p.grid.Line(y))
	if n <= 0 || x == dx || l == nil {
		return
	}
	var moves []span
	for _, s := range l.spans {
		start, end := max(s.x, x), min(s.x+s.n, x+n)
		if start >= end || s.place.image.kind == kindKitty {
			continue
		}
		moves = append(moves, span{x: dx + start - x, n: end - start, srcX: s.srcX + start - s.x, srcY: s.srcY, place: s.place})
		s.place.recoverFrom = 0
	}
	l.overwrite(x, n)
	l.overwrite(dx, n)
	for _, m := range moves {
		m.place.add(l, m.x, m.n, m.srcX, m.srcY)
	}
	p.prune()
}

// MarkScroll gets the images ready for a scroll of the lines from upper to lower.
// It reports whether the area must be drawn again and cannot scroll, because an
// image of Kitty is only partly in it and stays (image_grid_mark_scroll).
func (p *placements) MarkScroll(upper, lower int) bool {
	g := p.grid
	var lines []*line
	for y := upper; y <= lower; y++ {
		l := imagesOf(g.Line(y))
		if l == nil {
			continue
		}
		lines = append(lines, l)
		l.inRegion = true
		for _, s := range l.spans {
			s.place.scroll = scrollUnknown
		}
	}

	whole := upper == g.HSize && lower == g.Rows()-1
	redraw := false
	for _, l := range lines {
		for _, s := range l.spans {
			pl := s.place
			if pl.scroll != scrollUnknown {
				continue
			}
			pl.scroll = scrollMoves
			if !whole && pl.leavesRegion() {
				pl.scroll = scrollFixed
				redraw = redraw || pl.image.kind == kindKitty
			}
		}
	}
	for _, l := range lines {
		l.inRegion = false
	}
	return redraw
}

// leavesRegion reports whether a part of p is in a line without the mark.
func (p *placement) leavesRegion() bool {
	for e := p.spans.Front(); e != nil; e = e.Next() {
		if !e.Value.(*span).line.inRegion {
			return true
		}
	}
	return false
}

// moveTo moves the images of l to the line dst, or removes them when dst is nil.
// An image of Kitty only moves with a scroll.
func (l *line) moveTo(dst *grid.Line, scroll bool) {
	if l == nil {
		return
	}
	l.each(func(s *span) {
		switch {
		case s.place.image.kind == kindKitty && (!scroll || s.place.scroll == scrollFixed):
		case dst == nil:
			s.detach()
		default:
			l.spans = without(l.spans, s)
			needImages(dst).insert(s)
		}
	})
}

// movable reports whether the grid can move n lines from y to dy.
func (p *placements) movable(dy, y, n int) bool {
	rows := p.grid.Rows()
	return n > 0 && dy != y && dy >= 0 && y >= 0 && n <= rows-dy && n <= rows-y
}

// moveLines moves the images of n lines from y to dy.
func (p *placements) moveLines(dy, y, n int, scroll bool) {
	if !p.movable(dy, y, n) {
		return
	}
	if scroll {
		p.MarkScroll(min(dy, y), max(dy, y)+n-1)
	}
	for i := dy; i < dy+n; i++ {
		if i < y || i >= y+n {
			imagesOf(p.grid.Line(i)).moveTo(nil, scroll)
		}
	}
	for i := range n {
		if dy > y {
			i = n - 1 - i
		}
		imagesOf(p.grid.Line(y+i)).moveTo(p.grid.Line(dy+i), scroll)
	}
	p.prune()
}

// SaveLines takes the images away from the lines that a scroll is about to move
// by n lines from y to dy (image_grid_save_lines). The result puts them back at
// their new places (image_grid_restore_lines), and can be nil.
func (p *placements) SaveLines(dy, y, n int, scroll bool) (restore func()) {
	if !p.movable(dy, y, n) {
		return nil
	}
	upper, lower := min(dy, y), max(dy, y)+n-1
	saved := make([]grid.LineImages, 0, lower-upper+1)
	found := false
	for i := upper; i <= lower; i++ {
		images := p.grid.Line(i).Images
		saved = append(saved, images)
		found = found || images != nil
	}
	if !found {
		return nil
	}
	for i := range saved {
		p.grid.Line(upper + i).Images = nil
	}
	history := p.grid.HSize
	return func() {
		// The history can have a new line.
		added := p.grid.HSize - history
		for i := range saved {
			p.grid.Line(upper + added + i).Images = saved[i]
		}
		if added != 0 {
			p.moveLines(history, dy+added, 1, false)
		}
		p.moveLines(dy+added, y+added, n, scroll)
	}
}

// copier copies placements to another grid. Each one becomes one placement there.
type copier struct {
	dst  *grid.Grid
	made map[*placement]*placement
}

func (c *copier) copy(p *placement) *placement {
	if made := c.made[p]; made != nil {
		return made
	}
	made := p.grid.store.place(c.dst, p.image)
	made.index, made.x, made.recoverFrom = p.index, p.x, p.recoverFrom
	if c.made == nil {
		c.made = map[*placement]*placement{}
	}
	c.made[p] = made
	return made
}

// DuplicateLines copies the images of n lines from y to the line dy of dst, which
// can have a nil Images (image_grid_duplicate_lines).
func (p *placements) DuplicateLines(dst *grid.Grid, dy, y, n int) {
	c := copier{dst: dst}
	for i := range n {
		from := imagesOf(p.grid.Line(y + i))
		if from == nil {
			continue
		}
		// A line that had images stays one, also without a placement.
		p.store.needPlacements(dst)
		to := needImages(dst.Line(dy + i))
		for _, s := range from.spans {
			c.copy(s.place).add(to, s.x, s.n, s.srcX, s.srcY)
		}
	}
}

// CopyArea copies the images of an area of src to dx, dy of another grid
// (image_grid_copy_area). The rows count from the start of the history.
func CopyArea(dst *grid.Grid, dx, dy int, src *grid.Grid, x, y, sx, sy int) {
	p := placementsOf(src)
	if p == nil || dst == src || sx <= 0 {
		return
	}
	c := copier{dst: dst}
	for i := range min(clip(dst, dy, sy), clip(src, y, sy)) {
		from := imagesOf(src.Line(y + i))
		if from == nil {
			continue
		}
		for _, s := range from.spans {
			start, end := max(s.x, x), min(s.x+s.n, x+sx)
			if start >= end {
				continue
			}
			pl := c.copy(s.place)
			pl.recoverFrom = 0
			pl.add(needImages(dst.Line(dy+i)), dx+start-x, end-start, s.srcX+start-s.x, s.srcY)
		}
	}
}

// HasImages reports whether the grid has an image (image_grid_has_images).
func (p *placements) HasImages() bool {
	return len(p.list) > 0
}

// AreaHasImages reports whether an image is in an area
// (image_grid_area_has_images).
func (p *placements) AreaHasImages(x, y, sx, sy int) bool {
	if sx <= 0 {
		return false
	}
	for i := range clip(p.grid, y, sy) {
		if l := imagesOf(p.grid.Line(y + i)); l != nil {
			if slices.ContainsFunc(l.spans, func(s *span) bool { return s.x < x+sx && s.x+s.n > x }) {
				return true
			}
		}
	}
	return false
}

// AreaHasImages reports whether an image is in an area of g. The rows count from
// the start of the history.
func AreaHasImages(g *grid.Grid, x, y, sx, sy int) bool {
	p := placementsOf(g)
	return p != nil && p.AreaHasImages(x, y, sx, sy)
}

// Covered reports whether an image shows in the cell x of the row y, which counts
// from the start of the history (image_grid_get_at).
func Covered(g *grid.Grid, x, y int) bool {
	im, _, _, _ := at(g, x, y)
	return im != nil
}

// at returns the image of a cell, and the cell of the image that shows there. im
// is nil when there is none, and hasLine then says whether the line has or had
// images.
func at(g *grid.Grid, x, y int) (im *image, srcX, srcY uint32, hasLine bool) {
	if y >= g.Rows() {
		return nil, 0, 0, false
	}
	l := imagesOf(g.Line(y))
	if l == nil {
		return nil, 0, 0, false
	}
	for i := len(l.spans) - 1; i >= 0; i-- {
		s := l.spans[i]
		if x < s.x || x >= s.x+s.n {
			continue
		}
		im, srcX, srcY = s.place.image, uint32(s.srcX+x-s.x), uint32(s.srcY)
		if im.isVisible(srcX, srcY) {
			im.touch()
			return im, srcX, srcY, true
		}
	}
	return nil, 0, 0, true
}

// isVisible reports whether a pixel of the cell x, y of the image shows.
func (im *image) isVisible(x, y uint32) bool {
	px, py, pw, ph := im.geom.cell(x, y)
	if pw == 0 || ph == 0 {
		return false
	}
	pixels := im.part()
	for yy := uint64(py); yy < uint64(py+ph); yy++ {
		row := pixels[yy*im.stride:]
		for xx := px; xx < px+pw; xx++ {
			if row[xx*4+3] != 0 {
				return true
			}
		}
	}
	return false
}

// covers reports whether the cell x, y of im hides all of the cell ox, oy of old.
func (im *image) covers(x, y uint32, old *image, ox, oy uint32) bool {
	g, o := &im.geom, &old.geom
	if g.canvasW/g.sx != o.canvasW/o.sx || g.canvasH/g.sy != o.canvasH/o.sy {
		return false
	}
	npx, npy, nw, nh := g.cell(x, y)
	opx, opy, ow, oh := o.cell(ox, oy)
	alpha := func(im *image, x, y uint32) byte {
		return im.part()[uint64(y)*im.stride+uint64(x)*4+3]
	}
	for yy := range oh {
		for xx := range ow {
			if alpha(old, opx+xx, opy+yy) == 0 {
				continue
			}
			if yy >= nh || xx >= nw || alpha(im, npx+xx, npy+yy) != 255 {
				return false
			}
		}
	}
	return true
}

// cover removes the cells of older SIXEL images that the cell srcX, srcY of p
// hides in the column x.
func (p *placement) cover(l *line, x int, srcX, srcY uint32) {
	l.each(func(s *span) {
		old := s.place
		if old == p || old.image.kind != kindSIXEL || x < s.x || x >= s.x+s.n {
			return
		}
		if p.image.covers(srcX, srcY, old.image, uint32(s.srcX+x-s.x), uint32(s.srcY)) {
			s.cut(x, x+1)
		}
	})
}

// addRow puts the columns from up to end of the row srcY of the image into a
// line. The first column of the image is at x. A SIXEL has no span where nothing
// shows, and with replace it removes the older ones that it hides.
func (p *placement) addRow(l *line, x, srcY, from, end int, replace bool) {
	if p.image.kind == kindKitty {
		p.add(l, x+from, end-from, from, srcY)
		return
	}
	for from < end {
		n := 0
		for from+n < end && p.image.isVisible(uint32(from+n), uint32(srcY)) {
			n++
		}
		if n == 0 {
			from++
			continue
		}
		if replace {
			for i := from; i < from+n; i++ {
				p.cover(l, x+i, uint32(i), uint32(srcY))
			}
		}
		p.add(l, x+from, n, from, srcY)
		from += n
	}
}

// ResizeWidth shows the columns of images that did not fit before, after the grid
// got sx columns (image_grid_resize_width).
func ResizeWidth(g *grid.Grid, sx int) {
	p := placementsOf(g)
	if p == nil {
		return
	}
	type row struct {
		line *line
		srcY int
	}
	for _, pl := range p.list {
		from := pl.recoverFrom
		if from == 0 || pl.x >= sx {
			continue
		}
		width := int(pl.image.geom.sx)
		to := min(sx-pl.x, width)
		if to <= from {
			continue
		}

		var rows []row
		seen := map[*line]bool{}
		for e := pl.spans.Front(); e != nil; e = e.Next() {
			if s := e.Value.(*span); !seen[s.line] {
				seen[s.line] = true
				rows = append(rows, row{s.line, s.srcY})
			}
		}
		for _, r := range rows {
			pl.addRow(r.line, pl.x, r.srcY, from, to, false)
		}
		pl.recoverFrom = to
		if to == width {
			pl.recoverFrom = 0
		}
	}
}

// Screen is the writer of the screen of a pane, for what an image changes there.
// All coordinates count from the top left of the screen.
type Screen interface {
	Cursor

	// Grid returns the grid that the program writes to, and SavedGrid the one
	// under the alternate screen, or nil.
	Grid() *grid.Grid
	SavedGrid() *grid.Grid
	// Damage draws an area again later, if the screen is one of a pane
	// (redraw_damage_window).
	Damage(x, y, sx, sy int)
	// Redraw draws the whole pane again later, if there is one (PANE_REDRAW).
	Redraw()
}

// Cursor is the part of a [Screen] that moves.
type Cursor interface {
	// Flush sends the text that waits (screen_write_flush).
	Flush()
	// Position returns the cursor. The column can be the one after the last.
	Position() (x, y int)
	// Region returns the first and the last row of the scroll region.
	Region() (upper, lower int)
	// ScrollUp moves the scroll region up by n lines (screen_write_scrollup).
	ScrollUp(n int, bg colour.Colour)
	// MoveTo moves the cursor and ignores the origin mode
	// (screen_write_cursormove). A place outside the screen counts as the last
	// one in it, and -1 keeps the column.
	MoveTo(x, y int)
}

// write puts an image at the cursor (image_write).
func (s *Store) write(w Screen, im *image, bg colour.Colour, keepCursor bool) {
	w.Flush()
	g := w.Grid()
	cx, cy := w.Position()
	width, sy := int(im.geom.sx), int(im.geom.sy)
	sx := width
	if cx <= g.SX {
		sx = min(width, g.SX-cx)
	}
	// A line with an image does not wrap when the screen gets narrower, so the
	// cursor can be past the last column. The image is then out of view, and
	// the cursor still moves.
	if sx == 0 {
		return
	}

	// Kitty moves to the last row of the image, and SIXEL to the one after it.
	down := sy
	if im.kind == kindKitty {
		down--
	}
	// top is the first row of the image that is not in the history.
	top := 0
	if keepCursor {
		sy = min(sy, g.SY-cy)
	} else if g.SY-cy <= down {
		lines := down - (g.SY - cy) + 1
		upper, lower := w.Region()
		for left := lines; left > 0; {
			n := min(left, lower-upper+1)
			w.ScrollUp(n, bg)
			left -= n
		}
		top = max(lines-cy, 0)
		w.MoveTo(-1, max(cy-lines, 0))
		_, cy = w.Position()
		sy -= top
		down -= top
	}

	p := s.place(g, im)
	if sx < width {
		p.x, p.recoverFrom = cx, sx
	}
	// The rows that went into the history go there, if it has room.
	above := min(top, g.HSize)
	for y := range above {
		p.addRow(needImages(g.Line(g.HSize-above+y)), cx, top-above+y, 0, sx, true)
	}
	for y := range sy {
		p.addRow(needImages(g.Line(g.HSize+cy+y)), cx, top+y, 0, sx, true)
	}
	p.grid.prune()

	if AreaHasImages(g, cx, g.HSize+cy, sx, sy) {
		w.Damage(cx, cy, sx, sy)
	}
	if !keepCursor {
		x := 0
		if im.kind == kindKitty {
			x = cx + sx
		}
		w.MoveTo(x, cy+down)
	}
}

// clearImage removes the placements of an image from a screen (image_clear).
func clearImage(w Screen, id uint32) {
	placementsOf(w.Grid()).clear(id)
	placementsOf(w.SavedGrid()).clear(id)
	w.Redraw()
}
