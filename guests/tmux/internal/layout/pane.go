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

// This file translates what the commands do with one pane in layout.c of tmux,
// and the changes of cells in cmd-swap-pane.c and cmd-rotate-window.c (D107).

package layout

import (
	"errors"
	"fmt"
	"math"
	"slices"
)

// along returns the cell of a pane, or the nearest one that holds it, whose
// parent runs in a direction. It is nil when there is none.
func (c *Cell[P]) along(t Type) *Cell[P] {
	for ; c != nil && c.parent != nil; c = c.parent {
		if c.parent.kind == t {
			return c
		}
	}
	return nil
}

// ResizePaneTo gives a tiled pane a size, which does not count its separate
// borders. It does nothing when no other pane is in that direction.
func (l *Layout[P]) ResizePaneTo(p P, t Type, size int) {
	c := l.cells[p].along(t)
	if c == nil {
		return
	}
	change := int32(uint32(size) + l.separateBorders(l.root, c, t) - c.g.size(t))
	if c.isLast() {
		change = -change
	}
	l.ResizePane(p, t, int(change), true)
}

// ResizePane moves the border after a tiled pane, or the one before the last
// pane, to the right or down. With opposite, a pane before p can give space
// when no pane after it can.
func (l *Layout[P]) ResizePane(p P, t Type, change int, opposite bool) {
	c := l.cells[p].along(t)
	if c == nil {
		return
	}
	if c.isLast() {
		if c = c.neighbour(false); c == nil {
			return
		}
	}
	l.ResizeCell(c, change, opposite)
}

// ResizeCell moves the border after a cell, such as one that BorderAt found,
// in the direction of its parent.
func (l *Layout[P]) ResizeCell(c *Cell[P], change int, opposite bool) {
	t := c.parent.kind
	for needed := int32(change); needed != 0; {
		var size int32
		if needed > 0 {
			size = l.grow(c, t, uint32(needed), opposite)
			needed -= size
		} else {
			size = l.shrink(c, t, -uint32(needed))
			needed += size
		}
		if size == 0 {
			break
		}
	}
	l.FixOffsets()
	l.FixPanes()
	l.window.Changed()
}

// grow takes at most needed from one other cell, and returns how much.
func (l *Layout[P]) grow(c *Cell[P], t Type, needed uint32, opposite bool) int32 {
	size := uint32(0)
	o := c.neighbour(true)
	for ; o != nil; o = o.neighbour(true) {
		if size = l.spare(o, t); size > 0 {
			break
		}
	}
	if opposite && o == nil {
		for o = c.neighbour(false); o != nil; o = o.neighbour(false) {
			if size = l.spare(o, t); size > 0 {
				break
			}
		}
	}
	if o == nil {
		return 0
	}
	size = min(size, needed)
	l.adjust(c, t, int32(size))
	l.adjust(o, t, -int32(size))
	return int32(size)
}

// shrink takes at most needed from c or a cell before it, gives it to the cell
// after c, and returns how much.
func (l *Layout[P]) shrink(c *Cell[P], t Type, needed uint32) int32 {
	size := uint32(0)
	from := c
	for ; from != nil; from = from.neighbour(false) {
		if size = l.spare(from, t); size != 0 {
			break
		}
	}
	to := c.neighbour(true)
	if from == nil || to == nil {
		return 0
	}
	size = min(size, needed)
	l.adjust(to, t, int32(size))
	l.adjust(from, t, -int32(size))
	return int32(size)
}

// BorderAt returns the cell whose border after it is at a place, or nil.
func (l *Layout[P]) BorderAt(x, y int) *Cell[P] {
	c := l.root
search:
	for c != nil {
		var last *Cell[P]
		for _, child := range c.children {
			if child.floating {
				continue
			}
			g := child.g.export()
			if x >= g.X && x < g.X+g.Width && y >= g.Y && y < g.Y+g.Height {
				c = child
				continue search
			}
			if last != nil {
				o := last.g.export()
				if c.kind == LeftRight && x < g.X && x >= o.X+o.Width ||
					c.kind == TopBottom && y < g.Y && y >= o.Y+o.Height {
					return last
				}
			}
			last = child
		}
		return nil
	}
	return nil
}

// newSize returns the size of a child when its parent changes from previous to
// size. count and left are the children and the space that are left.
func (l *Layout[P]) newSize(c *Cell[P], t Type, previous, size, count, left uint32) uint32 {
	if count == 1 {
		return left
	}
	old := c.g.size(t)
	least := max((PaneMinimum+1)*(count-1), old-l.spare(c, t))
	n := uint32(0)
	// C tmux divides by zero and dies when a cell has only panes that float,
	// because its size is zero.
	if previous != 0 {
		n = old * size / previous
	}
	return max(min(n, left-least), l.cellMinimum(c, l.root, t))
}

// canResize reports whether a cell and all cells in it can have a size.
func (l *Layout[P]) canResize(c *Cell[P], t Type, size uint32) bool {
	if c.kind == Leaf {
		return int32(size) >= int32(l.cellMinimum(c, l.root, t))
	}
	if c.kind != t {
		return !slices.ContainsFunc(c.children, func(child *Cell[P]) bool {
			return child.kind != Leaf && !l.canResize(child, t, size)
		})
	}
	// A floating pane counts here, as in C.
	left, count := size, uint32(len(c.children))
	if left < count*2-1 {
		return false
	}
	previous := c.g.size(t)
	for i, child := range c.children {
		n := l.newSize(child, t, previous, size, count-uint32(i), left)
		used := n
		if uint32(i) != count-1 {
			used++
		}
		if used > left {
			return false
		}
		left -= used
		if !l.canResize(child, t, n) {
			return false
		}
	}
	return true
}

// resizeChildren makes the children fill a cell of a new size, each with the
// part that it had.
func (l *Layout[P]) resizeChildren(c *Cell[P]) {
	if c.kind == Leaf {
		return
	}
	c.generation++
	t := c.kind
	count, previous := uint32(0), uint32(0)
	for child := range c.tiled() {
		count++
		previous += child.g.size(t)
	}
	if count == 0 {
		return
	}
	previous += count - 1
	left := c.g.size(t)
	for child := range c.tiled() {
		n := l.newSize(child, t, previous, c.g.size(t), count, left)
		left -= n + 1
		child.g.setSize(t, n)
		child.g.setSize(t.cross(), c.g.size(t.cross()))
		if t == LeftRight {
			child.g.y = c.g.y
		} else {
			child.g.x = c.g.x
		}
		l.resizeChildren(child)
		count--
	}
}

// overflows reports whether resizeChildren gives a cell less than nothing when
// c has the size sx and sy. canResize does not see that when panes of c float.
func (l *Layout[P]) overflows(c *Cell[P], sx, sy uint32) bool {
	if int32(sx) < 0 || int32(sy) < 0 {
		return true
	}
	if c.kind == Leaf {
		return false
	}
	t, whole := c.kind, sx
	if t == TopBottom {
		whole = sy
	}
	count, previous := uint32(0), uint32(0)
	for child := range c.tiled() {
		count++
		previous += child.g.size(t)
	}
	previous += count - 1
	left := whole
	for child := range c.tiled() {
		n := l.newSize(child, t, previous, whole, count, left)
		left -= n + 1
		count--
		if t == LeftRight && l.overflows(child, n, sy) || t == TopBottom && l.overflows(child, sx, n) {
			return true
		}
	}
	return false
}

// wrap puts a new cell in the place of c, and c into it.
func (l *Layout[P]) wrap(c *Cell[P], t Type) *Cell[P] {
	node := newCell(c.parent)
	node.makeNode(t)
	node.set(c.g)
	if c.parent == nil {
		l.root = node
	} else {
		c.parent.children[c.index()] = node
		c.parent.generation++
	}
	c.saved.geometry = unset()
	node.add(c)
	return node
}

// Split says where a new pane goes.
type Split struct {
	// Horizontal puts the new pane beside the other one, and not below it.
	Horizontal bool
	// Before puts it on the left or above.
	Before bool
	// Full splits the whole window and not only one pane.
	Full bool
	// Size is the size of the new pane. A negative number splits in half.
	Size int
}

func (s Split) direction() Type {
	if s.Horizontal {
		return LeftRight
	}
	return TopBottom
}

// Args are the arguments of a command. The type Args of cmdlang has these
// methods.
type Args interface {
	Has(name byte) bool
	Number(name byte, lowest, highest int64, expand func(string) string) (int64, error)
	Percentage(name byte, lowest, highest, current int64, expand func(string) string) (int64, error)
}

func errFloating() error { return errors.New("can't split a floating pane") }

func errNoSpace() error { return errors.New("no space for a new pane") }

// SplitSize returns the size of the new pane that the flags -l and -p of a
// command ask for, or -1. A command calls it before it ends a zoom, and Split
// after that.
func (l *Layout[P]) SplitSize(p P, s Split, args Args, expand func(string) string) (int, error) {
	if l.IsFloating(p) {
		return 0, errFloating()
	}
	g := p.Geometry()
	if s.Full {
		g.Width, g.Height = l.Size()
	}
	current := int64(g.Height)
	if s.Horizontal {
		current = int64(g.Width)
	}
	size := int64(-1)
	var err error
	if args.Has('l') {
		size, err = args.Percentage('l', 0, math.MaxInt32, current, expand)
	} else if args.Has('p') {
		size, err = args.Number('p', 0, 100, expand)
		size = current * size / 100
	}
	if err != nil {
		return 0, fmt.Errorf("invalid tiled geometry %w", err)
	}
	return int(size), nil
}

// canSplit reports whether a cell has space for two panes. p gives the size of
// the scrollbar.
func (l *Layout[P]) canSplit(c *Cell[P], p P, t Type) bool {
	least := uint32(PaneMinimum*2 + 1)
	borders := l.separateBorders(l.root, c, t)
	if borders != 0 {
		least += 1 + borders
	}
	if t == LeftRight && l.Settings.Scrollbars {
		if borders != 0 {
			least += 2 * scrollbarOf(p)
		} else {
			// C tmux counts one scrollbar, and not the border.
			least += scrollbarOf(p) - 1
		}
	}
	if t == TopBottom && borders == 0 && c.NeedsStatusLine(l.root, l.Status()) {
		least++
	}
	return c.g.size(t) >= least
}

// splitSizes returns the sizes of the first and the second part of a cell.
func (l *Layout[P]) splitSizes(c *Cell[P], size int32, before bool, t Type) (first, second uint32) {
	whole := c.g.size(t)
	least1, least2 := uint32(PaneMinimum), uint32(PaneMinimum)
	borders := l.separateBorders(l.root, c, t)
	if borders != 0 {
		if t == LeftRight && l.Settings.Scrollbars {
			least1 += l.scrollbar(c)
			least2 += l.scrollbar(c)
		}
		least1++
		least2 += borders
	}
	switch {
	case size < 0:
		second = (whole+1)/2 - 1
	case before && borders != 0:
		second = whole - uint32(size) - 2
	case before:
		second = whole - uint32(size) - 1
	default:
		// The size that a user gives is inside the borders.
		second = uint32(size) + borders
	}
	if second < least2 {
		second = least2
	} else if second > whole-least1-1 {
		second = whole - least1 - 1
	}
	return whole - 1 - second, second
}

// Split makes a cell for a new tiled pane next to p. With Full, it returns an
// error in some windows with floating panes where C tmux dies, because it
// divides by zero or gives a pane less than no space. The caller adds the pane
// to its lists, and then calls Assign or AssignZoomed before anything else.
func (l *Layout[P]) Split(p P, s Split) (*Cell[P], error) {
	c, t := l.cells[p], s.direction()
	if s.Full {
		c = l.root
	}
	if c == nil {
		return nil, errNoSpace()
	}
	if c.floating {
		// C tmux dies here. A zoomed pane can float again only after
		// SplitSize looked at it.
		return nil, errFloating()
	}
	if !l.canSplit(c, p, t) {
		return nil, errNoSpace()
	}
	old := c.g
	size1, size2 := l.splitSizes(c, int32(s.Size), s.Before, t)
	rest := size1
	if s.Before {
		rest = size2
	}
	if s.Full && !l.canResize(c, t, rest) {
		return nil, errNoSpace()
	}
	created := newCell[P](nil)

	if s.Full && c.parent == nil && c.kind == t {
		// The root has the direction already. Its children give the space.
		c.g.setSize(t, rest)
		if l.overflows(c, c.g.sx, c.g.sy) {
			c.g = old
			return nil, errNoSpace()
		}
		l.resizeChildren(c)
		c.g = old
		created.parent = c
		g := geometry{sx: old.sx, sy: old.sy}
		g.setSize(t, old.size(t)-1-rest)
		created.set(g)
		if s.Before {
			c.insert(0, created)
		} else {
			c.add(created)
		}
		l.FixOffsets()
		return created, nil
	}

	parent, generation := c.parent, c.generation
	if parent == nil || parent.kind != t {
		parent = l.wrap(c, t)
	}
	first, second := c, created
	if s.Before {
		first, second = created, c
		parent.insert(c.index(), created)
	} else {
		parent.insert(c.index()+1, created)
	}
	g := old
	g.setSize(t, size1)
	first.set(g)
	g.setSize(t, size2)
	if t == LeftRight {
		g.x += int32(size1 + 1)
	} else {
		g.y += int32(size1 + 1)
	}
	second.set(g)
	if s.Full {
		if l.overflows(c, c.g.sx, c.g.sy) {
			c.parent, c.g, c.generation = nil, old, generation
			l.root = c
			return nil, errNoSpace()
		}
		l.resizeChildren(c)
		l.FixOffsets()
	}
	return created, nil
}

// Assign puts a new pane into the cell that Split or FloatingCell made. The
// pane must be in the lists of the window.
func (l *Layout[P]) Assign(c *Cell[P], p P) {
	l.makeLeaf(c, p)
	l.FixPanes()
}

// AssignZoomed is Assign for a pane that is zoomed at once. It does not give
// the pane its size.
func (l *Layout[P]) AssignZoomed(c *Cell[P], p P) {
	l.makeLeaf(c, p)
	l.fixPanes(p)
}

// Remove takes a pane out of the tree, and moves no other pane.
func (l *Layout[P]) Remove(p P) {
	if c := l.cells[p]; c != nil {
		l.root = l.destroy(l.root, c)
	}
}

// Close takes a pane out of the tree and gives its space to a neighbour. The
// root is nil after the last pane.
func (l *Layout[P]) Close(p P) {
	if l.cells[p] == nil {
		return
	}
	l.Remove(p)
	if l.root != nil {
		l.FixOffsets()
		l.FixPanes()
	}
	l.window.Changed()
}

// spreadMinimum returns the smallest size of a cell when Spread shares the
// space. With joined borders it counts the status line only for a pane, and
// the scrollbar never.
func (l *Layout[P]) spreadMinimum(c *Cell[P], t Type) uint32 {
	switch {
	case l.Settings.SeparateBorders:
		return l.treeMinimum(c, l.root, t)
	case t == LeftRight:
		return PaneMinimum
	}
	return l.paneMinimum(c, l.root, t)
}

// spread gives the children of a cell the same size. It returns whether one
// changed.
func (l *Layout[P]) spread(c *Cell[P]) bool {
	t, count := c.kind, c.countTiled()
	size := c.g.size(t)
	if count <= 1 || size < count-1 {
		return false
	}
	left, least := size-(count-1), uint32(0)
	for child := range c.tiled() {
		least += l.spreadMinimum(child, t)
	}
	if left < least {
		return false
	}
	extra, remainder := (left-least)/count, (left-least)%count
	changed := false
	for child := range c.tiled() {
		n := l.spreadMinimum(child, t) + extra
		if remainder > 0 {
			n++
			remainder--
		}
		if change := int32(n - child.g.size(t)); change != 0 {
			l.adjust(child, t, change)
			changed = true
		}
	}
	return changed
}

// Spread gives a pane and the cells beside it the same size. When they have it
// already, it does so for the cells around them.
func (l *Layout[P]) Spread(p P) {
	c := l.cells[p]
	if c == nil {
		return
	}
	for c = c.parent; c != nil; c = c.parent {
		if l.spread(c) {
			l.FixOffsets()
			l.FixPanes()
			return
		}
	}
}

// Swap exchanges the cells of p in the layout a and of q in the layout b. The
// two layouts can be the same. The caller exchanges the panes in its lists and
// their sizes, and then calls FixPanes.
func Swap[P Pane](a *Layout[P], p P, b *Layout[P], q P) {
	c, d := a.cells[p], b.cells[q]
	if c == nil || d == nil {
		return
	}
	delete(a.cells, p)
	delete(b.cells, q)
	a.makeLeaf(c, q)
	b.makeLeaf(d, p)
}

// Rotation is the order of the panes after Rotate.
type Rotation[P Pane] struct {
	// Panes and Stack are the new lists of the window.
	Panes, Stack []P
	// Active is the pane that is now in the cell of the active pane.
	Active P
}

// Rotate moves each tiled pane to the cell of the one before it, or with down
// to the cell of the one after it. The caller takes the new lists, and then
// calls FixPanes.
func (l *Layout[P]) Rotate(down bool) Rotation[P] {
	cellsOf := func(list []P) []*Cell[P] {
		cells := make([]*Cell[P], 0, len(list))
		for _, p := range list {
			if c := l.cells[p]; c != nil {
				cells = append(cells, c)
			}
		}
		return cells
	}
	order, stack := cellsOf(l.window.Panes()), cellsOf(l.window.Stack())
	active := l.cells[l.window.Active()]

	var tiled []*Cell[P]
	var panes []P
	for _, c := range order {
		if c.IsTiled() {
			tiled = append(tiled, c)
			panes = append(panes, c.pane)
		}
	}
	for i, c := range tiled {
		n := i + 1
		if down {
			n = i + len(tiled) - 1
		}
		l.makeLeaf(c, panes[n%len(tiled)])
	}

	panesOf := func(cells []*Cell[P]) []P {
		list := make([]P, 0, len(cells))
		for _, c := range cells {
			list = append(list, c.pane)
		}
		return list
	}
	r := Rotation[P]{Panes: panesOf(order), Stack: panesOf(stack)}
	if active != nil {
		r.Active = active.pane
	}
	return r
}
