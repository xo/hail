/*
 * Copyright (c) 2026 Nicholas Marriott <nicholas.marriott@gmail.com>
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

// This file translates the part of screen-redraw.c of tmux that remembers which
// parts of a window must be drawn again.

package server

import "github.com/xo/hail/guests/tmux/internal/screen"

// damageMax is the most areas that a window remembers. With more, they become
// one.
const damageMax = 16

// damage is an area of a window to draw again.
type damage struct {
	area
	// scroll says that only the images of the area moved with the text.
	scroll bool
}

// redrawState is what the drawing knows about a window.
type redrawState struct {
	// generation counts the changes of the place of the panes.
	generation uint64
	damage     []damage

	// scrolls counts the scrolls with images, and scrolling is set until the
	// damage of the last one is drawn.
	scrolls   uint64
	scrolling bool
}

// scrollResult is what a client did with the last scroll with images.
type scrollResult struct {
	window *window
	scroll uint64
	failed bool
}

// invalidateScene says that the panes of the window moved.
func (w *window) invalidateScene() {
	w.redraw.generation++
	w.flags |= windowUpdatePointer
}

func (w *window) hasDamage() bool { return len(w.redraw.damage) > 0 }

func (w *window) clearDamage() {
	w.redraw.damage = w.redraw.damage[:0]
	w.redraw.scrolling = false
}

func (a area) union(o area) area {
	x, y := min(a.x, o.x), min(a.y, o.y)
	return area{x, y, max(a.x+a.width, o.x+o.width) - x, max(a.y+a.height, o.y+o.height) - y}
}

// intersect returns the common part, which can have no cells.
func (a area) intersect(o area) area {
	x, y := max(a.x, o.x), max(a.y, o.y)
	return area{
		x, y,
		max(min(a.x+a.width, o.x+o.width)-x, 0), max(min(a.y+a.height, o.y+o.height)-y, 0),
	}
}

func (a area) isEmpty() bool { return a.width <= 0 || a.height <= 0 }

// damageArea draws an area of the window again later.
func (w *window) damageArea(a area) { w.addDamage(a, false) }

func (w *window) addDamage(a area, scroll bool) {
	if a = a.intersect(area{0, 0, w.width, w.height}); a.isEmpty() {
		return
	}
	list := w.redraw.damage
	for i := range list {
		d := &list[i]
		if a.x > d.x+d.width || d.x > a.x+a.width || a.y > d.y+d.height || d.y > a.y+a.height {
			continue
		}
		// One area for both must not draw much more than two.
		u := a.union(d.area)
		if u.width*u.height > 2*(a.width*a.height+d.width*d.height) {
			continue
		}
		d.area, d.scroll = u, d.scroll && scroll
		return
	}
	list = append(list, damage{a, scroll})
	if len(list) > damageMax {
		for _, d := range list[1:] {
			list[0].area = list[0].union(d.area)
			list[0].scroll = list[0].scroll && d.scroll
		}
		list = list[:1]
	}
	w.redraw.damage = list
}

// DamageScroll is Damage for an area with images that scrolls. A client whose
// terminal moved the images does not draw it.
func (p *pane) DamageScroll(x, y, sx, sy int) {
	r := &p.window.redraw
	if !r.scrolling {
		r.scrolls++
		r.scrolling = true
	}
	p.window.addDamage(area{p.x + x, p.y + y, sx, sy}, true)
}

// Scrolled remembers whether the terminal scrolled for a command.
func (t *clientTTY) Scrolled(_ *screen.Command, failed bool) {
	if t.drawing == nil {
		return
	}
	w := t.drawing.window
	if !w.redraw.scrolling {
		return
	}
	if t.scroll.window != w || t.scroll.scroll != w.redraw.scrolls {
		t.scroll = scrollResult{window: w, scroll: w.redraw.scrolls}
	}
	t.scroll.failed = t.scroll.failed || failed
}

// scrolledImages reports whether the terminal moved the images of the damage.
func (t *clientTTY) scrolledImages(w *window) bool {
	return t.images.out.Scrolls() && t.scroll.window == w && t.scroll.scroll == w.redraw.scrolls && !t.scroll.failed
}
