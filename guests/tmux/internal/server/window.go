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
	"slices"
	"strings"
	"time"

	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/layout"
	"github.com/xo/hail/guests/tmux/internal/options"
)

// The size of a cell in pixels when no terminal gives one.
const (
	defaultXPixel = 16
	defaultYPixel = 32
)

type windowFlags uint16

const (
	windowBell windowFlags = 1 << iota
	windowActivity
	windowSilence
	windowZoomed
	windowWasZoomed
	windowResize
	windowUpdatePointer

	windowAlertFlags = windowBell | windowActivity | windowSilence
)

// window is a set of panes with a layout.
type window struct {
	srv *server
	id  uint32
	// latest is the client that used the window last.
	latest *client

	name      string
	nameTimer *timer
	nameTime  time.Time

	alertsTimer  *timer
	offsetTimer  *timer
	alertsQueued bool

	activity, created time.Time

	active *pane
	// modal is a pane that keeps all input until it closes.
	modal, modalLast *pane
	wasZoomed        *pane
	// last holds the panes that were active, the newest first.
	last []*pane
	// panes is in the order of the index, and front in the order from the
	// front to the back.
	panes, front []*pane

	layout    *layout.Layout[*pane]
	oldLayout string

	width, height             int
	manualWidth, manualHeight int
	xpixel, ypixel            int
	// wanted is the size that a resize brings later.
	wanted windowSize

	redraw redrawState

	menu                 *menu
	menuLastX, menuLastY int

	scrollbars         int
	scrollbarsPosition int

	insideCell, outsideCell grid.Cell
	flags                   windowFlags
	options                 *options.Set
	// links are the places of the window in the sessions, the oldest first.
	links []*link
}

type windowSize struct{ width, height, xpixel, ypixel int }

func (w *window) logf(format string, args ...any) {
	w.srv.log.Printf("@%d "+format, append([]any{w.id}, args...)...)
}

// windowByID returns the window that @NUMBER names, or nil.
func (s *server) windowByID(text string) *window {
	id, ok := parseID('@', text)
	if !ok {
		return nil
	}
	return s.findWindow(id)
}

func (s *server) searchWindow(id uint32) (int, bool) {
	return slices.BinarySearchFunc(s.windows, id, func(w *window, id uint32) int { return int(int64(w.id) - int64(id)) })
}

func (s *server) findWindow(id uint32) *window {
	if i, ok := s.searchWindow(id); ok {
		return s.windows[i]
	}
	return nil
}

func (w *window) updateActivity() {
	w.activity = time.Now()
	w.queueAlerts(windowActivity)
}

func (s *server) newWindow(size windowSize) *window {
	w := &window{
		srv: s, id: s.nextWindow, width: size.width, height: size.height,
		manualWidth: size.width, manualHeight: size.height, options: s.windowOptions.NewChild(),
	}
	w.setPixels(size.xpixel, size.ypixel)
	s.nextWindow++
	w.scrollbars = int(w.options.Number("pane-scrollbars"))
	w.scrollbarsPosition = int(w.options.Number("pane-scrollbars-position"))
	w.layout = w.newLayout()
	s.windows = append(s.windows, w) // the numbers only grow
	w.invalidateScene()
	w.created = time.Now()
	w.updateActivity()
	w.logf("create %dx%d (%dx%d)", w.width, w.height, w.xpixel, w.ypixel)
	return w
}

// setPixels sets the size of a cell. -1 keeps the size, and 0 is the default.
func (w *window) setPixels(x, y int) {
	switch x {
	case -1:
	case 0:
		w.xpixel = defaultXPixel
	default:
		w.xpixel = x
	}
	switch y {
	case -1:
	case 0:
		w.ypixel = defaultYPixel
	default:
		w.ypixel = y
	}
}

// unlink says that a session does not have the window any more. A window in no
// session ends.
func (w *window) unlink(l *link) {
	w.links = slices.DeleteFunc(w.links, func(o *link) bool { return o == l })
	w.releaseUnused()
}

// releaseUnused ends a window that is in no session.
func (w *window) releaseUnused() {
	if len(w.links) == 0 {
		w.srv.fireWindow("window-closed", w)
		w.destroy()
	}
}

func (w *window) destroy() {
	s := w.srv
	i, ok := s.searchWindow(w.id)
	if !ok {
		return
	}
	w.logf("destroyed")
	if w.flags&windowZoomed != 0 {
		w.flags &^= windowZoomed
		for _, p := range w.panes {
			p.flags &^= paneZoomed
		}
	}
	s.windows = slices.Delete(s.windows, i, i+1)
	w.destroyMenu()
	w.destroyPanes()
	w.redraw = redrawState{}
	w.nameTimer.stop()
	w.alertsTimer.stop()
	w.offsetTimer.stop()
	s.dropMonitors(w.options)
}

// setName gives the window a name, without what a terminal could take as a
// command. It keeps the name when the new one is not UTF-8.
func (w *window) setName(name string, untrusted bool) {
	clean, ok := cleanName(name, cleanFlags{untrusted: untrusted, noSlash: true})
	if !ok {
		return
	}
	old := w.name
	w.name = clean
	p := &payload{}
	p.setTarget(targetOfWindow(w, 0))
	p.setWindow("window", w)
	p.setString("old_name", old)
	p.setString("new_name", w.name)
	w.srv.fire("window-renamed", p)
}

func (w *window) resize(size windowSize) {
	w.width, w.height = size.width, size.height
	if w.menu != nil {
		w.menu.resize(w)
		w.redrawAll()
	}
	w.setPixels(size.xpixel, size.ypixel)
	w.logf("resize %dx%d (%dx%d)", w.width, w.height, w.xpixel, w.ypixel)
	w.invalidateScene()
}

func (w *window) hasPane(p *pane) bool { return p != nil && slices.Contains(w.panes, p) }

func (w *window) updateFocus() {
	if w != nil {
		w.active.updateFocus()
	}
}

// setActive makes p the active pane. It returns false when nothing changed.
func (w *window) setActive(p *pane, notify bool) bool {
	w.logf("active pane %%%d", p.id)
	if p == w.active || w.modal != nil && p != w.modal {
		return false
	}
	unzoomed := w.flags&windowZoomed != 0 && !p.isVisible()
	if unzoomed {
		w.unzoom(true)
	}
	s := w.srv
	old := w.active
	w.dropLast(p)
	w.pushLast(old)
	w.active = p
	p.activePoint = s.nextActivePoint
	s.nextActivePoint++
	p.flags |= paneChanged
	if s.options.Flag("focus-events") {
		old.updateFocus()
		p.updateFocus()
	}
	s.updateWindowOffset(w)
	if unzoomed {
		w.redrawAll()
	} else {
		// Only the borders of the two panes changed.
		w.redrawBorders()
		w.redrawStatus()
	}
	if notify {
		w.firePaneChanged(p, old)
	}
	return true
}

func (w *window) firePaneChanged(p, old *pane) {
	e := &payload{}
	e.setTarget(targetOfPane(p, 0))
	e.setWindow("window", w)
	e.setPane("pane", p)
	e.setPane("new_pane", p)
	if old != nil {
		e.setPane("old_pane", old)
	}
	w.srv.fire("window-pane-changed", e)
}

// redrawActiveSwitch marks the panes that look different when p becomes the
// active one.
func (w *window) redrawActiveSwitch(p *pane, raise bool) {
	if w.modal != nil && p != w.modal {
		return
	}
	if raise && p.isFloatingUnzoomed() && p != w.front[0] {
		p.raise()
	}
	if p == w.active {
		return
	}
	for _, p := range []*pane{p, w.active} {
		if p == nil {
			continue
		}
		a, b := &p.cachedCell, &p.cachedActiveCell
		if !a.LooksEqual(b) || p.cachedDim != p.cachedActiveDim ||
			p.palette.Get(a.FG) != p.palette.Get(b.FG) || p.palette.Get(a.BG) != p.palette.Get(b.BG) {
			p.flags |= paneRedraw
		}
	}
}

// paneAt returns the pane that a place of the window belongs to. A border
// belongs to the pane on its left or above it.
func (w *window) paneAt(x, y int) *pane {
	if w.modal != nil {
		if w.modal.contains(x, y) {
			return w.modal
		}
		return nil
	}
	for _, p := range w.front {
		if p.isFloating() && p.contains(x, y) {
			return p
		}
	}
	status := w.paneStatus()
	if status == paneStatusTop {
		// The line above a pane is its status line, and not the border of
		// the pane above.
		for _, p := range w.front {
			if !p.isVisible() || p.isFloatingUnzoomed() {
				continue
			}
			if a := p.fullArea(); x >= a.x && x <= a.x+a.width && y == a.y-1 {
				return p
			}
		}
	}
	separate := w.bordersSeparate()
	for _, p := range w.front {
		if !p.isVisible() {
			continue
		}
		a := p.fullArea()
		left, top, right, bottom := a.x, a.y, a.x+a.width, a.y+a.height
		switch {
		case p.isFloatingUnzoomed() && p.borderLines() == paneLinesNone:
			right--
			bottom--
		case p.isFloatingUnzoomed(), separate:
			left--
			top--
		case status == paneStatusTop:
			top--
		}
		if x >= left && x <= right && y >= top && y <= bottom {
			return p
		}
	}
	return nil
}

// paneAtName returns the pane at a named place, such as top-left, or nil.
func (w *window) paneAtName(name string) *pane {
	x, y := w.width/2, w.height/2
	top, bottom := 0, w.height-1
	switch w.paneStatus() {
	case paneStatusTop:
		top++
	case paneStatusBottom:
		bottom--
	}
	switch strings.ToLower(name) {
	case "top":
		y = top
	case "bottom":
		y = bottom
	case "left":
		x = 0
	case "right":
		x = w.width - 1
	case "top-left":
		x, y = 0, top
	case "top-right":
		x, y = w.width-1, top
	case "bottom-left":
		x, y = 0, bottom
	case "bottom-right":
		x, y = w.width-1, bottom
	default:
		return nil
	}
	if w.bordersSeparate() {
		if x == 0 {
			x = 1
		} else if x == w.width-1 && w.width > 1 {
			x = w.width - 2
		}
		if y == top {
			y = top + 1
		} else if y == bottom && bottom > top {
			y = bottom - 1
		}
	}
	return w.paneAt(x, y)
}

// fixFront sorts the panes from front to back after their places changed: the
// modal pane, then those that stay on top, then the others.
func (w *window) fixFront() {
	slices.SortStableFunc(w.front, func(a, b *pane) int { return w.frontRank(a) - w.frontRank(b) })
}

func (w *window) frontRank(p *pane) int {
	switch {
	case p == w.modal:
		return 0
	case p.flags&paneAlwaysOnTop != 0 && p.isFloating():
		return 1
	}
	return 2
}

// zoom makes p as large as the window and hides the other panes, except those
// that stay on top.
func (w *window) zoom(p *pane) bool {
	if w.flags&windowZoomed != 0 || len(w.panes) == 1 {
		return false
	}
	if a := w.active; a != p && (a == nil || a.flags&paneAlwaysOnTop == 0 || !a.isFloating()) {
		w.setActive(p, true)
	}
	p.flags |= paneZoomed
	floats := p.isFloating()
	w.layout.Zoom(p)
	if p != w.modal && floats {
		w.front = append(slices.DeleteFunc(w.front, func(o *pane) bool { return o == p }), p)
	}
	w.flags |= windowZoomed
	w.srv.fireWindow("window-zoomed", w)
	w.srv.fireWindow("window-layout-changed", w)
	w.invalidateScene()
	return true
}

func (w *window) unzoom(notify bool) bool {
	if w.flags&windowZoomed == 0 {
		return false
	}
	zoomed := w.layout.Unzoom()
	w.flags &^= windowZoomed
	for _, p := range w.panes {
		p.flags &^= paneZoomed
	}
	if zoomed != nil && zoomed.isFloating() {
		if zoomed == w.active {
			zoomed.raise()
		} else {
			zoomed.lower()
		}
	}
	w.layout.FixPanes()
	if notify {
		w.srv.fireWindow("window-unzoomed", w)
		w.srv.fireWindow("window-layout-changed", w)
	}
	w.invalidateScene()
	return true
}

// zoomedPane returns the pane that is zoomed, or nil.
func (w *window) zoomedPane() *pane {
	if w.flags&windowZoomed != 0 {
		return w.layout.Zoomed()
	}
	return nil
}

func (w *window) activeIsOverZoom() bool {
	return w.flags&windowZoomed != 0 && w.active != nil && w.active.flags&paneAlwaysOnTop != 0 && w.active.isFloating()
}

// pushZoom ends the zoom for the time of a command. With keep, popZoom brings it
// back. With always, popZoom zooms a window that was not zoomed too.
func (w *window) pushZoom(always, keep bool) bool {
	w.flags &^= windowWasZoomed
	w.wasZoomed = nil
	if keep && (always || w.flags&windowZoomed != 0) {
		w.flags |= windowWasZoomed
		w.wasZoomed = w.zoomedPane()
	}
	return w.unzoom(true)
}

func (w *window) popZoom() bool {
	if w.flags&windowWasZoomed == 0 {
		return false
	}
	p := w.wasZoomed
	w.flags &^= windowWasZoomed
	w.wasZoomed = nil
	a := w.active
	if a != nil && (a.flags&paneAlwaysOnTop == 0 || !a.isFloating()) || !w.hasPane(p) {
		p = a
	}
	return p != nil && w.zoom(p)
}

// addPane makes a pane next to other, or next to the active pane when other is
// nil.
func (w *window) addPane(other *pane, history int, flags spawnFlags) *pane {
	if other == nil {
		other = w.active
	}
	p := w.newPane(w.width, w.height, history)
	at := len(w.panes)
	switch {
	case at == 0:
	case flags&spawnBefore != 0:
		if at = 0; flags&spawnFullSize == 0 {
			at = slices.Index(w.panes, other)
		}
	case flags&(spawnFullSize|spawnFloating) == 0:
		at = slices.Index(w.panes, other) + 1
	}
	w.panes = slices.Insert(w.panes, at, p)
	if flags&spawnFloating == 0 {
		w.front = append(w.front, p)
	} else {
		if flags&spawnAlwaysOnTop != 0 {
			p.flags |= paneAlwaysOnTop
		}
		w.front = slices.Insert(w.front, 0, p)
		if flags&spawnModal == 0 {
			p.raise()
		}
	}
	w.invalidateScene()
	return p
}

func (w *window) forgetPane(p *pane) {
	if p == w.srv.marked.pane {
		w.srv.clearMarked()
	}
	if p == w.modalLast {
		w.modalLast = nil
	}
	if p == w.wasZoomed {
		w.wasZoomed = nil
	}
	w.dropLast(p)
	w.invalidateScene()
}

// lostPane finds another active pane before p goes away.
func (w *window) lostPane(p *pane) {
	w.logf("lost pane %%%d", p.id)
	modalLast := w.modalLast
	w.forgetPane(p)
	if p != w.active {
		if p == w.modal {
			w.modal, w.modalLast = nil, nil
		}
		return
	}
	var next *pane
	if p == w.modal {
		if modalLast != p {
			next = modalLast
		}
		w.modal, w.modalLast = nil, nil
	}
	if !w.hasPane(next) {
		next = nil
		if len(w.last) > 0 {
			next = w.last[0]
		} else if i := slices.Index(w.panes, p); i > 0 {
			next = w.panes[i-1]
		} else if i+1 < len(w.panes) {
			next = w.panes[i+1]
		}
	}
	if w.active = next; next != nil {
		w.dropLast(next)
		next.flags |= paneChanged
		w.firePaneChanged(next, p)
		w.updateFocus()
	}
}

// takePane removes p from the lists of the window and does not end it.
func (w *window) takePane(p *pane) {
	is := func(o *pane) bool { return o == p }
	w.panes = slices.DeleteFunc(w.panes, is)
	w.front = slices.DeleteFunc(w.front, is)
	w.invalidateScene()
}

func (w *window) removePane(p *pane) {
	w.lostPane(p)
	w.takePane(p)
	p.destroy()
}

func (w *window) destroyPanes() {
	w.last = nil
	for len(w.panes) > 0 {
		p := w.panes[0]
		w.forgetPane(p)
		if p == w.active {
			w.active = nil
		}
		if p == w.modal {
			w.modal = nil
		}
		w.takePane(p)
		p.destroy()
	}
}

func (w *window) pushLast(p *pane) {
	if p != nil {
		w.dropLast(p)
		w.last = slices.Insert(w.last, 0, p)
	}
}

func (w *window) dropLast(p *pane) {
	w.last = slices.DeleteFunc(w.last, func(o *pane) bool { return o == p })
}

// paneByIndex returns the pane with a number, or nil. The option
// pane-base-index says where the numbers start.
func (w *window) paneByIndex(index int) *pane {
	i := index - int(w.options.Number("pane-base-index"))
	if i < 0 || i >= len(w.panes) {
		return nil
	}
	return w.panes[i]
}

// stepPane returns the pane that is n places after p, around the end.
func (w *window) stepPane(p *pane, n int) *pane {
	i := (slices.Index(w.panes, p) + n) % len(w.panes)
	return w.panes[(i+len(w.panes))%len(w.panes)]
}

func (w *window) countPanes(floating bool) int {
	n := 0
	for _, p := range w.panes {
		if floating || !p.isFloating() {
			n++
		}
	}
	return n
}

// printableFlags returns the letters that the status line shows for a window.
func (l *link) printableFlags(escape bool) string {
	ses := l.session
	var b strings.Builder
	add := func(ok bool, s string) {
		if ok {
			b.WriteString(s)
		}
	}
	add(l.flags&linkActivity != 0, "#")
	add(l.flags&linkActivity != 0 && escape, "#")
	add(l.flags&linkBell != 0, "!")
	add(l.flags&linkSilence != 0, "~")
	add(l == ses.current, "*")
	add(len(ses.last) > 0 && l == ses.last[0], "-")
	add(ses.srv.checkMarked() && l == ses.srv.marked.link, "M")
	add(l.window.modal != nil, "O")
	add(l.window.flags&windowZoomed != 0, "Z")
	return b.String()
}

// The values of the option pane-border-status.
const (
	paneStatusOff = iota
	paneStatusTop
	paneStatusBottom
	paneStatusTopFloating
	paneStatusBottomFloating
)

// paneStatus returns where the status lines of the tiled panes are.
func (w *window) paneStatus() int {
	status := int(w.options.Number("pane-border-status"))
	if status == paneStatusTopFloating || status == paneStatusBottomFloating {
		return paneStatusOff
	}
	return status
}

// bordersSeparate reports whether each pane has a border of its own.
func (w *window) bordersSeparate() bool { return w.options.Number("pane-border-type") != 0 }

// newLayout returns an empty layout for the window.
func (w *window) newLayout() *layout.Layout[*pane] {
	l := layout.New[*pane](layoutHost{w}, w.width, w.height)
	l.Settings = w.layoutSettings()
	return l
}

func (w *window) layoutSettings() layout.Settings {
	o := w.options
	return layout.Settings{
		BorderStatus:    layout.Status(o.Number("pane-border-status")), //nolint:gosec // the option has five values
		SeparateBorders: w.bordersSeparate(),
		NoBorder:        o.Number("pane-border-lines") == paneLinesNone,
		Scrollbars:      w.scrollbars == scrollbarsOn, ScrollbarsLeft: w.scrollbarsPosition == scrollbarsLeft,
		MainPaneWidth: o.Text("main-pane-width"), MainPaneHeight: o.Text("main-pane-height"),
		OtherPaneWidth: o.Text("other-pane-width"), OtherPaneHeight: o.Text("other-pane-height"),
		TiledMinColumns: int(o.Number("tiled-layout-min-columns")), TiledMaxColumns: int(o.Number("tiled-layout-max-columns")),
		PaneBaseIndex: int(o.Number("pane-base-index")),
	}
}

// layoutHost shows a window to its layout.
type layoutHost struct{ w *window }

func (h layoutHost) Panes() []*pane            { return h.w.panes }
func (h layoutHost) Stack() []*pane            { return h.w.front }
func (h layoutHost) LastPanes() []*pane        { return h.w.last }
func (h layoutHost) Active() *pane             { return h.w.active }
func (h layoutHost) Modal() *pane              { return h.w.modal }
func (h layoutHost) Changed()                  { h.w.srv.fireWindow("window-layout-changed", h.w) }
func (h layoutHost) Invalidate()               { h.w.invalidateScene() }
func (h layoutHost) Redraw()                   { h.w.redrawAll() }
func (h layoutHost) Resized(width, height int) { h.w.resize(windowSize{width, height, -1, -1}) }

// ID returns the number of the pane.
func (p *pane) ID() uint32 { return p.id }

// Geometry returns the place of the pane in its window.
func (p *pane) Geometry() layout.Geometry {
	return layout.Geometry{X: p.x, Y: p.y, Width: p.width, Height: p.height}
}

// SetGeometry moves the pane and changes its size.
func (p *pane) SetGeometry(g layout.Geometry) {
	p.x, p.y = g.X, g.Y
	resized := g.Width != p.width || g.Height != p.height
	p.resize(g.Width, g.Height)
	if p.scrollbarReserve() && resized {
		p.redrawScrollbarLater()
	}
}

// LayoutState returns what changes the space that the pane gets.
func (p *pane) LayoutState() layout.PaneState {
	st := layout.PaneState{
		ScrollbarWidth: p.scrollbarStyle.Width, ScrollbarPad: p.scrollbarStyle.Pad,
		BorderStatus: layout.Status(p.options.Number("pane-border-status")), //nolint:gosec // the option has five values
		NoBorder:     p.options.Number("pane-border-lines") == paneLinesNone,
		AlwaysOnTop:  p.flags&paneAlwaysOnTop != 0, Alternate: p.base.IsAlternate(),
	}
	if len(p.modes) > 0 {
		m := p.modes[0].base()
		st.ModeFillsWindow, st.ModeHidesStatus, st.ModeHidesScrollbars = m.fillWindow, m.hideStatus, m.hideScrollbars
	}
	return st
}
