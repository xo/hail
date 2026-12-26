/*
 * Copyright (c) 2007 Nicholas Marriott <nicholas.marriott@gmail.com>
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

// This file translates the selection of screen.c of tmux (D107).

package screen

import "github.com/xo/hail/guests/tmux/internal/grid"

// Selection is the selected area of a screen. The start is where the user
// began, and the end is the cursor, which can be before the start. The rows
// count from the top of the screen.
type Selection struct {
	StartX, StartY int
	EndX, EndY     int
	// Rectangle selects the same columns in each row.
	Rectangle bool
	// Emacs leaves out the last character, as the keys of emacs do.
	Emacs bool
	// Cell is the look of the selected cells.
	Cell grid.Cell
}

type selection struct {
	Selection
	hidden bool
	// clip and offset change a column of the screen to one of the text.
	clip, offset int
}

// SetSelection sets the selection and shows it. The offset of the columns
// stays.
func (s *Screen) SetSelection(sel Selection) {
	if s.selection == nil {
		s.selection = &selection{}
	}
	s.selection.Selection = sel
	s.selection.hidden = false
}

// SetSelectionOffset says that the text starts at the column clip of the
// screen, with its column offset. It does nothing without a selection.
func (s *Screen) SetSelectionOffset(clip, offset int) {
	if s.selection != nil {
		s.selection.clip, s.selection.offset = clip, offset
	}
}

// ClearSelection removes the selection.
func (s *Screen) ClearSelection() { s.selection = nil }

// HideSelection keeps the selection but does not show it.
func (s *Screen) HideSelection() {
	if s.selection != nil {
		s.selection.hidden = true
	}
}

// HasSelection reports whether there is a selection, which can be hidden.
func (s *Screen) HasSelection() bool { return s.selection != nil }

// IsSelected reports whether the cell at x and y is in the selection.
func (s *Screen) IsSelected(x, y int) bool {
	sel := s.selection
	if sel == nil || sel.hidden || x < sel.clip {
		return false
	}
	return sel.contains(x-sel.clip+sel.offset, y)
}

func (sel *Selection) contains(x, y int) bool {
	if y < min(sel.StartY, sel.EndY) || y > max(sel.StartY, sel.EndY) {
		return false
	}
	if sel.Rectangle {
		return x >= min(sel.StartX, sel.EndX) && x <= max(sel.StartX, sel.EndX)
	}

	// From here on, the end is after the start.
	firstX, lastX := sel.StartX, sel.EndX
	upward := sel.StartY > sel.EndY
	if upward || sel.StartY == sel.EndY && sel.EndX < sel.StartX {
		firstX, lastX = lastX, firstX
	}
	if y == min(sel.StartY, sel.EndY) && x < firstX {
		return false
	}
	if y != max(sel.StartY, sel.EndY) {
		return true
	}
	if upward && lastX == 0 {
		return false
	}
	if sel.Emacs {
		// The first column stays selected, as in C tmux.
		lastX = max(lastX-1, 0)
	}
	return x <= lastX
}

// SelectedCell returns c with the look of the selection. It reports false when
// no selection shows.
func (s *Screen) SelectedCell(c *grid.Cell) (grid.Cell, bool) {
	if s.selection == nil || s.selection.hidden {
		return *c, false
	}
	d := s.selection.Cell
	if d.FG.IsDefault() {
		d.FG = c.FG
	}
	if d.BG.IsDefault() {
		d.BG = c.BG
	}
	d.Data = c.Data
	d.Flags = c.Flags
	if d.Attr&grid.AttrNone != 0 {
		d.Attr |= c.Attr & grid.AttrCharset
	} else {
		d.Attr |= c.Attr
	}
	return d, true
}
