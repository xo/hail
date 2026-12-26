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
	"math"
	"strconv"
	"time"

	"github.com/xo/hail/guests/tmux/internal/key"
	"github.com/xo/hail/guests/tmux/internal/style"
	"github.com/xo/hail/guests/tmux/internal/tty"
)

// mouseState is what a client remembers between two events of its mouse.
type mouseState struct {
	// x, y and modifiers are those of the last event. modifiers is -1 before
	// the first one.
	x, y, modifiers int

	// drag is the button that drags and 1 more, or 0.
	drag         int
	dragLocation key.Location
	dragStatus   bool
	dragX, dragY int
	// dragUpdate and dragRelease are set by the command that handles the drag.
	dragUpdate, dragRelease func(*client, *key.MouseEvent)

	scrolling bool
	// slider is where in the slider of a scrollbar the drag started, or -1.
	slider int
	// pane is the pane of the drag, or -1.
	pane int
}

func (m *mouseState) reset() { *m = mouseState{modifiers: -1, slider: -1, pane: -1} }

func (m *mouseState) stopDrag() {
	m.dragUpdate, m.dragRelease = nil, nil
	m.drag = 0
	m.scrolling = false
	m.slider, m.pane = -1, -1
}

// click is the last press of a button, which can become a double click.
type click struct {
	event    key.MouseEvent
	button   key.Buttons
	location key.Location
	pane     int
}

// forgetMousePane forgets a pane that goes away.
func (s *server) forgetMousePane(p *pane) {
	for _, c := range s.clients {
		if c.mouse.pane == int(p.id) {
			c.mouse.pane = -1
			c.mouse.dragUpdate = nil
			c.mouse.scrolling = false
		}
	}
}

// mouseWindow returns the session and the window of an event.
func (s *server) mouseWindow(m *key.MouseEvent) (*session, *link) {
	if !m.Valid || m.Session == -1 {
		return nil, nil
	}
	for _, ses := range s.sessions {
		if int(ses.id) != m.Session {
			continue
		}
		if m.Window == -1 {
			return ses, ses.current
		}
		if w := s.findWindow(uint32(m.Window)); w != nil {
			return ses, ses.links.findWindow(w)
		}
	}
	return nil, nil
}

// mousePane returns the session, the window and the pane of an event. The pane
// is nil when there is none.
func (s *server) mousePane(m *key.MouseEvent) (*session, *link, *pane) {
	ses, l := s.mouseWindow(m)
	if l == nil {
		return ses, nil, nil
	}
	p := l.window.active
	if m.Pane != -1 {
		p = s.findPane(uint32(m.Pane))
	}
	if !l.window.hasPane(p) || l.window.modal != nil && p != l.window.modal {
		return ses, nil, nil
	}
	return ses, l, p
}

// mouseAt returns the place of an event in the pane. With last, it is the place
// of the event before.
func (p *pane) mouseAt(m *key.MouseEvent, last bool) (x, y int, ok bool) {
	x, y = int(m.X)+int(m.OffsetX), int(m.Y)+int(m.OffsetY)
	if last {
		x, y = int(m.LastX)+int(m.OffsetX), int(m.LastY)+int(m.OffsetY)
	}
	if m.StatusAt == 0 && y >= int(m.StatusLines) {
		y -= int(m.StatusLines)
	}
	if m.SideAt == 0 && x >= int(m.SideWidth) {
		x -= int(m.SideWidth)
	}
	x -= p.x
	y -= p.y
	return x, y, x >= 0 && x < p.width && y >= 0 && y < p.height
}

// inScrollbarArea reports whether a place belongs to a scrollbar that hides.
func (p *pane) inScrollbarArea(x, y int) bool {
	if !p.scrollbarOverlay() || y < p.y || y >= p.y+p.height {
		return false
	}
	total := p.scrollbarStyle.Width + p.scrollbarStyle.Pad
	if total == 0 || total > p.width {
		total = p.width
	}
	start := p.x
	if p.window.scrollbarsPosition != scrollbarsLeft {
		start = p.x + p.width - total
	}
	return x >= start && x < start+total
}

// hoverScrollbars shows the scrollbar under the mouse.
func (c *client) hoverScrollbars(t key.Type, x, y int) {
	if t != key.TypeMouseMove {
		return
	}
	for _, p := range c.session.current.window.panes {
		if !p.isVisible() {
			continue
		}
		if p.scrollbarHover = p.inScrollbarArea(x, y); p.scrollbarHover {
			p.showScrollbar(true)
		} else {
			p.startScrollbarTimer()
		}
	}
}

func (c *client) canSetPointer() bool {
	return c.tty.has(tty.CapSPT) && c.session.options.Flag("mouse-pointer")
}

// updatePointer sets the shape of the pointer for what is under the mouse.
func (c *client) updatePointer(m *key.MouseEvent, t key.Type, at key.Location, p *pane, side string) {
	ses := c.session
	if !c.canSetPointer() || !ses.options.Flag("mouse") {
		return
	}
	o := ses.current.window.options
	if p != nil {
		o = p.options
	}
	b := m.B
	if m.SGRType != ' ' {
		b = m.SGRB
	}
	ft := c.srv.newFormats(c, nil, 0)
	ft.defaults(c, ses, ses.current, p)
	ft.add("mouse_location", locationName(at))
	ft.add("border_side", side)
	ft.add("mouse_shift", flagText(b&key.MouseShift != 0))
	ft.add("mouse_meta", flagText(b&key.MouseMeta != 0))
	ft.add("mouse_ctrl", flagText(b&key.MouseCtrl != 0))
	ft.add("mouse_drag", flagText(t == key.TypeMouseDrag))
	option := "pointer-shape"
	if p != nil && at == key.LocationPane && p.inCopyMode() {
		option = "copy-mode-pointer-shape"
	}
	c.tty.setPointer(ft.expand(o.Text(option)))
}

func flagText(ok bool) string {
	if ok {
		return "1"
	}
	return "0"
}

// The names of the sides of a border.
const (
	sideLeft   = "Left"
	sideRight  = "Right"
	sideTop    = "Top"
	sideBottom = "Bottom"
)

// isOuterBorder reports whether a border is on the edge of the window.
func (w *window) isOuterBorder(side string, x, y int) bool {
	switch side {
	case sideLeft:
		return x == 0
	case sideRight:
		return x == w.width-1
	case sideTop:
		return y == 0
	}
	return y == w.height-1
}

// borderSide returns which border of o is at a place, or nothing. p is the pane
// that the place belongs to.
func (p *pane) borderSide(o *pane, x, y int, separate bool) string {
	floating := o.isFloatingUnzoomed()
	if !o.isVisible() || floating && o.borderLines() == paneLinesNone {
		return ""
	}
	bar := 0
	if o.scrollbarReserve() {
		bar = o.scrollbarStyle.Width + o.scrollbarStyle.Pad
	}
	top, bottom, left, right := o.y-1, o.y+o.height, o.x-1, o.x+o.width
	if p.window.scrollbarsPosition == scrollbarsLeft {
		left -= bar
	} else {
		right += bar
	}
	if y >= top && y <= bottom {
		if x == right {
			return sideRight
		}
		if (p.isFloatingUnzoomed() || separate) && x == left {
			return sideLeft
		}
	}
	limit := o.x + o.width
	if floating {
		limit = right // the scrollbar is part of the pane
	}
	if x < left || x > limit {
		return ""
	}
	switch {
	case y == bottom && floating && x == left+1:
		return sideLeft // the cells next to a corner resize too
	case y == bottom && floating && x == right-1:
		return sideRight
	case y == bottom:
		return sideBottom
	case y == top:
		return sideTop
	}
	return ""
}

// paneSpot is what is at a place of a pane.
type paneSpot struct {
	at key.Location
	// slider is the row in the slider of the scrollbar.
	slider int
	side   string
}

// spotAt returns what is at a place of the window that belongs to the pane.
func (p *pane) spotAt(x, y int) paneSpot {
	w := p.window
	status := p.paneStatus()
	overlay := p.scrollbarOverlay()
	separate := w.bordersSeparate()
	hasBorder := separate || p.isFloatingUnzoomed() && p.borderLines() != paneLinesNone
	left := w.scrollbarsPosition == scrollbarsLeft
	bar, pad := 0, 0
	if p.scrollbarVisible() {
		bar, pad = p.scrollbarStyle.Width, p.scrollbarStyle.Pad
		if overlay {
			bar = min(bar, p.width)
		}
	}
	inRows := y >= p.y && y < p.y+p.height
	if overlay && bar != 0 && inRows && x >= p.x && x < p.x+p.width {
		start := p.x
		if !left {
			start = p.x + p.width - bar
		}
		if x >= start && x < start+bar {
			return p.scrollbarSpot(y)
		}
		return paneSpot{at: key.LocationPane}
	}

	statusLine := -1
	switch status {
	case paneStatusTop:
		statusLine = p.y - 1
	case paneStatusBottom:
		statusLine = p.y + p.height
	}
	borderLeft := p.x - 1
	if !overlay && left {
		borderLeft -= pad + bar
	}
	// C takes any row that is no border of a pane with a status line.
	rows := status != paneStatusOff && y != statusLine && y != p.y+p.height || p.y == 0 && y < p.height || inRows
	columns := !left && x >= p.x && x < p.x+p.width+pad+bar ||
		left && x >= p.x-pad-bar && x < p.x+p.width-pad-bar
	if rows && columns {
		switch {
		case !left && x >= p.x+p.width+pad, left && x < p.x-pad:
			return p.scrollbarSpot(y)
		case hasBorder && (x == borderLeft || y == p.y-1 || y == p.y+p.height):
			side := sideBottom
			if x == borderLeft {
				side = sideLeft
			} else if y == p.y-1 {
				side = sideTop
			}
			return p.borderSpot(p, side, x, y)
		}
		return paneSpot{at: key.LocationPane}
	}
	if side := p.borderSide(p, x, y, separate); side != "" {
		return p.borderSpot(p, side, x, y)
	}
	for _, o := range w.panes {
		if o == p {
			continue
		}
		if side := p.borderSide(o, x, y, separate); side != "" {
			return p.borderSpot(o, side, x, y)
		}
	}
	return paneSpot{at: key.LocationNowhere}
}

func (p *pane) scrollbarSpot(y int) paneSpot {
	top := p.y + p.sliderY
	switch {
	case y < top:
		return paneSpot{at: key.LocationScrollbarUp}
	case y < top+p.sliderHeight:
		return paneSpot{at: key.LocationScrollbarSlider, slider: y - top}
	}
	return paneSpot{at: key.LocationScrollbarDown}
}

// borderSpot returns the border of o. The status line of a pane is on a border
// too, and can have controls.
func (p *pane) borderSpot(o *pane, side string, x, y int) paneSpot {
	if !o.isFloatingUnzoomed() && p.window.isOuterBorder(side, x, y) {
		side = "" // nobody can drag the edge of the window
	}
	if r, ok := p.statusRange(x, y); ok {
		return paneSpot{at: key.LocationControl0 + key.Location(r.Argument), side: side}
	}
	return paneSpot{at: key.LocationBorder, side: side}
}

// statusRange returns the part of the status line of the pane at a place of the
// window.
func (p *pane) statusRange(x, y int) (style.Range, bool) {
	switch p.paneStatus() {
	case paneStatusTop:
		if y != p.y-1 {
			return style.Range{}, false
		}
	case paneStatusBottom:
		if y != p.y+p.height {
			return style.Range{}, false
		}
	default:
		return style.Range{}, false
	}
	// The line starts two columns in.
	return p.borderStatus.ranges.At(x - p.x - 2)
}

// statusSpot finds what is at a place of the status lines. The location is
// LocationNowhere when the place is not on one. ok is false for a place that
// has no key.
func (c *client) statusSpot(m *key.MouseEvent, t key.Type, x, y int) (at key.Location, side string, ok bool) {
	drag := &c.mouse
	m.StatusAt, m.StatusLines = c.statusAt(), uint32(c.statusLines())
	m.SideAt, m.SideWidth = c.sideStatusAt(), uint32(c.sideStatusWidth())
	border := sideLeft
	if m.SideAt == 0 {
		border = sideRight
	}
	if drag.drag != 0 && drag.dragLocation == key.LocationSideStatusBorder {
		return key.LocationSideStatusBorder, border, true
	}
	startDrag := func() {
		if t == key.TypeMouseDrag && drag.drag == 0 {
			drag.dragStatus = true
		}
	}
	var r style.Range
	var found, inSide bool
	if m.StatusAt != -1 && y >= m.StatusAt && y < m.StatusAt+int(m.StatusLines) {
		r, found = c.statusRange(x, y-m.StatusAt)
	} else {
		sideY := y
		if m.StatusAt == 0 {
			sideY -= int(m.StatusLines)
		}
		if m.SideAt == -1 || x < m.SideAt || x >= m.SideAt+int(m.SideWidth) || sideY < 0 || sideY >= c.sideStatusRows() {
			// A drag that started on a status line is none of a pane.
			if t == key.TypeMouseDrag && drag.dragStatus {
				return drag.dragLocation, "", true
			}
			return key.LocationNowhere, "", true
		}
		separator := m.SideAt
		if separator == 0 {
			separator = int(m.SideWidth) - 1
		}
		if m.SideWidth > 1 && x == separator {
			startDrag()
			return key.LocationSideStatusBorder, border, true
		}
		inSide = true
		r, found = c.sideStatusRange(x-m.SideAt, sideY)
	}
	startDrag()
	pick := func(line, side key.Location) key.Location {
		if inSide {
			return side
		}
		return line
	}
	if !found {
		return pick(key.LocationStatusDefault, key.LocationSideStatusDefault), "", true
	}
	at = pick(key.LocationStatus, key.LocationSideStatus)
	switch r.Type {
	case style.RangeNone:
		return at, "", false
	case style.RangeLeft:
		at = pick(key.LocationStatusLeft, key.LocationSideStatusLeft)
	case style.RangeRight:
		at = pick(key.LocationStatusRight, key.LocationSideStatusRight)
	case style.RangePane:
		if c.srv.findPane(r.Argument) == nil {
			return at, "", false
		}
		m.Pane = int(r.Argument)
	case style.RangeWindow:
		l := c.session.links.find(int(r.Argument))
		if l == nil {
			return at, "", false
		}
		m.Window = int(l.window.id)
	case style.RangeSession:
		if c.srv.findSessionID(r.Argument) == nil {
			return at, "", false
		}
		m.Session = int(r.Argument)
	case style.RangeControl:
		at = pick(key.LocationControl0, key.LocationSideStatusControl0) + key.Location(r.Argument)
	}
	return at, "", true
}

// windowPlace converts a place of the terminal into one of the window.
func (c *client) windowPlace(m *key.MouseEvent, x, y int) (px, py int, ok bool) {
	if m.SideAt == 0 && x >= int(m.SideWidth) {
		x -= int(m.SideWidth)
	} else if m.SideAt > 0 && x >= m.SideAt {
		x = m.SideAt - 1
	}
	if m.StatusAt == 0 && y >= int(m.StatusLines) {
		y -= int(m.StatusLines)
	} else if m.StatusAt > 0 && y >= m.StatusAt {
		y = m.StatusAt - 1
	}
	o := c.windowOffset()
	m.OffsetX, m.OffsetY = uint32(o.x), uint32(o.y)
	return x + o.x, y + o.y, x <= o.width && y <= o.height
}

// updatePointerAt sets the pointer for the place of an event.
func (c *client) updatePointerAt(m key.MouseEvent, t key.Type) {
	w := c.session.current.window
	var p *pane
	at, side, ok := c.statusSpot(&m, t, int(m.X), int(m.Y))
	if ok && at == key.LocationNowhere {
		at = key.LocationEmpty
		if x, y, ok := c.windowPlace(&m, int(m.X), int(m.Y)); ok {
			if p = w.paneAt(x, y); p != nil {
				spot := p.spotAt(x, y)
				at, side = spot.at, spot.side
			}
		}
	}
	if p == nil && w.modal != nil {
		at, side = key.LocationEmpty, ""
	}
	c.updatePointer(&m, t, at, p, side)
}

// refreshPointer sets the pointer again after the mode of a pane changed.
func (c *client) refreshPointer() {
	m := &c.mouse
	if c.flags&(clientUnattached|clientReadOnly) != 0 || !c.tty.isStarted() ||
		c.session.current.window.menu != nil || m.drag != 0 || m.modifiers == -1 {
		return
	}
	c.updatePointerAt(key.MouseEvent{
		X: uint32(m.x), Y: uint32(m.y), B: key.Buttons(m.modifiers), SGRType: ' ',
	}, key.TypeMouseMove)
}

// isMove reports whether an event is a move without a button.
func isMove(m *key.MouseEvent) bool {
	if m.SGRType != ' ' {
		return m.SGRB.IsDrag() && m.SGRB.IsRelease()
	}
	return m.B.IsDrag() && m.B.IsRelease() && m.LastB.IsRelease()
}

// classify returns the type of an event, its place and its buttons. The type is
// TypeNone for an event without a key.
func (c *client) classify(e *keyEvent) (t key.Type, x, y int, b key.Buttons) {
	m := &e.mouse
	x, y, b = int(m.X), int(m.Y), m.B
	switch {
	case e.key == key.DoubleClick:
		return key.TypeDoubleClick, x, y, b
	case isMove(m):
		return key.TypeMouseMove, x, y, 0
	case m.B.IsDrag():
		if c.mouse.drag == 0 {
			c.mouse.dragStatus = false
			return key.TypeMouseDrag, int(m.LastX), int(m.LastY), m.LastB
		}
		if m.X == m.LastX && m.Y == m.LastY {
			return key.TypeNone, x, y, b
		}
		return key.TypeMouseDrag, x, y, b
	case m.B.IsWheel():
		if m.B&key.MouseButtons == key.WheelUp {
			return key.TypeWheelUp, x, y, b
		}
		return key.TypeWheelDown, x, y, b
	case m.B.IsRelease():
		if b = m.LastB; m.SGRType == 'm' {
			b = m.SGRB
		}
		return key.TypeMouseUp, x, y, b
	case c.flags&clientDoubleClick != 0:
		c.clickTimer.stop()
		c.flags = c.flags&^clientDoubleClick | clientTripleClick
		return key.TypeSecondClick, x, y, b
	case c.flags&clientTripleClick != 0:
		c.clickTimer.stop()
		c.flags &^= clientTripleClick
		return key.TypeTripleClick, x, y, b
	}
	c.flags |= clientDoubleClick
	return key.TypeMouseDown, x, y, b
}

// checkMouse turns an event of the mouse into a key, or into Unknown. It fills
// in what is under the mouse.
func (c *client) checkMouse(e *keyEvent) key.Code {
	m := &e.mouse
	s, ses, w, drag := c.srv, c.session, c.session.current.window, &c.mouse
	c.logf("mouse %02x at %d,%d (last %d,%d) (%d)", m.B, m.X, m.Y, m.LastX, m.LastY, drag.drag)
	var last, p *pane
	if drag.pane != -1 {
		last = s.findPane(uint32(drag.pane))
	}
	t, x, y, b := c.classify(e)
	if t == key.TypeNone {
		return key.Unknown
	}
	outside := func() key.Code {
		if t == key.TypeMouseMove || t == key.TypeMouseUp {
			c.updatePointer(m, t, key.LocationEmpty, nil, "")
		}
		return key.Unknown
	}
	m.Session, m.Window, m.Pane = int(ses.id), -1, -1
	m.Ignore = t == key.TypeDoubleClick
	at, side, ok := c.statusSpot(m, t, x, y)
	if w.modal != nil && (!ok || at != key.LocationNowhere) {
		return outside()
	}
	if !ok {
		return key.Unknown
	}

	var px, py int
	var inWindow bool
	var slider int
	switch {
	case at == key.LocationNowhere && drag.scrolling:
		if last != nil {
			at = key.LocationScrollbarSlider
			m.Pane, m.Window = int(last.id), int(last.window.id)
		}
	case at == key.LocationNowhere:
		if px, py, inWindow = c.windowPlace(m, x, y); !inWindow {
			c.hoverScrollbars(t, -1, -1)
			return outside()
		}
		modalDrag := false
		if w.modal != nil && !w.modal.contains(px, py) {
			if last != w.modal || drag.drag == 0 || t != key.TypeMouseDrag && t != key.TypeMouseUp {
				c.hoverScrollbars(t, -1, -1)
				drag.stopDrag()
				if w.modal.flags&paneCloseOnClick != 0 &&
					(t == key.TypeMouseDown || t == key.TypeSecondClick || t == key.TypeTripleClick) {
					s.killPane(w.modal)
				}
				return outside()
			}
			modalDrag = true
		}
		c.hoverScrollbars(t, px, py)
		if modalDrag || t == key.TypeMouseDrag && last != nil {
			p = last
		} else {
			p = w.paneAt(px, py)
		}
		switch {
		case p == nil:
			at = key.LocationEmpty
			m.Window = int(w.id)
		case modalDrag:
			at = key.LocationPane
		default:
			spot := p.spotAt(px, py)
			at, side, slider = spot.at, spot.side, spot.slider
		}
		if p != nil {
			m.Pane, m.Window = int(p.id), int(p.window.id)
		}
	default:
		c.hoverScrollbars(t, -1, -1)
	}
	if drag.drag == 0 && (t == key.TypeMouseMove || t == key.TypeMouseUp || t == key.TypeMouseDrag) {
		c.updatePointer(m, t, at, p, side)
	}
	t = c.countClick(m, t, at)

	switch t {
	case key.TypeMouseDrag, key.TypeWheelUp, key.TypeWheelDown, key.TypeDoubleClick, key.TypeTripleClick:
	default:
		if drag.drag == 0 {
			break
		}
		if drag.dragRelease != nil {
			drag.dragRelease(c, m)
		}
		drag.stopDrag()
		if t == key.TypeMouseUp || t == key.TypeMouseMove {
			c.updatePointerAt(*m, t)
		}
		t = key.TypeMouseDragEnd
	}

	k := key.Unknown
	if t == key.TypeMouseMove && at == key.LocationPane {
		k = key.MouseKey(key.TypeMouseMove, 0, key.LocationPane)
		if p != nil && p != w.active && ses.options.Flag("focus-follows-mouse") {
			w.redrawActiveSwitch(p, false)
			w.setActive(p, true)
			w.redrawBorders()
			w.redrawStatus()
		}
	}
	if t == key.TypeMouseDrag {
		if drag.dragUpdate != nil {
			k = key.Dragging
		}
		c.startDrag(m, b, at, x, y, px, py, inWindow, last != nil, slider)
	}
	if k == key.Unknown {
		k = key.MouseKey(t, buttonNumber(t, b), at)
	}
	if b&key.MouseMeta != 0 {
		k |= key.Meta
	}
	if b&key.MouseCtrl != 0 {
		k |= key.Ctrl
	}
	if b&key.MouseShift != 0 {
		k |= key.Shift
	}
	c.logf("mouse key is %s", k.Text(keyChars{s.chars}, true))
	return k
}

// countClick returns the type of a click. A click at another place starts to
// count again.
func (c *client) countClick(m *key.MouseEvent, t key.Type, at key.Location) key.Type {
	if t != key.TypeMouseDown && t != key.TypeSecondClick && t != key.TypeTripleClick {
		return t
	}
	if t != key.TypeMouseDown && (m.B != c.click.button || at != c.click.location || m.Pane != c.click.pane) {
		t = key.TypeMouseDown
		c.flags = c.flags&^clientTripleClick | clientDoubleClick
	}
	if t != key.TypeTripleClick {
		c.click = click{event: *m, button: m.B, location: at, pane: m.Pane}
		c.clickTimer.stop()
		c.clickTimer = c.srv.after(key.ClickTimeout*time.Millisecond, c.clickTimeout)
	}
	return t
}

// startDrag remembers what a drag drags.
func (c *client) startDrag(m *key.MouseEvent, b key.Buttons, at key.Location, x, y, px, py int, inWindow, known bool, slider int) {
	drag := &c.mouse
	if drag.drag == 0 {
		drag.dragLocation = at
		if drag.dragStatus {
			drag.dragX, drag.dragY = x, y
		} else if inWindow {
			drag.dragX, drag.dragY = px, py
		}
	}
	drag.drag = int(b.Button()) + 1
	if !drag.dragStatus && inWindow && !known {
		if p := c.session.current.window.paneAt(px, py); p != nil {
			drag.pane = int(p.id)
		}
	}
	if !drag.scrolling && at == key.LocationScrollbarSlider {
		drag.scrolling = true
		if drag.slider = slider; m.StatusAt == 0 {
			drag.slider += int(m.StatusLines)
		}
	}
}

func buttonNumber(t key.Type, b key.Buttons) uint8 {
	if t == key.TypeMouseMove {
		return 0
	}
	switch b.Button() {
	case key.Button1:
		return 1
	case key.Button2:
		return 2
	case key.Button3:
		return 3
	case key.Button6:
		return 6
	case key.Button7:
		return 7
	case key.Button8:
		return 8
	case key.Button9:
		return 9
	case key.Button10:
		return 10
	case key.Button11:
		return 11
	}
	return 0
}

// clickTimeout says that no other click comes. Two clicks were a double click.
func (c *client) clickTimeout() {
	if c.flags&clientTripleClick != 0 {
		c.handleKey(&keyEvent{key: key.DoubleClick, mouse: c.click.event})
	}
	c.flags &^= clientDoubleClick | clientTripleClick
}

// menuKey gives a key to the menu of the window. It returns false when there is
// no menu.
func (c *client) menuKey(e *keyEvent) bool {
	w := c.session.current.window
	if w.menu == nil {
		return false
	}
	n := *e
	if e.key.IsMouse() {
		m := &n.mouse
		m.StatusAt, m.StatusLines = c.statusAt(), uint32(c.statusLines())
		m.SideAt, m.SideWidth = c.sideStatusAt(), uint32(c.sideStatusWidth())
		x, y := int(m.X), int(m.Y)
		if m.SideAt == 0 {
			x -= int(m.SideWidth)
		}
		if m.StatusAt == 0 {
			y -= int(m.StatusLines)
		}
		if x < 0 || y < 0 || m.SideAt > 0 && x >= m.SideAt || m.StatusAt > 0 && y >= m.StatusAt {
			m.X, m.Y = math.MaxUint32, math.MaxUint32 // not on the menu
		} else {
			o := c.windowOffset()
			m.X, m.Y = uint32(x+o.x), uint32(y+o.y)
		}
	}
	if w.menu.key(c, &n) {
		w.closeMenu()
	}
	return true
}

// locationName returns the name of a place of the mouse for the formats.
func locationName(at key.Location) string {
	names := [...]string{
		key.LocationPane: "Pane", key.LocationStatus: "Status", key.LocationStatusLeft: "StatusLeft",
		key.LocationStatusRight: "StatusRight", key.LocationStatusDefault: "StatusDefault",
		key.LocationSideStatusBorder: "SideStatusBorder", key.LocationBorder: "Border",
		key.LocationScrollbarUp: "ScrollbarUp", key.LocationScrollbarSlider: "ScrollbarSlider",
		key.LocationScrollbarDown: "ScrollbarDown", key.LocationEmpty: "Empty", key.LocationSideStatus: "SideStatus",
		key.LocationSideStatusLeft: "SideStatusLeft", key.LocationSideStatusRight: "SideStatusRight",
		key.LocationSideStatusDefault: "SideStatusDefault", key.LocationNowhere: "Nowhere",
	}
	switch {
	case at >= key.LocationControl0 && at <= key.LocationControl9:
		return "Control" + strconv.Itoa(int(at-key.LocationControl0))
	case at >= key.LocationSideStatusControl0 && at <= key.LocationSideStatusControl9:
		return "SideStatusControl" + strconv.Itoa(int(at-key.LocationSideStatusControl0))
	case int(at) < len(names):
		return names[at]
	}
	return ""
}
