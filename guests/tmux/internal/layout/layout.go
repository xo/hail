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

// This file translates the sizes of layout.c of tmux, and the zoom of window.c
// (D107).

package layout

import "slices"

// Pane is what a layout needs of a pane. The type must be a pointer or another
// value that names one pane, and its zero value means no pane.
type Pane interface {
	comparable

	// ID returns the number of the pane, which the text of a layout has.
	ID() uint32
	// Geometry returns the place of the content of the pane in the window.
	Geometry() Geometry
	// SetGeometry moves and resizes the pane. The layout calls it only when
	// the place changes. The pane then tells its program about a new size,
	// and draws its scrollbar again when ReservesScrollbar says so.
	SetGeometry(g Geometry)
	// LayoutState returns what changes the space of the pane.
	LayoutState() PaneState
}

// PaneState is what changes the space that a pane gets.
type PaneState struct {
	// ScrollbarWidth and ScrollbarPad are from pane-scrollbars-style.
	ScrollbarWidth, ScrollbarPad int
	// BorderStatus is the option pane-border-status of the pane itself, and
	// NoBorder is true when its option pane-border-lines is none. They count
	// for a floating pane.
	BorderStatus Status
	NoBorder     bool
	// AlwaysOnTop is true for a pane that stays above a zoomed pane.
	AlwaysOnTop bool
	// Alternate is true while the alternate screen is on.
	Alternate bool
	// These are the flags of the mode that the pane is in.
	ModeFillsWindow, ModeHidesStatus, ModeHidesScrollbars bool
}

// Window is what a layout needs of its window, and what it tells it.
type Window[P Pane] interface {
	// Panes returns the panes in the order of their index.
	Panes() []P
	// Stack returns the panes from the front to the back.
	Stack() []P
	// LastPanes returns the panes that were active before, the newest first.
	LastPanes() []P
	// Active and Modal return a pane, or the zero value.
	Active() P
	Modal() P

	// Resized says that the layout gave the window a new size (window_resize).
	Resized(width, height int)
	// Changed sends the event window-layout-changed.
	Changed()
	// Invalidate says that the places of the panes changed
	// (redraw_invalidate_scene).
	Invalidate()
	// Redraw draws the whole window again (server_redraw_window).
	Redraw()
}

// Settings are the options of the window that a layout reads.
type Settings struct {
	// BorderStatus is pane-border-status.
	BorderStatus Status
	// SeparateBorders is true when pane-border-type is not joined.
	SeparateBorders bool
	// NoBorder is true when pane-border-lines is none.
	NoBorder bool
	// Scrollbars is true when pane-scrollbars is on. Only that value keeps
	// space for them. ScrollbarsLeft is true when pane-scrollbars-position is
	// left.
	Scrollbars, ScrollbarsLeft bool

	MainPaneWidth, MainPaneHeight   string
	OtherPaneWidth, OtherPaneHeight string

	TiledMinColumns, TiledMaxColumns int
	PaneBaseIndex                    int
}

// Layout is the tree of the panes of a window.
type Layout[P Pane] struct {
	// Settings are the current options. After a change of
	// pane-border-status, pane-scrollbars-position, pane-scrollbars or
	// pane-border-type, the caller calls Fit or FixPanes.
	Settings Settings

	window Window[P]
	sx, sy uint32

	root  *Cell[P]
	cells map[P]*Cell[P]

	// fullRoot and fullCells are the whole tree while a pane is zoomed.
	fullRoot  *Cell[P]
	fullCells map[P]*Cell[P]
	zoomed    P
	isZoomed  bool

	// preset is the last preset layout, or -1.
	preset int
	// lastX and lastY are where the last floating pane without a position is.
	lastX, lastY int32
}

// New returns the layout of a window that has no pane yet.
func New[P Pane](w Window[P], width, height int) *Layout[P] {
	return &Layout[P]{
		window: w, sx: uint32(width), sy: uint32(height),
		cells: map[P]*Cell[P]{}, preset: -1,
	}
}

// Size returns the size of the window.
func (l *Layout[P]) Size() (width, height int) { return int(l.sx), int(l.sy) }

func (l *Layout[P]) resizeWindow(sx, sy uint32) {
	l.sx, l.sy = sx, sy
	l.window.Resized(int(sx), int(sy))
}

// Init makes p the only pane of the tree. It forgets the cells of all others.
func (l *Layout[P]) Init(p P) {
	l.release(l.root)
	l.initPane(p)
}

func (l *Layout[P]) initPane(p P) {
	l.root = newCell[P](nil)
	l.root.set(geometry{sx: l.sx, sy: l.sy})
	l.makeLeaf(l.root, p)
	l.FixPanes()
}

func (l *Layout[P]) makeLeaf(c *Cell[P], p P) {
	c.kind, c.children, c.pane = Leaf, nil, p
	l.cells[p] = c
}

// Root returns the root of the tree that the window shows, or nil.
func (l *Layout[P]) Root() *Cell[P] { return l.root }

// FullRoot returns the root of the tree of all panes, also while one is zoomed.
func (l *Layout[P]) FullRoot() *Cell[P] {
	if l.fullRoot != nil {
		return l.fullRoot
	}
	return l.root
}

// Cell returns the cell of a pane, or nil for a pane that a zoom hides.
func (l *Layout[P]) Cell(p P) *Cell[P] { return l.cells[p] }

// SavedCell returns the cell that a pane has after the zoom, or nil when no
// pane is zoomed.
func (l *Layout[P]) SavedCell(p P) *Cell[P] { return l.fullCells[p] }

// IsFloating reports whether the pane floats now. A floating pane that is
// zoomed, or that a zoom hides, does not.
func (l *Layout[P]) IsFloating(p P) bool { return l.cells[p].IsFloating() }

// IsFloatingOrHidden is IsFloating, but true too for a floating pane that a
// zoom hides.
func (l *Layout[P]) IsFloatingOrHidden(p P) bool {
	if c := l.cells[p]; c != nil {
		return c.floating
	}
	return l.fullCells[p].IsFloating()
}

func (l *Layout[P]) hasFloating() bool {
	return slices.ContainsFunc(l.window.Panes(), l.IsFloating)
}

// countPanes returns the number of panes.
func (l *Layout[P]) countPanes(floating bool) int {
	n := 0
	for _, p := range l.window.Panes() {
		if floating || !l.IsFloating(p) {
			n++
		}
	}
	return n
}

// HasBorder reports whether pane-border-lines gives the pane a border.
func (l *Layout[P]) HasBorder(p P) bool {
	if p != l.zoomed && l.IsFloating(p) {
		return !p.LayoutState().NoBorder
	}
	return !l.Settings.NoBorder
}

// Status returns where the status lines of the tiled panes are.
func (l *Layout[P]) Status() Status {
	if s := l.Settings.BorderStatus; s == StatusTop || s == StatusBottom {
		return s
	}
	return StatusOff
}

// PaneStatus returns where the status line of a pane is.
func (l *Layout[P]) PaneStatus(p P) Status {
	state := p.LayoutState()
	if state.ModeHidesStatus && p == l.zoomed {
		return StatusOff
	}
	if p == l.zoomed || !l.IsFloating(p) {
		return l.Status()
	}
	if state.NoBorder {
		return StatusOff
	}
	switch state.BorderStatus {
	case StatusTopFloating:
		return StatusTop
	case StatusBottomFloating:
		return StatusBottom
	}
	return state.BorderStatus
}

// ReservesScrollbar reports whether the pane loses columns to its scrollbar.
func (l *Layout[P]) ReservesScrollbar(p P) bool {
	if !l.Settings.Scrollbars || p.LayoutState().Alternate {
		return false
	}
	var none P
	if a := l.window.Active(); l.isZoomed && a != none && a.LayoutState().ModeHidesScrollbars {
		return false
	}
	return true
}

// separateBorders returns how much a cell loses to a border of its own: one,
// and one more at the edge of the window.
func (l *Layout[P]) separateBorders(root, c *Cell[P], t Type) uint32 {
	if !l.Settings.SeparateBorders || c.floating {
		return 0
	}
	if c.isEdge(root, t, true) {
		return 2
	}
	return 1
}

// scrollbar returns the columns of the scrollbar of a cell. A cell without a
// pane counts as the active pane.
func (l *Layout[P]) scrollbar(c *Cell[P]) uint32 {
	var none P
	p := c.pane
	if p == none {
		if p = l.window.Active(); p == none {
			return 0
		}
	}
	return scrollbarOf(p)
}

func scrollbarOf[P Pane](p P) uint32 {
	s := p.LayoutState()
	return uint32(s.ScrollbarWidth + s.ScrollbarPad)
}

// paneMinimum returns the smallest size of the cell of a pane, with its
// scrollbar, status line and borders.
func (l *Layout[P]) paneMinimum(c, root *Cell[P], t Type) uint32 {
	n := uint32(PaneMinimum)
	if t == LeftRight {
		if l.Settings.Scrollbars {
			n += l.scrollbar(c)
		}
	} else if !l.Settings.SeparateBorders && c.NeedsStatusLine(root, l.Status()) {
		n++
	}
	return n + l.separateBorders(root, c, t)
}

// cellMinimum is paneMinimum where C tmux does not count the scrollbar and the
// status line of joined borders.
func (l *Layout[P]) cellMinimum(c, root *Cell[P], t Type) uint32 {
	if !l.Settings.SeparateBorders {
		return PaneMinimum
	}
	return l.paneMinimum(c, root, t)
}

// treeMinimum returns the smallest size of a cell with all cells in it.
func (l *Layout[P]) treeMinimum(c, root *Cell[P], t Type) uint32 {
	if c.kind == Leaf {
		return l.cellMinimum(c, root, t)
	}
	var n, total uint32
	for child := range c.tiled() {
		size := l.treeMinimum(child, root, t)
		if c.kind == t {
			total += size
		} else {
			total = max(total, size)
		}
		n++
	}
	if c.kind == t && n > 1 {
		total += n - 1
	}
	return total
}

// spare returns how much a cell can lose.
func (l *Layout[P]) spare(c *Cell[P], t Type) uint32 {
	switch {
	case !c.HasTiled():
		return 0
	case c.kind == Leaf:
		size, least := c.g.size(t), l.paneMinimum(c, l.root, t)
		if size > least {
			return size - least
		}
		return 0
	case c.kind == t:
		n := uint32(0)
		for child := range c.tiled() {
			n += l.spare(child, t)
		}
		return n
	}
	n := ^uint32(0)
	for child := range c.tiled() {
		n = min(n, l.spare(child, t))
	}
	return n
}

// mostSpare returns the child with the most space above its minimum, and that
// space.
func (l *Layout[P]) mostSpare(root, c, except *Cell[P]) (found *Cell[P], most uint32) {
	for child := range c.tiled() {
		if child == except {
			continue
		}
		size, least := child.g.size(c.kind), l.treeMinimum(child, root, c.kind)
		if size > least && size-least > most {
			found, most = child, size-least
		}
	}
	return found, most
}

// fitCell makes the children fill a cell, each with at least its minimum.
func (l *Layout[P]) fitCell(root, c *Cell[P]) bool {
	if c.kind == Leaf {
		return false
	}
	t := c.kind
	size, across := c.g.size(t), c.g.size(t.cross())
	changed := false
	var last *Cell[P]
	total := uint32(0)
	for child := range c.tiled() {
		if child.g.size(t.cross()) != across {
			child.setAlong(t.cross(), across)
			changed = true
		}
		if last != nil {
			total++
		}
		total += child.g.size(t)
		last = child
	}
	if last == nil {
		return changed
	}
	if total < size {
		last.setAlong(t, last.g.size(t)+size-total)
		changed = true
	}
	for total > size {
		o, most := l.mostSpare(root, c, nil)
		if o == nil {
			break
		}
		need := min(total-size, most)
		o.setAlong(t, o.g.size(t)-need)
		total -= need
		changed = true
	}
	for child := range c.tiled() {
		least := l.treeMinimum(child, root, t)
		for child.g.size(t) < least {
			o, most := l.mostSpare(root, c, child)
			if o == nil {
				break
			}
			need := min(least-child.g.size(t), most)
			o.setAlong(t, o.g.size(t)-need)
			child.setAlong(t, child.g.size(t)+need)
			changed = true
		}
	}
	for _, child := range c.children {
		if child.kind != Leaf && child.HasTiled() && l.fitCell(root, child) {
			changed = true
		}
	}
	return changed
}

// Fit makes each cell of the full tree large enough for separate borders, and
// the tree larger when it must. It returns whether a size changed. After it,
// the caller compares the size of FullRoot with the size of the window, as
// options_fit_window of C tmux does.
func (l *Layout[P]) Fit() bool {
	root := l.FullRoot()
	if !l.Settings.SeparateBorders || !root.HasTiled() {
		return false
	}
	changed := false
	for _, t := range []Type{LeftRight, TopBottom} {
		if least := l.treeMinimum(root, root, t); root.g.size(t) < least {
			root.g.setSize(t, least)
			changed = true
		}
	}
	if l.fitCell(root, root) {
		changed = true
	}
	root.fixAllOffsets()
	return changed
}

// FixOffsets places the cells by their sizes.
func (l *Layout[P]) FixOffsets() { l.root.fixAllOffsets() }

// ApplyBorders returns what separate borders leave of the place g of a cell
// of the tree root.
func (l *Layout[P]) ApplyBorders(root, c *Cell[P], g Geometry) Geometry {
	return l.applyBorders(root, c, g.internal()).export()
}

func (l *Layout[P]) applyBorders(root, c *Cell[P], g geometry) geometry {
	if c == nil || root == nil {
		return g
	}
	if n := l.separateBorders(root, c, LeftRight); n != 0 && g.sx >= n+PaneMinimum {
		g.x++
		g.sx -= n
	}
	if n := l.separateBorders(root, c, TopBottom); n != 0 && g.sy >= n+PaneMinimum {
		g.y++
		g.sy -= n
	}
	return g
}

// PaneGeometry returns the place of the content of a pane. With unzoomed, it
// is the place that the pane has without the zoom. ok is false when the pane
// has no cell.
func (l *Layout[P]) PaneGeometry(p P, unzoomed bool) (g Geometry, ok bool) {
	c, root := l.cells[p], l.root
	hidden := unzoomed && l.fullCells[p] != nil
	if unzoomed {
		root = l.FullRoot()
	}
	if hidden {
		c = l.fullCells[p]
	}
	if c == nil {
		return Geometry{}, false
	}
	i := c.g
	state := p.LayoutState()
	if unzoomed || !l.isZoomed || !state.ModeFillsWindow {
		i = l.applyBorders(root, c, i)
	}
	status, scrollbar := l.PaneStatus(p), l.ReservesScrollbar(p)
	if hidden {
		status, scrollbar = l.Status(), l.Settings.Scrollbars && !state.Alternate
	}
	if !c.floating && !l.Settings.SeparateBorders && c.NeedsStatusLine(root, status) {
		if status == StatusTop {
			i.y++
		}
		if i.sy > 1 {
			i.sy--
		}
	}
	if scrollbar {
		width := int32(max(state.ScrollbarWidth, 1) + max(state.ScrollbarPad, 0))
		if int32(i.sx)-width < PaneMinimum {
			width = int32(i.sx) - PaneMinimum
		}
		i.sx -= uint32(width)
		if l.Settings.ScrollbarsLeft {
			i.x += width
		}
	}
	return i.export(), true
}

// FixPanes gives each pane the place of its cell. It returns whether one moved.
func (l *Layout[P]) FixPanes() bool {
	var none P
	return l.fixPanes(none)
}

func (l *Layout[P]) fixPanes(skip P) bool {
	changed := false
	for _, p := range l.window.Panes() {
		if p == skip {
			continue
		}
		if g, ok := l.PaneGeometry(p, false); ok && g != p.Geometry() {
			p.SetGeometry(g)
			changed = true
		}
	}
	if changed {
		l.window.Invalidate()
	}
	return changed
}

// clampFloating moves the floating panes into a window of a new size, and
// makes one smaller that does not fit.
func (l *Layout[P]) clampFloating(sx, sy uint32) {
	for _, p := range l.window.Panes() {
		c := l.cells[p]
		if !c.IsFloating() {
			continue
		}
		pad := uint32(0)
		if l.HasBorder(p) {
			pad = 1
		}
		c.g.sx, c.g.x = clamp(c.g.sx, c.g.x, sx, pad)
		c.g.sy, c.g.y = clamp(c.g.sy, c.g.y, sy, pad)
	}
}

func clamp(size uint32, offset int32, limit, pad uint32) (uint32, int32) {
	room := uint32(0)
	if limit > 2*pad {
		room = limit - 2*pad
	}
	if size > room {
		size = max(room, PaneMinimum)
	}
	// An offset below zero is a large number here, as in C. So a pane that is
	// far out on the left comes back on the right.
	if uint32(offset)+size+pad > limit {
		if size+2*pad >= limit {
			offset = int32(pad)
		} else {
			offset = int32(limit - size - pad)
		}
	}
	return size, offset
}

// Resize gives the window a new size. The window gets no smaller than its
// tiled panes need. The caller ends a zoom first, and it sends the events.
func (l *Layout[P]) Resize(width, height int) {
	sx := uint32(min(max(width, WindowMinimum), WindowMaximum))
	sy := uint32(min(max(height, WindowMinimum), WindowMaximum))
	l.resizeTree(sx, sy)
	if l.root.HasTiled() {
		sx, sy = max(sx, l.root.g.sx), max(sy, l.root.g.sy)
	}
	l.resizeWindow(sx, sy)
}

func (l *Layout[P]) resizeTree(sx, sy uint32) {
	c := l.root
	if c == nil {
		return
	}
	if !c.HasTiled() {
		if c.kind != Leaf {
			c.set(geometry{sx: sx, sy: sy})
		}
		l.clampFloating(sx, sy)
		l.FixPanes()
		return
	}
	// The tree can be larger than the window, when the panes are at their
	// minimum. Then only the difference to the new size counts.
	for _, t := range []Type{LeftRight, TopBottom} {
		size := sx
		if t == TopBottom {
			size = sy
		}
		change, limit := int32(size-c.g.size(t)), int32(l.spare(c, t))
		if change < 0 && change < -limit {
			change = -limit
		}
		if limit == 0 && size <= c.g.size(t) {
			change = 0
		}
		if change != 0 {
			l.adjust(c, t, change)
		}
	}
	l.FixOffsets()
	l.clampFloating(sx, sy)
	l.FixPanes()
}

// Zoom shows only p, and the floating panes that stay on top of it. The caller
// makes sure that no pane is zoomed. It then changes its stack, and sends the
// events.
func (l *Layout[P]) Zoom(p P) {
	l.fullRoot, l.fullCells = l.root, l.cells
	l.root, l.cells = nil, map[P]*Cell[P]{}
	l.zoomed = p
	l.initPane(p)
	for _, o := range l.window.Panes() {
		if c := l.fullCells[o]; o != p && c.IsFloating() && o.LayoutState().AlwaysOnTop {
			l.Assign(l.floatingCell(p, c.g), o)
		}
	}
	l.isZoomed = true
}

// IsZoomed reports whether a pane is zoomed.
func (l *Layout[P]) IsZoomed() bool { return l.isZoomed }

// Zoomed returns the pane that is zoomed, or the zero value.
func (l *Layout[P]) Zoomed() P { return l.zoomed }

// Unzoom goes back to the tree of all panes, and returns the pane that was
// zoomed. The caller then raises that pane if it floats and is active, or
// lowers it if it floats and is not. After that it calls FixPanes, and sends
// the events.
func (l *Layout[P]) Unzoom() P {
	var none P
	p := l.zoomed
	if !l.isZoomed {
		return none
	}
	for _, o := range l.window.Panes() {
		// The user can move a pane over the zoomed one.
		if c, full := l.cells[o], l.fullCells[o]; o != p && c != nil && full != nil && o.LayoutState().AlwaysOnTop {
			full.g, full.lastFloating = c.g, c.lastFloating
		}
	}
	l.root, l.cells = l.fullRoot, l.fullCells
	l.fullRoot, l.fullCells = nil, nil
	l.zoomed, l.isZoomed = none, false
	return p
}
