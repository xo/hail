/*
 * Copyright (c) 2009 Nicholas Marriott <nicholas.marriott@gmail.com>
 * Copyright (c) 2016 Stephen Kent <smkent@smkent.net>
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

// This file translates the floating panes of layout.c of tmux (D107).

package layout

import (
	"errors"
	"fmt"
	"math"
)

func errNotFloating() error { return errors.New("pane is not floating") }

// ResizeFloatingTo gives a floating pane a size, which counts its border.
func (l *Layout[P]) ResizeFloatingTo(p P, t Type, size int) error {
	c := l.cells[p]
	if !c.IsFloating() {
		return errNotFloating()
	}
	n := uint32(size)
	if l.HasBorder(p) && n >= PaneMinimum+2 {
		n -= 2
	}
	if n < PaneMinimum || n > PaneMaximum {
		return errors.New("size is too big or too small")
	}
	if c.g.size(t) != n {
		c.g.setSize(t, n)
		l.window.Invalidate()
	}
	return nil
}

// ResizeFloating changes the size of a floating pane. With opposite, its left
// or upper border moves.
func (l *Layout[P]) ResizeFloating(p P, t Type, change int, opposite bool) error {
	c := l.cells[p]
	if !c.IsFloating() {
		return errNotFloating()
	}
	if change == 0 {
		return nil
	}
	n := c.g.size(t) + uint32(change)
	if n < PaneMinimum || n > PaneMaximum {
		return errors.New("change is too big or too small")
	}
	c.g.setSize(t, n)
	if opposite {
		if t == LeftRight {
			c.g.x -= int32(change)
		} else {
			c.g.y -= int32(change)
		}
	}
	l.window.Invalidate()
	return nil
}

// Place gives the cell of a floating pane a place, for a mouse or for
// move-pane. The caller calls FixPanes after it.
func (l *Layout[P]) Place(p P, g Geometry) {
	if c := l.cells[p]; c != nil {
		c.set(g.internal())
	}
}

// FloatingCell makes a cell for a new floating pane next to that of p, or next
// to the root when p is the zero value. The caller adds the pane to its lists,
// and then calls Assign or AssignZoomed before anything else.
func (l *Layout[P]) FloatingCell(p P, g Geometry) *Cell[P] {
	return l.floatingCell(p, g.internal())
}

func (l *Layout[P]) floatingCell(p P, g geometry) *Cell[P] {
	c := l.cells[p]
	if c == nil {
		c = l.root
	}
	parent := c.parent
	if parent == nil {
		parent = l.wrap(c, TopBottom)
	}
	created := newCell(parent)
	parent.insert(c.index()+1, created)
	created.floating = true
	created.set(g)
	return created
}

// InitFloating is Init for a pane that floats alone in its window.
func (l *Layout[P]) InitFloating(p P, g Geometry) {
	l.Init(p)
	l.root.floating = true
	l.root.g = g.internal()
	l.FixPanes()
}

// FloatingGeometry returns the place that the flags -x, -y, -X and -Y of a
// command give a floating pane. border says whether the pane has a border,
// which the flags count. When p is not the zero value, a place that no flag
// gives is the one that p had when it floated last.
func (l *Layout[P]) FloatingGeometry(p P, args Args, border bool, expand func(string) string) (Geometry, error) {
	start := unset()
	if c := l.cells[p]; c != nil {
		start = c.lastFloating
	}
	pad := int64(0)
	if border {
		pad = 1
	}
	width, height := int64(l.sx), int64(l.sy)
	sx, sy := int64(int32(start.sx)), int64(int32(start.sy))
	if start.sx == math.MaxUint32 {
		sx = width / 2
	}
	if start.sy == math.MaxUint32 {
		sy = height / 4
	}
	x, y := int64(start.x), int64(start.y)

	var err error
	number := func(name byte, to *int64, lowest, highest, current, change int64) {
		if err != nil || !args.Has(name) {
			return
		}
		n, e := args.Percentage(name, lowest, highest, current, expand)
		if e != nil {
			err = fmt.Errorf("position %w", e)
			return
		}
		*to = n + change
	}
	number('x', &sx, 0, PaneMaximum, width, -2*pad)
	number('y', &sy, 0, PaneMaximum, height, -2*pad)
	number('X', &x, -sx, width, width, pad)
	number('Y', &y, -sy, height, height, pad)
	if err != nil {
		return Geometry{}, err
	}

	if !l.hasFloating() {
		l.lastX, l.lastY = 0, 0
	}
	// Each pane without a position goes a little further than the last one.
	next := func(to *int64, last *int32, step, size, limit int64) {
		if *to != math.MaxInt32 {
			return
		}
		*to = int64(*last) + step
		if *last != 0 && *to+size+pad > limit {
			*to = step
		}
		*last = int32(*to)
	}
	next(&x, &l.lastX, 4, sx, width)
	next(&y, &l.lastY, 2, sy, height)

	if sx < PaneMinimum || sx > PaneMaximum {
		return Geometry{}, errors.New("invalid width")
	}
	if sy < PaneMinimum || sy > PaneMaximum {
		return Geometry{}, errors.New("invalid height")
	}
	return Geometry{X: int(x), Y: int(y), Width: int(sx), Height: int(sy)}, nil
}

// SplitFloating makes space for a new floating pane beside the floating pane p.
// It returns the place of the new pane, for FloatingCell. border says whether
// the new pane has a border.
func (l *Layout[P]) SplitFloating(p P, s Split, border bool) (Geometry, error) {
	c := l.cells[p]
	if c == nil {
		return Geometry{}, errNoSpace()
	}
	old, g := l.shareFloating(c.g.export(), s, border)
	// C tmux does not see a size below zero. It then gives the pane more than
	// four billion columns, and dies.
	if min(g.Width, g.Height, old.Width, old.Height) < PaneMinimum {
		return Geometry{}, errNoSpace()
	}
	c.set(old.internal())
	return g, nil
}

// shareFloating returns the places of a floating pane at old and of a new one
// beside it.
func (l *Layout[P]) shareFloating(old Geometry, s Split, border bool) (first, second Geometry) {
	pad := 0
	if border {
		pad = 1
	}
	// The panes stay this far from the edges of the window.
	const top, left = 1, 3
	bottom, right := int(l.sy)-1, int(l.sx)-3

	if left > old.X-pad {
		old.X = left + pad
	}
	if right < old.X+old.Width+pad {
		old.X = right - old.Width - pad
	}
	if top > old.Y-pad {
		old.Y = top + pad
	}
	if bottom < old.Y+old.Height+pad {
		old.Y = bottom - old.Height - pad
	}

	g := old
	step := 1
	if s.Before {
		step = -1
	}
	if s.Horizontal {
		g.X += step * (old.Width + 2*pad)
	} else {
		g.Y += step * (old.Height + 2*pad)
	}

	// When the new pane does not fit, the two share the space. The one on the
	// right or below gets the smaller half.
	half := func(space int, first, second *int) {
		*first, *second = space/2, space/2
		if space%2 == 0 {
			*second--
		}
	}
	switch {
	case left > g.X-pad:
		half(old.X+old.Width-left-3*pad+1, &g.Width, &old.Width)
		g.X = left + pad
		old.X = g.X + g.Width + 2*pad
	case right < g.X+g.Width+pad:
		half(right-old.X-3*pad+1, &old.Width, &g.Width)
		g.X = old.X + old.Width + 2*pad
	case top > g.Y-pad:
		half(old.Y+old.Height-top-3*pad+1, &g.Height, &old.Height)
		g.Y = top + pad
		old.Y = g.Y + g.Height + 2*pad
	case bottom < g.Y+g.Height+pad:
		half(bottom-old.Y-3*pad+1, &old.Height, &g.Height)
		g.Y = old.Y + old.Height + 2*pad
	}

	if s.Full && s.Horizontal {
		g.Y, g.Height = top+pad, bottom-top-2*pad
		if s.Before {
			g.X = left + pad
			g.Width = old.X - g.X - 2*pad
		} else {
			g.Width = right - g.X - pad
		}
	} else if s.Full {
		g.X, g.Width = left+pad, right-left-2*pad
		if s.Before {
			g.Y = top + pad
			g.Height = old.Y - g.Y - 2*pad
		} else {
			g.Height = bottom - g.Y - pad
		}
	}

	return old, g
}

// Float makes a tiled pane float at a place, and gives its space to the others.
// The caller then raises the pane, and calls FixOffsets and FixPanes.
func (l *Layout[P]) Float(p P, g Geometry) {
	c := l.cells[p]
	if c == nil {
		return
	}
	c.lastFloating = g.internal()
	l.removeTiled(c)
	c.floating = true
	c.set(c.lastFloating)
}

// Tile puts a floating pane back into its place among the tiled ones. The
// window can get larger. The caller then moves the pane to the end of its
// stack, and calls FixOffsets and FixPanes.
func (l *Layout[P]) Tile(p P) {
	c := l.cells[p]
	if c == nil {
		return
	}
	c.lastFloating = c.g
	l.restoreTiled(c)
	if l.Settings.SeparateBorders {
		l.Fit()
		if g := l.FullRoot().g; g.sx > l.sx || g.sy > l.sy {
			l.resizeWindow(g.sx, g.sy)
		}
	}
}

// removeTiled saves the place of a cell, and gives its space to a neighbour.
func (l *Layout[P]) removeTiled(c *Cell[P]) {
	if c.floating {
		return
	}
	parent, generation := c.parent, c.generation
	c.saved.geometry = c.g
	if parent == nil {
		return
	}
	c.saved.previous = parent.generation
	if o := c.recipient(); o != nil {
		l.adjust(o, parent.kind, int32(c.g.size(parent.kind)+1))
	} else {
		l.removeTiled(parent)
	}
	c.set(geometry{})
	c.generation = generation
	c.saved.generation = parent.generation
}

// growTiled makes a cell larger. It takes the space from the cells around it,
// and then makes the window larger.
func (l *Layout[P]) growTiled(c *Cell[P], t Type, needed uint32) {
	for needed != 0 {
		if c.parent == nil {
			l.adjust(c, t, int32(needed))
			l.resizeWindow(c.g.sx, c.g.sy)
			return
		}
		if c.parent.kind == t {
			if n := l.grow(c, t, needed, true); n != 0 {
				needed -= uint32(n)
				continue
			}
		}
		before := c.g.size(t)
		l.growTiled(c.parent, t, needed)
		needed -= c.g.size(t) - before
	}
}

// restoreTiled gives a cell its tiled place again. When the layout changed
// since, it splits a neighbour in half.
func (l *Layout[P]) restoreTiled(c *Cell[P]) {
	parent := c.parent
	if parent == nil {
		c.floating = false
		c.set(geometry{sx: l.sx, sy: l.sy})
		c.saved.geometry = unset()
		return
	}
	t, generation := parent.kind, c.generation
	changed := !c.saved.isSet() || c.saved.generation != parent.generation
	if o := c.recipient(); o == nil {
		l.restoreTiled(parent)
		c.set(geometry{sx: parent.g.sx, sy: parent.g.sy})
	} else {
		if !l.Settings.SeparateBorders {
			first := o.firstTiledPane()
			for !l.canSplit(o, first.pane, t) {
				l.growTiled(o, t, 1)
			}
		}
		size := c.saved.size(t)
		spare := l.spare(o, t)
		switch {
		case l.Settings.SeparateBorders:
			if changed {
				size = o.g.size(t) / 2
			}
			if size < spare {
				spare = size + 1
			}
			l.adjust(o, t, -int32(spare))
		case changed || size < l.paneMinimum(c, l.root, t) || size >= spare:
			first, second := l.splitSizes(o, -1, false, t)
			l.adjust(o, t, int32(second-o.g.size(t)))
			size, changed = first, true
		default:
			l.adjust(o, t, -int32(size+1))
		}
		g := geometry{sx: parent.g.sx, sy: parent.g.sy}
		g.setSize(t, size)
		c.set(g)
	}
	c.floating = false

	if changed {
		parent.generation++
	} else {
		if c.kind != Leaf && c.g.size(c.kind) == c.saved.size(c.kind) {
			c.generation = generation
		}
		parent.generation = c.saved.previous
	}
	c.saved.geometry = unset()
}
