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

// This file translates window-visible.c of tmux.

package server

import (
	"slices"

	"github.com/xo/hail/guests/tmux/internal/screen"
)

// Visible returns the parts of n columns of a row that are in the window and
// that no menu and no other pane covers. x and y count from the top left of the
// pane, and so do the parts.
func (p *pane) Visible(x, y, n int) []screen.Span {
	p.spans = p.visibleInWindow(p.spans[:0], p.x+x, p.y+y, n)
	for i := range p.spans {
		p.spans[i].X -= p.x
	}
	return p.spans
}

// cellVisible reports whether nothing covers a place of the window that belongs
// to the pane.
func (p *pane) cellVisible(x, y int) bool {
	p.spans = p.visibleInWindow(p.spans[:0], x, y, 1)
	return len(p.spans) > 0
}

// visibleInWindow is Visible for places of the window. It adds to spans, which
// is empty.
func (p *pane) visibleInWindow(spans []screen.Span, x, y, n int) []screen.Span {
	w := p.window
	if x < 0 {
		n, x = n+x, 0
	}
	n = min(n, w.width-x)
	if y < 0 || y >= w.height || n <= 0 {
		return spans
	}
	spans = append(spans, screen.Span{X: x, N: n})
	if w.menu != nil {
		if a := w.menu.area(); y >= a.y && y < a.y+a.height {
			spans = cutSpans(spans, a.x, a.width)
		}
	}
	for i := slices.Index(w.front, p) - 1; i >= 0; i-- {
		if from, to, ok := w.front[i].covers(y); ok {
			spans = cutSpans(spans, from, to-from+1)
		}
	}
	return spans
}

// covers returns the first and the last column that the pane and its border
// take in a row of the window.
func (p *pane) covers(y int) (from, to int, ok bool) {
	if !p.isVisible() {
		return 0, 0, false
	}
	w := p.window
	floating := p.isFloatingUnzoomed()
	if floating && p.borderLines() == paneLinesNone {
		from, to = max(p.x, 0), min(p.x+p.width, w.width)-1
		return from, to, y >= p.y && y < p.y+p.height && to >= 0 && from <= to
	}
	top, bottom := max(p.y-1, 0), p.y+p.height
	if y < top || y > bottom || !floating && (y == top || y == bottom) {
		return 0, 0, false
	}
	bar := 0
	if p.scrollbarReserve() {
		bar = p.scrollbarStyle.Width + p.scrollbarStyle.Pad
	}
	from, to = p.x-1, p.x+p.width
	if w.scrollbarsPosition == scrollbarsLeft {
		from -= bar
	} else {
		to += bar
	}
	from = max(from, 0)
	if to > w.width {
		to = w.width - 1
	}
	return from, to, to >= 0 && from <= to
}

// cutSpans takes n columns from x out of the spans.
func cutSpans(spans []screen.Span, x, n int) []screen.Span {
	if n <= 0 {
		return spans
	}
	for i := 0; i < len(spans); i++ {
		s := spans[i]
		end, right := s.X+s.N, x+n
		if right <= s.X || x >= end {
			continue
		}
		before, after := screen.Span{X: s.X, N: x - s.X}, screen.Span{X: right, N: end - right}
		switch {
		case before.N > 0 && after.N > 0:
			spans[i] = before
			i++
			spans = slices.Insert(spans, i, after)
		case before.N > 0:
			spans[i] = before
		case after.N > 0:
			spans[i] = after
		default:
			spans = slices.Delete(spans, i, i+1)
			i--
		}
	}
	return spans
}

// IsObscured reports whether a menu or another pane covers a part of the pane,
// or a part of it is outside the window.
func (p *pane) IsObscured() bool {
	w := p.window
	own := area{p.x, p.y, p.width, p.height}
	if w.menu != nil && !w.menu.area().intersect(own).isEmpty() {
		return true
	}
	if own.intersect(area{0, 0, w.width, w.height}) != own {
		return true
	}
	for i := slices.Index(w.front, p) - 1; i >= 0; i-- {
		if w.front[i].overlaps(p) {
			return true
		}
	}
	return false
}
