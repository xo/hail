/*
 * Copyright (c) 2009 Nicholas Marriott <nicholas.marriott@gmail.com>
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

// This file translates layout-set.c of tmux (D107).

package layout

import (
	"slices"
	"strings"

	"github.com/xo/hail/guests/tmux/internal/cmdlang"
)

// presetNames are the names of the preset layouts, in the order of the command
// next-layout.
func presetNames() []string {
	return []string{
		"even-horizontal", "even-vertical", "main-horizontal", "main-horizontal-mirrored",
		"main-vertical", "main-vertical-mirrored", "tiled",
	}
}

// Preset returns the number of the preset layout with a name, or with a name
// that only one of them starts with.
func Preset(name string) (number int, ok bool) {
	names := presetNames()
	if i := slices.Index(names, name); i >= 0 {
		return i, true
	}
	found := -1
	for i, s := range names {
		if strings.HasPrefix(s, name) {
			if found != -1 {
				return -1, false
			}
			found = i
		}
	}
	return found, found != -1
}

// LastPreset returns the number of the last preset layout, or -1.
func (l *Layout[P]) LastPreset() int { return l.preset }

// Select arranges the panes as a preset layout. With one tiled pane it does
// nothing. The caller ends a zoom first, also for NextPreset and
// PreviousPreset.
func (l *Layout[P]) Select(number int) {
	number = min(max(number, 0), len(presetNames())-1)
	l.preset = number
	if l.root == nil || l.root.count(false) <= 1 {
		return
	}
	switch number {
	case 0:
		l.arrangeEven(LeftRight)
	case 1:
		l.arrangeEven(TopBottom)
	case 2:
		l.arrangeMain(TopBottom, false)
	case 3:
		l.arrangeMain(TopBottom, true)
	case 4:
		l.arrangeMain(LeftRight, false)
	case 5:
		l.arrangeMain(LeftRight, true)
	default:
		l.arrangeTiled()
	}
	l.Fit()
	l.FixOffsets()
	l.FixPanes()
	l.resizeWindow(l.root.g.sx, l.root.g.sy)
	l.window.Changed()
	l.window.Redraw()
}

// NextPreset arranges the panes as the preset layout after the last one.
func (l *Layout[P]) NextPreset() { l.Select((l.preset + 1) % len(presetNames())) }

// PreviousPreset arranges the panes as the preset layout before the last one.
func (l *Layout[P]) PreviousPreset() {
	if l.preset <= 0 {
		l.Select(len(presetNames()) - 1)
		return
	}
	l.Select(l.preset - 1)
}

// arranged is the cells of the panes, for a new tree.
func (l *Layout[P]) arranged() []*Cell[P] {
	cells := make([]*Cell[P], 0, len(l.cells))
	for _, p := range l.window.Panes() {
		if c := l.cells[p]; c != nil {
			if c.parent != nil {
				c.saved.geometry = unset()
			}
			cells = append(cells, c)
		}
	}
	return cells
}

// newRoot starts a new tree.
func (l *Layout[P]) newRoot(g geometry, t Type) *Cell[P] {
	l.root = newCell[P](nil)
	l.root.set(g)
	l.root.makeNode(t)
	return l.root
}

func addFloating[P comparable](root *Cell[P], cells []*Cell[P]) {
	for _, c := range cells {
		if c.floating {
			root.add(c)
		}
	}
}

// atLeast returns the size that n panes need, or size when it is larger.
func atLeast(n, size uint32) uint32 { return max(n*(PaneMinimum+1)-1, size) }

func (l *Layout[P]) arrangeEven(t Type) {
	cells, n := l.arranged(), uint32(l.root.count(false))
	g := geometry{sx: l.sx, sy: l.sy}
	g.setSize(t, atLeast(n, g.size(t)))
	root := l.newRoot(g, t)
	for _, c := range cells {
		root.add(c)
		if !c.floating {
			c.g.sx, c.g.sy = l.sx, l.sy
		}
	}
	l.spread(root)
}

// mainSizes returns the size of the main pane and of the other panes, from the
// options.
func (l *Layout[P]) mainSizes(t Type, mirrored bool) (first, other uint32) {
	mainOption, otherOption, fallback := l.Settings.MainPaneWidth, l.Settings.OtherPaneWidth, uint32(80)
	size := l.sx - 1
	if t == TopBottom {
		mainOption, otherOption, fallback = l.Settings.MainPaneHeight, l.Settings.OtherPaneHeight, 24
		size = l.sy - 1
	}
	var mainBorders, otherBorders uint32
	if l.Settings.SeparateBorders {
		// The pane at the edge of the window has one border more.
		mainBorders, otherBorders = 1, 2
		if mirrored {
			mainBorders, otherBorders = 2, 1
		}
	}
	if size > mainBorders+otherBorders {
		size -= mainBorders + otherBorders
	} else {
		size = 0
	}

	n, err := cmdlang.ParsePercentage(mainOption, 0, int64(size), int64(size), nil)
	first = uint32(n)
	if err != nil {
		first = fallback
	}
	if first+PaneMinimum >= size {
		first, other = PaneMinimum, PaneMinimum
		if size > 2*PaneMinimum {
			first = size - PaneMinimum
		}
	} else {
		n, err = cmdlang.ParsePercentage(otherOption, 0, int64(size), int64(size), nil)
		other = uint32(n)
		if err != nil || other == 0 || other > size || size-other < first {
			other = size - first
		} else {
			first = size - other
		}
	}
	return first + mainBorders, other + otherBorders
}

// arrangeMain puts one large pane first, or last when mirrored, and the others
// in a line beside it. t is the direction of the root.
func (l *Layout[P]) arrangeMain(t Type, mirrored bool) {
	cells, n := l.arranged(), uint32(l.root.count(false)-1)
	first, others := l.mainSizes(t, mirrored)
	across := l.sx
	if t == LeftRight {
		across = l.sy
	}
	across = atLeast(n, across)
	sized := func(size uint32) geometry {
		g := geometry{sx: across, sy: across}
		g.setSize(t, size)
		return g
	}
	root := l.newRoot(sized(first+others+1), t)

	var main, second *Cell[P]
	for _, c := range cells {
		if c.floating {
			continue
		}
		if main == nil {
			main = c
		} else if second == nil {
			second = c
		}
	}
	main.parent = root
	main.set(sized(first))
	root.add(main)
	at := 1
	if mirrored {
		at = 0
	}

	if n == 1 {
		root.insert(at, second)
		second.set(sized(others))
		addFloating(root, cells)
		return
	}

	// The generation of a cell counts its sizes, so this order is that of C.
	line := newCell(root)
	if t == TopBottom {
		line.set(sized(others))
		line.makeNode(LeftRight)
	} else {
		line.makeNode(TopBottom)
		line.set(sized(others))
	}
	root.insert(at, line)
	for _, c := range cells {
		if c == main {
			continue
		}
		line.add(c)
		if !c.floating {
			g := sized(others)
			g.setSize(t.cross(), PaneMinimum)
			c.set(g)
		}
	}
	l.spread(line)
}

func (l *Layout[P]) arrangeTiled() {
	cells, n := l.arranged(), uint32(l.root.count(false))
	most := uint32(l.Settings.TiledMaxColumns)
	least := uint32(l.Settings.TiledMinColumns)
	if most > 0 {
		least = min(least, most)
	}
	rows, columns := uint32(1), uint32(1)
	for rows*columns < n {
		if columns >= least {
			rows++
		}
		if rows*columns < n && (most == 0 || columns < most) {
			columns++
		}
	}
	part := func(size, n uint32) uint32 {
		// Without this, the size wraps around in a window that is too small.
		// C tmux makes the window billions of cells large then, and dies.
		if size < n {
			return PaneMinimum
		}
		return max((size-(n-1))/n, PaneMinimum)
	}
	width, height := part(l.sx, columns), part(l.sy, rows)
	root := l.newRoot(geometry{
		sx: max((width+1)*columns-1, l.sx), sy: max((height+1)*rows-1, l.sy),
	}, TopBottom)

	var tiled []*Cell[P]
	for _, c := range cells {
		if !c.floating {
			tiled = append(tiled, c)
		}
	}
	for len(tiled) > 0 {
		// A row of one pane is the pane itself.
		if len(tiled) == 1 || columns == 1 {
			root.add(tiled[0])
			tiled[0].set(geometry{sx: l.sx, sy: height})
			tiled = tiled[1:]
			continue
		}
		row := newCell(root)
		row.makeNode(LeftRight)
		row.set(geometry{sx: l.sx, sy: height})
		root.add(row)
		count := min(int(columns), len(tiled))
		for _, c := range tiled[:count] {
			row.add(c)
			c.set(geometry{sx: width, sy: height})
		}
		tiled = tiled[count:]
		if used := uint32(count)*(width+1) - 1; l.sx > used {
			l.adjust(row.children[count-1], LeftRight, int32(l.sx-used))
		}
	}
	if used := rows*height + rows - 1; l.sy > used {
		l.adjust(root.children[len(root.children)-1], TopBottom, int32(l.sy-used))
	}
	addFloating(root, cells)
}
