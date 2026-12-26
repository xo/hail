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
	"time"

	"github.com/xo/hail/guests/tmux/internal/proto"
	"github.com/xo/hail/guests/tmux/internal/pty"
	"github.com/xo/hail/guests/tmux/internal/screen"
)

// exitTimeout is how long the server waits for a client that ends.
const exitTimeout = 10 * time.Second

// updateClients does what comes after the commands: it resizes the windows,
// draws the clients and lets the panes go on. It returns true when a hook can
// have added commands.
func (s *server) updateClients() bool {
	for _, w := range slices.Clone(s.windows) {
		w.checkResize()
	}
	for _, p := range slices.Clone(s.panes) {
		if p.flags&paneStyleChanged != 0 && len(p.modes) > 0 {
			p.stylesChanged()
		}
	}
	for _, c := range slices.Clone(s.clients) {
		c.checkExit(false)
		if c.session != nil && c.session.current != nil {
			c.updateModes()
			c.checkRedraw()
			c.resetState()
		}
		c.checkScene()
	}
	for _, w := range slices.Clone(s.windows) {
		w.flags &^= windowUpdatePointer
		for _, p := range slices.Clone(w.panes) {
			if p.terminal != nil {
				p.checkResize()
				p.checkInput()
			}
			p.flags &^= paneRedraw | paneRedrawScrollbar | paneActivity
		}
		w.clearDamage()
		w.checkName()
	}
	changed := false
	for _, p := range slices.Clone(s.panes) {
		p.checkLeftover()
		p.sendTheme()
		changed = p.updateVisible() || changed
	}
	return changed
}

// checkResize gives the window the size that it waits for, when a client sees
// it.
func (w *window) checkResize() {
	if w.flags&windowResize == 0 {
		return
	}
	if slices.ContainsFunc(w.links, func(l *link) bool { return l.session.attached != 0 && l.session.current == l }) {
		w.resizeAll(w.wanted)
	}
}

// paneResize is a change of the size that the program does not know yet.
type paneResize struct{ width, height, oldWidth, oldHeight int }

// checkResize tells the program of the pane its new size. It does not do this
// often, because some programs draw everything again each time.
func (p *pane) checkResize() {
	if len(p.resizes) == 0 || p.resizeTimer.pending() {
		return
	}
	first, last := p.resizes[0], p.resizes[len(p.resizes)-1]
	delay := 250 * time.Millisecond
	switch {
	case len(p.resizes) == 1 || last.width != first.oldWidth || last.height != first.oldHeight:
		p.sendSize(last.width, last.height)
		p.resizes = nil
	default:
		// The size is the one of before. Only two changes make the program draw
		// again, so the last one comes later.
		r := p.resizes[len(p.resizes)-2]
		p.sendSize(r.width, r.height)
		p.resizes = []paneResize{last}
		delay = 10 * time.Millisecond
	}
	p.resizeTimer = p.srv().after(delay, func() {})
}

func (p *pane) sendSize(width, height int) {
	if p.terminal == nil {
		return
	}
	if err := p.terminal.SetSize(p.terminalSize(width, height)); err != nil {
		p.logf("setting the size: %v", err)
	}
}

func (p *pane) terminalSize(width, height int) pty.Size {
	w := p.window
	return pty.Size{
		Cols: uint16(width), Rows: uint16(height),
		XPixel: uint16(w.xpixel * width), YPixel: uint16(w.ypixel * height),
	}
}

// checkInput drops the output of the program that everybody has seen, and reads
// more when somebody can take it.
func (p *pane) checkInput() {
	s := p.srv()
	least := p.parsed
	if p.pipe != nil {
		least = min(least, p.piped)
	}
	off, attached := true, false
	for _, c := range s.clients {
		if c.session == nil {
			continue
		}
		attached = true
		if c.flags&clientControl == 0 {
			off = false
			continue
		}
		offset, known, stopped := c.control.paneOffset(p)
		if !stopped {
			off = false
		}
		if known {
			least = min(least, offset)
		}
	}
	if n := least - p.inputStart; n > 0 {
		p.input = p.input[:copy(p.input, p.input[n:])]
		p.inputStart = least
	}
	// When each client is in control mode and none takes more, the program has
	// to wait.
	if !off || !attached {
		p.reader.resume()
	} else {
		p.reader.pause()
	}
}

// updateModes lets the modes draw again when the status line does.
func (c *client) updateModes() {
	if c.flags&(clientControl|clientSuspended) != 0 || c.flags&clientRedrawStatus == 0 {
		return
	}
	for _, p := range c.session.current.window.panes {
		if len(p.modes) > 0 {
			p.updateMode()
		}
	}
}

func (c *client) needsRedraw() bool {
	if c.flags&(clientRedrawAll|clientRedrawScrollbars) != 0 {
		return true
	}
	w := c.session.current.window
	return w.hasDamage() || slices.ContainsFunc(w.panes, func(p *pane) bool {
		return p.flags&(paneRedraw|paneRedrawScrollbar) != 0
	})
}

// checkRedraw draws what changed. When the terminal has not taken the output of
// the last time, it only remembers what to draw.
func (c *client) checkRedraw() {
	s, ses := c.srv, c.session
	w := ses.current.window
	if c.flags&(clientControl|clientSuspended) != 0 {
		return
	}
	if !c.needsRedraw() {
		c.flags &^= clientStatusForce
		return
	}
	if c.tty.isBusy() {
		if !s.redrawTimer.pending() {
			s.redrawTimer = s.after(time.Millisecond, func() {})
		}
		if w.hasDamage() {
			c.flags |= clientRedrawWindow
			return
		}
		for _, p := range w.panes {
			if p.flags&paneRedraw != 0 {
				c.flags |= clientRedrawWindow
				break
			}
			if p.flags&paneRedrawScrollbar != 0 {
				c.flags |= clientRedrawScrollbars
			}
		}
		return
	}
	restore := c.tty.beginRedraw()
	if c.flags&clientRedrawWindow == 0 {
		for _, p := range w.panes {
			if p.flags&paneRedraw != 0 {
				c.redrawPane(p)
			} else if p.flags&paneRedrawScrollbar != 0 || c.flags&clientRedrawScrollbars != 0 {
				c.redrawScrollbar(p)
			}
		}
		if c.flags&clientRedrawAll == 0 {
			c.redrawDamage()
		}
	}
	if c.flags&clientRedrawAll != 0 {
		if ses.options.Flag("set-titles") {
			c.setTitle()
			c.setPath()
		}
		c.setProgress()
		c.setProgramStatus()
		c.redrawScreen()
		c.redrawDamage()
	}
	restore()
	c.flags &^= clientRedrawAll | clientRedrawScrollbars | clientStatusForce
	c.redrawn = c.tty.pendingOutput()
	c.logf("redraw added %d bytes", c.redrawn)
}

func (c *client) setTitle() {
	ft := c.srv.newFormats(c, nil, 0)
	ft.defaults(c, nil, nil, nil)
	if title := ft.expandTime(c.session.options.Text("set-titles-string")); title != c.title || !c.tty.hasTitle {
		c.title = title
		c.tty.hasTitle = true
		c.tty.setTitle(title)
	}
}

func (c *client) setPath() {
	p := c.session.current.window.active
	if p != nil && (p.base.Path != c.path || !c.tty.hasPath) {
		c.path = p.base.Path
		c.tty.hasPath = true
		c.tty.setPath(c.path)
	}
}

func (c *client) setProgress() {
	if p := c.session.current.window.active; p != nil && p.base.Progress != c.progress {
		c.progress = p.base.Progress
		c.tty.setProgress(c.progress)
	}
}

// setProgramStatus shows the status of the program in the active pane to the
// terminal.
func (c *client) setProgramStatus() {
	var p *pane
	if c.session != nil && c.session.current != nil {
		p = c.session.current.window.active
	}
	c.tty.setProgramStatus(p)
}

// promptCursor returns the place of the cursor in the prompt of a pane.
func (c *client) promptCursor(p *pane) (x, y int, visible bool) {
	o := c.windowOffset()
	py := p.y + p.height - 1
	if c.session.options.Number("status-position") == 0 {
		py = p.y
	}
	px := p.x + p.promptX
	if px < o.x || px > o.x+o.width || py < o.y || py >= o.y+o.height {
		return 0, 0, false
	}
	x, y = px-o.x, py-o.y
	if !p.cellVisible(x, y) {
		return x, y, false
	}
	x, y = c.belowStatus(x, y)
	return x, y, true
}

// belowStatus moves a place of the window by the status lines above and left of
// it.
func (c *client) belowStatus(x, y int) (int, int) {
	if c.statusAt() == 0 {
		y += c.statusLines()
	}
	if c.sideStatusAt() == 0 {
		x += c.sideStatusWidth()
	}
	return x, y
}

// paneCursor returns the place of the cursor of a pane on the terminal.
func (c *client) paneCursor(p *pane) (x, y int, visible bool) {
	o := c.windowOffset()
	scr := p.view.Shown
	px, py := p.x+scr.X, p.y+scr.Y
	if px < o.x || px > o.x+o.width || py < o.y || py > o.y+o.height {
		return 0, 0, false
	}
	x, y = px-o.x, py-o.y
	visible = p.cellVisible(x, y)
	if p.scrollbarOverlay() && p.scrollbarVisible() {
		bar := min(p.scrollbarStyle.Width, p.width)
		if p.window.scrollbarsPosition == scrollbarsLeft && scr.X < bar ||
			p.window.scrollbarsPosition != scrollbarsLeft && bar != 0 && scr.X >= p.width-bar {
			visible = false
		}
	}
	x, y = c.belowStatus(x, y)
	return x, y, visible
}

// resetState moves the cursor to its place and sets the modes of the terminal.
// It is the last output before the server waits, so that a user who leaves with
// the escape of ssh gets a usable terminal.
func (c *client) resetState() {
	if c.flags&(clientControl|clientSuspended) != 0 {
		return
	}
	w := c.session.current.window
	p, o := w.active, c.session.options
	unblock := c.tty.ignoreBlock()
	scr := c.status.active
	if w.menu != nil {
		scr = w.menu.shown()
	} else if p != nil && c.prompt == nil {
		scr = p.view.Shown
	}
	var mode screen.Mode
	if scr != nil {
		mode = scr.Mode
	}
	c.tty.resetRegion()

	var x, y int
	var visible, prompt, pending bool
	switch {
	case c.prompt != nil:
		prompt = true
		x, y = c.statusPromptCursor()
	case p != nil && w.menu != nil:
		prompt = true
		x, y = w.menu.cursor()
		off := c.windowOffset()
		if x < off.x || x >= off.x+off.width || y < off.y || y >= off.y+off.height {
			mode &^= screen.ModeCursor
		} else {
			x, y = c.belowStatus(x-off.x, y-off.y)
		}
	case p != nil && p.prompt != nil:
		prompt = true
		if x, y, visible = c.promptCursor(p); visible {
			mode |= screen.ModeCursor
		} else {
			mode &^= screen.ModeCursor
		}
		scr = p.prompt.cursorScreen()
		mode &^= screen.ModeCursorBlinkingSet
	case p != nil:
		pending = scr.Mode&screen.ModeSync != 0 || scr.HasPending()
		if x, y, visible = c.paneCursor(p); !visible {
			mode &^= screen.ModeCursor
		}
	case scr == nil:
		mode &^= screen.ModeCursor
	}
	if pending {
		mode = mode&^screen.ModesCursor | c.tty.mode()&screen.ModesCursor
		scr = nil
	} else {
		c.tty.moveCursor(x, y)
	}

	pointer := false
	if o.Flag("mouse") {
		pointer = c.canSetPointer()
		if w.menu == nil {
			mode &^= screen.ModesMouse
			for _, p := range w.panes {
				mode |= p.view.Shown.Mode & screen.ModeMouseAll
			}
		}
		// A drag needs the events of the buttons.
		if o.Flag("focus-follows-mouse") || pointer || w.scrollbars == scrollbarsModal || w.scrollbars == scrollbarsAutoHide {
			mode |= screen.ModeMouseAll
		} else if mode&screen.ModeMouseAll == 0 {
			mode |= screen.ModeMouseButton
		}
	}
	if !pointer {
		c.tty.resetPointer()
		c.mouse.modifiers = -1
	}
	if prompt {
		mode &^= screen.ModeBracketPaste
	}
	c.tty.updateMode(mode, scr)
	if pointer && w.flags&windowUpdatePointer != 0 {
		c.refreshPointer()
	}
	c.tty.reset()
	c.tty.endSync()
	unblock()
}

func (c *client) startExitTimer() {
	if !c.exitTimer.pending() {
		c.exitTimer = c.srv.after(exitTimeout, c.exitTimedOut)
	}
}

func (c *client) exitTimedOut() {
	switch {
	case c.flags&(clientDead|clientSuspended) != 0:
	case c.flags&clientExited != 0:
		c.logf("took too long to exit")
		c.lost()
	case c.flags&clientExit != 0:
		c.logf("took too long to flush")
		c.checkExit(true)
	}
}

// checkExit tells a client that ends how it ends, after all of its output. With
// force, it does not wait for the output.
func (c *client) checkExit(force bool) {
	if c.flags&(clientDead|clientExited) != 0 || c.flags&clientExit == 0 {
		return
	}
	if c.control != nil {
		if !c.control.discard(force) {
			c.startExitTimer()
			return
		}
	}
	if !force && slices.ContainsFunc(c.files, func(f *file) bool { return len(f.data) != 0 }) {
		c.startExitTimer()
		return
	}
	c.flags |= clientExited
	c.exitTimer.stop()
	c.startExitTimer()
	switch c.exitKind {
	case exitReturn:
		c.send(proto.TypeExit, proto.Exit{Status: int32(c.exitStatus), Message: c.exitMessage}.Append(nil))
	case exitShutdown:
		c.send(proto.TypeShutdown, nil)
	case exitDetach:
		c.send(c.exitType, proto.String(c.exitSession))
	}
}
