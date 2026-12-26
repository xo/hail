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

package server

import (
	"fmt"
	"math"
	"slices"

	"github.com/xo/hail/guests/tmux/internal/layout"
)

// The values of the option window-size.
const (
	windowSizeLargest = iota
	windowSizeSmallest
	windowSizeManual
	windowSizeLatest
)

// resizeAll changes the size of the window and of its panes.
func (w *window) resizeAll(size windowSize) {
	s := w.srv
	oldWidth, oldHeight := w.width, w.height
	width := min(max(size.width, layout.WindowMinimum), layout.WindowMaximum)
	height := min(max(size.height, layout.WindowMinimum), layout.WindowMaximum)
	zoomed := w.zoomedPane()
	if zoomed != nil {
		w.unzoom(true)
	}
	w.layout.Resize(width, height)
	// The window gets no smaller than its layout.
	if root := w.layout.Root(); root.IsTiled() || root.HasTiled() {
		g := root.Geometry()
		width, height = max(width, g.Width), max(height, g.Height)
	}
	w.resize(windowSize{width, height, size.xpixel, size.ypixel})
	if w.hasPane(zoomed) {
		w.zoom(zoomed)
	}
	s.updateWindowOffset(w)
	w.redrawAll()
	s.fireWindow("window-layout-changed", w)

	p := &payload{}
	p.setTarget(targetOfWindow(w, 0))
	p.setWindow("window", w)
	p.setInt("width", w.width)
	p.setInt("height", w.height)
	p.setInt("old_width", oldWidth)
	p.setInt("old_height", oldHeight)
	s.fire("window-resized", p)
	w.flags &^= windowResize
}

// sizeIgnored reports whether the size of the client does not count.
func (c *client) sizeIgnored() bool {
	if c.session == nil || c.flags&clientUnattached != 0 {
		return true
	}
	if c.flags&clientIgnoreSize != 0 && slices.ContainsFunc(c.srv.clients, func(o *client) bool {
		return o.session != nil && o.flags&(clientUnattached|clientIgnoreSize) == 0
	}) {
		return true
	}
	return c.flags&clientControl != 0 && c.flags&(clientSizeChanged|clientWindowSizeChanged) == 0
}

// usableSize returns the size of the terminal without the status lines.
func (c *client) usableSize() windowSize {
	width, height := c.tty.size()
	xpixel, ypixel := c.tty.pixels()
	return windowSize{width - c.sideStatusWidth(), height - c.statusLines(), xpixel, ypixel}
}

// sizeRequest asks for the size that the clients give a window.
type sizeRequest struct {
	kind   int
	client *client
	// window can be nil.
	window *window
	skip   func(*client) bool
}

func (r *sizeRequest) counts(c *client) bool {
	return c == r.client || !c.sizeIgnored() && !r.skip(c)
}

// calculateSize returns the size that the clients give a window, or false when
// no client gives one.
func (s *server) calculateSize(r sizeRequest) (windowSize, bool) {
	size := windowSize{width: math.MaxInt32, height: math.MaxInt32}
	w := r.window
	switch {
	case r.kind == windowSizeLargest:
		size = windowSize{}
	case r.kind == windowSizeManual && w != nil:
		size = windowSize{w.manualWidth, w.manualHeight, w.xpixel, w.ypixel}
	}
	if r.kind != windowSizeManual {
		for _, c := range s.clients {
			if r.counts(c) && !r.notLatest(c) {
				size = size.with(r.kind, c, w)
			}
		}
	}
	if w != nil {
		// No size is larger than the one that a client gave this window.
		for _, c := range s.clients {
			if !r.counts(c) || c.flags&clientWindowSizeChanged == 0 {
				continue
			}
			if width, height, ok := c.control.windowSize(w.id); ok {
				if width != 0 {
					size.width = min(size.width, width)
				}
				if height != 0 {
					size.height = min(size.height, height)
				}
			}
		}
	}
	switch r.kind {
	case windowSizeManual:
		return size, w != nil
	case windowSizeLargest:
		return size, size.width != 0 && size.height != 0
	}
	return size, size.width != math.MaxInt32 && size.height != math.MaxInt32
}

// notLatest reports whether the client does not count, because another one of
// the window was used later.
func (r *sizeRequest) notLatest(c *client) bool {
	w := r.window
	if r.kind != windowSizeLatest || w == nil || c == w.latest {
		return false
	}
	n := 0
	for _, o := range w.srv.clients {
		if !o.sizeIgnored() && o.session.has(w) {
			n++
		}
	}
	return n > 1
}

func (size windowSize) with(kind int, c *client, w *window) windowSize {
	u := c.usableSize()
	if w != nil {
		if width, height, ok := c.control.windowSize(w.id); ok && width != 0 && height != 0 {
			u.width, u.height = width, height
		}
	}
	if kind == windowSizeLargest {
		size.width, size.height = max(size.width, u.width), max(size.height, u.height)
	} else {
		size.width, size.height = min(size.width, u.width), min(size.height, u.height)
	}
	if u.xpixel > size.xpixel && u.ypixel > size.ypixel {
		size.xpixel, size.ypixel = u.xpixel, u.ypixel
	}
	return size
}

// defaultWindowSize returns the size of a new window. The client and the window
// can be nil. The kind -1 is the one of the options.
func (s *server) defaultWindowSize(c *client, ses *session, w *window, kind int) windowSize {
	if kind == -1 {
		kind = int(s.windowOptions.Number("window-size"))
	}
	var size windowSize
	if kind == windowSizeLatest && c != nil && !c.sizeIgnored() {
		size = c.usableSize()
	} else {
		if c != nil && c.flags&clientControl != 0 {
			c = nil
		}
		var ok bool
		size, ok = s.calculateSize(sizeRequest{kind: kind, client: c, window: w, skip: func(c *client) bool {
			if w != nil {
				return !c.session.has(w)
			}
			return c.session != ses
		}})
		if !ok {
			size.width, size.height = 80, 24
			var width, height int
			if n, _ := fmt.Sscanf(ses.options.Text("default-size"), "%dx%d", &width, &height); n == 2 {
				size.width, size.height = width, height
			}
		}
	}
	size.width = min(max(size.width, layout.WindowMinimum), layout.WindowMaximum)
	size.height = min(max(size.height, layout.WindowMinimum), layout.WindowMaximum)
	return size
}

// recalculateSize gives the window the size that its clients ask for. Without
// now, a window that no client shows gets it later.
func (w *window) recalculateSize(now bool) {
	s := w.srv
	if w.active == nil {
		return // it ends soon
	}
	kind := int(w.options.Number("window-size"))
	onlyCurrent := w.options.Flag("aggressive-resize")
	size, changed := s.calculateSize(sizeRequest{kind: kind, window: w, skip: func(c *client) bool {
		switch {
		case c.session.current == nil:
			return true
		case onlyCurrent:
			return c.session.current.window != w
		}
		return !c.session.has(w)
	}})
	if size.xpixel == 0 {
		size.xpixel = defaultXPixel
	}
	if size.ypixel == 0 {
		size.ypixel = defaultYPixel
	}
	old := windowSize{w.width, w.height, w.xpixel, w.ypixel}
	if w.flags&windowResize != 0 {
		old = w.wanted
	}
	switch {
	case !changed || !now && size == old:
		s.updateWindowOffset(w)
	case now || kind == windowSizeManual:
		w.resizeAll(size)
	default:
		w.wanted = size
		w.flags |= windowResize
		s.updateWindowOffset(w)
	}
}

func (s *server) recalculateSizes() { s.recalculateSizesNow(false) }

func (s *server) recalculateSizesNow(now bool) {
	for _, ses := range s.sessions {
		ses.attached = 0
		ses.updateStatusCache()
	}
	for _, c := range s.clients {
		ses := c.session
		if ses == nil {
			continue
		}
		if c.flags&clientUnattached == 0 {
			ses.attached++
		}
		width, height := c.tty.size()
		c.flags &^= clientStatusOff | clientSideStatusOff
		if height <= ses.status.lines || c.flags&clientControl != 0 {
			c.flags |= clientStatusOff
		}
		if ses.status.sideAt != -1 && width <= ses.status.sideWidth {
			c.flags |= clientSideStatusOff
		}
	}
	for _, w := range slices.Clone(s.windows) {
		w.recalculateSize(now)
	}
}
