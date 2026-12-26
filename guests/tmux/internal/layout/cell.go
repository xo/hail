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

// This file translates the tree of layout.c of tmux (D107).

// Package layout holds the tree of the panes of one window: how a pane is
// split, resized, closed, floated and tiled, the preset layouts, and the text
// that keeps a layout.
//
// A Layout does not own the panes. It asks its Window for their lists, and it
// calls the Window and the panes when something changes, in the order of C
// tmux. One goroutine uses a Layout.
//
// The sizes inside are numbers of 32 bits that wrap around, as in C, because
// some limits depend on it.
package layout

import (
	"iter"
	"math"
	"slices"
)

// The limits of the size of a pane, and of a window.
const (
	PaneMinimum   = 1
	PaneMaximum   = 10000
	WindowMinimum = PaneMinimum
	WindowMaximum = 10000
)

// Type says how a cell uses its space.
type Type uint8

// The types of a cell.
const (
	// LeftRight has its children side by side.
	LeftRight Type = iota
	// TopBottom has its children one above the other.
	TopBottom
	// Leaf holds a pane.
	Leaf
)

// cross returns the other direction.
func (t Type) cross() Type {
	if t == LeftRight {
		return TopBottom
	}
	return LeftRight
}

// Status is a value of the option pane-border-status.
type Status uint8

// The values of pane-border-status, in the order of the option.
const (
	StatusOff Status = iota
	StatusTop
	StatusBottom
	StatusTopFloating
	StatusBottomFloating
)

// Geometry is a place in a window.
type Geometry struct {
	X, Y, Width, Height int
}

// geometry is a Geometry with the numbers of C.
type geometry struct {
	sx, sy uint32
	x, y   int32
}

// unset is the geometry of a cell that has none.
func unset() geometry {
	return geometry{sx: math.MaxUint32, sy: math.MaxUint32, x: math.MaxInt32, y: math.MaxInt32}
}

func (g geometry) isSet() bool { return g.sx != math.MaxUint32 }

func (g geometry) export() Geometry {
	return Geometry{X: int(g.x), Y: int(g.y), Width: int(g.sx), Height: int(g.sy)}
}

func (g Geometry) internal() geometry {
	return geometry{sx: uint32(g.Width), sy: uint32(g.Height), x: int32(g.X), y: int32(g.Y)}
}

// size returns the size in one direction.
func (g *geometry) size(t Type) uint32 {
	if t == LeftRight {
		return g.sx
	}
	return g.sy
}

func (g *geometry) setSize(t Type, size uint32) {
	if t == LeftRight {
		g.sx = size
	} else {
		g.sy = size
	}
}

// saved is what a cell needs to go back to its tiled place.
type saved struct {
	geometry
	// generation and previous are the generation of the parent after and
	// before the cell left.
	generation, previous uint32
}

// Cell is a part of a window: a pane, or a list of other cells. A cell keeps
// its place in the tree while its pane floats.
type Cell[P comparable] struct {
	kind     Type
	floating bool

	parent   *Cell[P]
	children []*Cell[P]
	pane     P

	g geometry
	// lastFloating is the geometry of the pane when it floated last.
	lastFloating geometry
	saved        saved
	// generation changes with each change of the sizes of the children. A
	// pane that is tiled again gets its old size only when nothing changed.
	generation uint32
}

func newCell[P comparable](parent *Cell[P]) *Cell[P] {
	return &Cell[P]{
		kind: Leaf, parent: parent,
		g: unset(), lastFloating: unset(), saved: saved{geometry: unset()},
	}
}

// Type returns the type of the cell.
func (c *Cell[P]) Type() Type { return c.kind }

// Parent returns the cell that holds this one, or nil for the root.
func (c *Cell[P]) Parent() *Cell[P] { return c.parent }

// Children returns the cells inside. The caller must not change the list.
func (c *Cell[P]) Children() []*Cell[P] { return c.children }

// Pane returns the pane of a leaf, or the zero value.
func (c *Cell[P]) Pane() P { return c.pane }

// Geometry returns the place of the cell, with the borders and the status line
// that the pane in it draws inside its cell.
func (c *Cell[P]) Geometry() Geometry { return c.g.export() }

// IsFloating reports whether the cell is that of a floating pane.
func (c *Cell[P]) IsFloating() bool { return c != nil && c.floating }

// IsTiled reports whether the cell is a pane that does not float.
func (c *Cell[P]) IsTiled() bool { return c != nil && c.kind == Leaf && !c.floating }

// HasTiled reports whether the cell is a tiled pane or holds one. Only such a
// cell takes space from the others.
func (c *Cell[P]) HasTiled() bool {
	return c.IsTiled() || c != nil && slices.ContainsFunc(c.children, (*Cell[P]).HasTiled)
}

// tiled yields the children that take space.
func (c *Cell[P]) tiled() iter.Seq[*Cell[P]] {
	return func(yield func(*Cell[P]) bool) {
		for _, child := range c.children {
			if child.HasTiled() && !yield(child) {
				return
			}
		}
	}
}

func (c *Cell[P]) countTiled() uint32 {
	n := uint32(0)
	for range c.tiled() {
		n++
	}
	return n
}

// firstTiledPane returns the first cell in the tree that is a tiled pane.
func (c *Cell[P]) firstTiledPane() *Cell[P] {
	if c.IsTiled() {
		return c
	}
	for _, child := range c.children {
		if f := child.firstTiledPane(); f != nil {
			return f
		}
	}
	return nil
}

// count returns the number of panes.
func (c *Cell[P]) count(floating bool) int {
	if c.kind == Leaf {
		if c.floating && !floating {
			return 0
		}
		return 1
	}
	n := 0
	for _, child := range c.children {
		n += child.count(floating)
	}
	return n
}

func (c *Cell[P]) index() int { return slices.Index(c.parent.children, c) }

// neighbour returns the nearest cell on one side that takes space.
func (c *Cell[P]) neighbour(after bool) *Cell[P] {
	if after {
		for _, o := range c.parent.children[c.index()+1:] {
			if o.HasTiled() {
				return o
			}
		}
		return nil
	}
	for _, o := range slices.Backward(c.parent.children[:c.index()]) {
		if o.HasTiled() {
			return o
		}
	}
	return nil
}

// recipient returns the cell that gets the space of this one when it leaves,
// which is the one before it if there is one.
func (c *Cell[P]) recipient() *Cell[P] {
	if c.parent == nil {
		return nil
	}
	if o := c.neighbour(false); o != nil {
		return o
	}
	return c.neighbour(true)
}

// isFirst reports whether no cell that takes space is before this one.
func (c *Cell[P]) isFirst() bool {
	if c.parent == nil {
		return c.IsTiled()
	}
	return c.HasTiled() && c.neighbour(false) == nil
}

func (c *Cell[P]) isLast() bool {
	if c.parent == nil {
		return c.IsTiled()
	}
	return c.HasTiled() && c.neighbour(true) == nil
}

// isEdge reports whether the cell is at an edge of root: the last one in a
// direction, or the first one.
func (c *Cell[P]) isEdge(root *Cell[P], t Type, last bool) bool {
	for ; c != root; c = c.parent {
		if c.parent == nil {
			return false
		}
		if c.parent.kind == t && (last && !c.isLast() || !last && !c.isFirst()) {
			return false
		}
	}
	return true
}

// NeedsStatusLine reports whether a cell of the tree root loses a line to the
// status line of its pane. The other cells use the border between two panes.
func (c *Cell[P]) NeedsStatusLine(root *Cell[P], status Status) bool {
	switch status {
	case StatusTop:
		return c.isEdge(root, TopBottom, false)
	case StatusBottom:
		return c.isEdge(root, TopBottom, true)
	}
	return false
}

// set changes the geometry, and counts a change of the sizes along the split.
func (c *Cell[P]) set(g geometry) {
	changed := func(t Type) bool { return t != Leaf && c.g.size(t) != g.size(t) }
	if changed(c.kind) {
		c.generation++
	}
	if c.parent != nil && changed(c.parent.kind) && c.HasTiled() {
		c.parent.generation++
	}
	c.g = g
}

func (c *Cell[P]) setAlong(t Type, size uint32) {
	g := c.g
	g.setSize(t, size)
	c.set(g)
}

// makeNode turns a new cell into one that holds others.
func (c *Cell[P]) makeNode(t Type) {
	var none P
	c.kind, c.children, c.pane = t, nil, none
}

func (c *Cell[P]) insert(at int, child *Cell[P]) {
	child.parent = c
	c.children = slices.Insert(c.children, at, child)
}

func (c *Cell[P]) add(child *Cell[P]) { c.insert(len(c.children), child) }

// remove takes the cell out of the list of its parent.
func (c *Cell[P]) remove() {
	if c.parent != nil {
		i := c.index()
		c.parent.children = slices.Delete(c.parent.children, i, i+1)
	}
}

// fixOffsets places the children by their sizes.
func (c *Cell[P]) fixOffsets() {
	x, y := c.g.x, c.g.y
	for child := range c.tiled() {
		child.g.x, child.g.y = x, y
		child.fixOffsets()
		if c.kind == LeftRight {
			x += int32(child.g.sx + 1)
		} else {
			y += int32(child.g.sy + 1)
		}
	}
}

// fixAllOffsets places the cells of the tree of a root.
func (c *Cell[P]) fixAllOffsets() {
	if c == nil || c.floating {
		return
	}
	c.g.x, c.g.y = 0, 0
	c.fixOffsets()
}

// adjust changes the size of a cell and of all cells in it. The caller makes
// sure that there is so much space.
func (l *Layout[P]) adjust(c *Cell[P], t Type, change int32) {
	if change != 0 {
		if c.kind == t {
			c.generation++
		}
		if c.parent != nil && c.parent.kind == t {
			c.parent.generation++
		}
	}
	c.g.setSize(t, c.g.size(t)+uint32(change))
	if c.kind != t {
		for child := range c.tiled() {
			l.adjust(child, t, change)
		}
		return
	}
	// Each child in turn gets or gives one, until nothing is left.
	for changed := true; change != 0 && changed; {
		changed = false
		for child := range c.tiled() {
			if change == 0 {
				break
			}
			if change > 0 {
				l.adjust(child, t, 1)
				change--
				changed = true
			} else if l.spare(child, t) > 0 {
				l.adjust(child, t, -1)
				change++
				changed = true
			}
		}
	}
}

// destroy removes a cell from the tree and gives its space to a neighbour. It
// returns the new root.
func (l *Layout[P]) destroy(root, c *Cell[P]) *Cell[P] {
	parent := c.parent
	if parent == nil {
		l.release(c)
		if root == c {
			return nil
		}
		return root
	}
	if c.HasTiled() {
		parent.generation++
	}
	if c.IsTiled() {
		if o := c.recipient(); o != nil {
			l.adjust(o, parent.kind, int32(c.g.size(parent.kind)+1))
		} else {
			l.removeTiled(parent)
		}
	}
	c.remove()
	l.release(c)

	// A cell that is alone takes the place of its parent.
	if len(parent.children) != 1 {
		return root
	}
	only := parent.children[0]
	only.saved.geometry = unset()
	only.parent = parent.parent
	if only.parent == nil {
		if only.IsTiled() {
			only.g.x, only.g.y = 0, 0
		}
		return only
	}
	only.parent.children[parent.index()] = only
	return root
}

// release forgets the cells of the panes in a tree.
func (l *Layout[P]) release(c *Cell[P]) {
	if c == nil {
		return
	}
	for _, child := range c.children {
		l.release(child)
	}
	if c.kind == Leaf && l.cells[c.pane] == c {
		delete(l.cells, c.pane)
	}
}
