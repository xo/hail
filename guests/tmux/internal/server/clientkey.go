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
	"time"

	"github.com/xo/hail/guests/tmux/internal/char"
	"github.com/xo/hail/guests/tmux/internal/cmdlang"
	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/key"
	"github.com/xo/hail/guests/tmux/internal/tty"
)

// The values of the option remain-on-exit.
const (
	remainOff = iota
	remainOn
	remainFailed
	remainKey
	remainKeyFailed
)

// handleKey takes a key of a client. It returns false when something used the
// key at once. Otherwise the key waits in the queue of the client.
func (c *client) handleKey(e *keyEvent) bool {
	if !c.offer(e, false) {
		return false
	}
	c.queue.append(c.srv.keyItems(e))
	return true
}

// handleKeyAfter is handleKey for a key that a command sent. The key comes
// after that command. It returns nil when something used the key at once.
func (c *client) handleKeyAfter(e *keyEvent, after *item) *item {
	if !c.offer(e, false) {
		return nil
	}
	e.client = c
	return after.insertAfter(c.srv.keyItems(e))
}

func (s *server) keyItems(e *keyEvent) []*item {
	items := s.callback("key", func(it *item) result {
		c := e.client
		if c == nil {
			c = it.client
		}
		c.runKey(it, e)
		return resultNormal
	})
	items[0].flags |= itemKey
	items[0].key = e
	return items
}

// offerKey offers a key in the queue to a prompt, once. It returns false when
// the prompt used it.
func (s *server) offerKey(it *item, e *keyEvent) bool {
	if e.offered {
		return !e.consumed
	}
	c := e.client
	if c == nil {
		c = it.client
	}
	if c == nil {
		return true
	}
	e.consumed = !c.offer(e, true)
	e.offered = true
	return !e.consumed
}

// offer gives a key to what takes keys before the key bindings: a message, a
// menu, a prompt or a pane that wants all keys. It returns false when the key
// is used. queued is set for a key that is in the queue.
func (c *client) offer(e *keyEvent, queued bool) bool {
	if queued && e.consumed {
		return false
	}
	ses := c.session
	if ses == nil || c.flags&clientUnattached != 0 {
		return false
	}
	s := c.srv
	k := e.key &^ key.MaskFlags
	paste := e.key&key.Paste != 0
	switch k {
	case key.ReportLightTheme:
		c.reportTheme(colour.ThemeLight)
		return false
	case key.ReportDarkTheme:
		c.reportTheme(colour.ThemeDark)
		return false
	}
	if c.flags&clientReadOnly != 0 {
		return true // the key bindings can still have it
	}
	if c.message != nil && (k != key.Mouse || !isMove(&e.mouse)) {
		if c.message.ignoreKeys {
			return false
		}
		c.clearMessage()
	}
	w := ses.current.window
	p := w.active
	if p.closeDead(k) {
		return false
	}
	if !paste && p != nil && p == w.modal && p.flags&paneCloseOnCancel != 0 && (k == key.C0ESC || k == 'c'|key.Ctrl) {
		s.killPane(p)
		return false
	}
	// The queue can wait for the pane that wants the keys.
	if p != nil && p.flags&paneCaptureKeys != 0 && p.flags&paneExited == 0 && len(p.modes) == 0 &&
		(paste || !k.IsMouse() || p.waitItem != nil) {
		c.sendCaptured(p, e, paste)
		return false
	}
	if c.menuKey(e) {
		return false
	}
	if !e.offered && c.prompt != nil {
		if r := c.promptKey(e.key, &e.mouse); r == promptKeyHandled || r == promptKeyClose {
			return false
		}
	}
	if !e.offered {
		if p := ses.current.window.promptPane(); p != nil {
			if r := p.promptKey(c, e.key, &e.mouse); r != promptKeyNotHandled || k.IsMouse() {
				return false
			}
		}
	}
	return true
}

func (c *client) sendCaptured(p *pane, e *keyEvent, paste bool) {
	if paste {
		p.pasteEvent(e)
		return
	}
	k := e.key
	if k.IsMouse() {
		if k = c.checkMouse(e); k == key.Unknown || e.mouse.Pane != int(p.id) {
			return
		}
		e.mouse.Valid = true
		e.mouse.Key = k
	}
	p.key(c, c.session, c.session.current, k, &e.mouse)
}

// promptPane returns the pane with a prompt that gets the keys: the active one,
// or the first that has a prompt.
func (w *window) promptPane() *pane {
	if w.active != nil && w.active.prompt != nil && w.active.isVisible() {
		return w.active
	}
	if w.active != nil && w.active.prompt != nil {
		return nil
	}
	for _, p := range w.panes {
		if p.prompt != nil && p.isVisible() {
			return p
		}
	}
	return nil
}

// closeDead closes a pane whose program ended and that waits for a key.
func (p *pane) closeDead(k key.Code) bool {
	if p == nil || p.flags&paneExited == 0 || k.IsMouse() || k.IsPaste() {
		return false
	}
	if n := p.options.Number("remain-on-exit"); n != remainKey && n != remainKeyFailed {
		return false
	}
	p.options.SetNumber("remain-on-exit", remainOff)
	p.srv().destroyPane(p, false)
	return true
}

// pasteEvent writes a pasted text to the pane. It makes the control characters
// visible.
func (p *pane) pasteEvent(e *keyEvent) {
	if e.key.IsPaste() {
		p.paste(e.key, e.data)
		return
	}
	out := make([]byte, 0, len(e.data))
	for _, b := range e.data {
		if b >= 0x80 {
			out = append(out, b)
		} else {
			out = char.Vis(out, b, char.VisSafe|char.VisNoSlash, 0)
		}
	}
	p.paste(e.key, out)
}

// isAssumedPaste reports whether the keys come faster than a user types.
func (c *client) isAssumedPaste() bool {
	d := c.tty.tty
	if d.BracketPaste {
		return false
	}
	limit := time.Duration(c.session.options.Number("assume-paste-time")) * time.Millisecond
	if limit == 0 || c.tty.has(tty.CapENBP) {
		return false
	}
	// C tmux takes no key that comes a second later.
	if c.activity.Sub(c.lastActivity) < min(limit, time.Second) {
		if d.AssumePaste {
			return true
		}
		d.AssumePaste, d.PasteTime = true, c.srv.now
		return false
	}
	d.AssumePaste = false
	return false
}

func (c *client) repeatTime(b *binding) time.Duration {
	o := c.session.options
	repeat := o.Number("repeat-time")
	if !b.repeat || repeat == 0 {
		return 0
	}
	if c.flags&clientRepeat == 0 || b.key != c.lastKey {
		if n := o.Number("initial-repeat-time"); n != 0 {
			repeat = n
		}
	}
	return time.Duration(repeat) * time.Millisecond
}

func (c *client) stopRepeat() {
	if c.flags&clientRepeat != 0 {
		c.setTable("")
		c.flags &^= clientRepeat
		c.redrawStatusLater()
	}
}

// runKey does what a key asks for, when its turn in the queue comes.
func (c *client) runKey(it *item, e *keyEvent) {
	ses := c.session
	if ses == nil || c.flags&clientUnattached != 0 {
		if ses != nil && e.key != key.FocusOut {
			c.updateLatest()
		}
		return
	}
	k := e.key
	if c.offer(e, true) {
		k = c.lookUpKey(it, e)
	}
	if k != key.FocusOut {
		c.updateLatest()
	}
}

// lookUpKey finds the binding of a key and runs it, or gives the key to the
// pane. It returns the key, which is another one for the mouse.
func (c *client) lookUpKey(it *item, e *keyEvent) key.Code {
	s, ses := c.srv, c.session
	k := e.key
	c.lastActivity = c.activity
	c.activity = time.Now()
	ses.updateActivity(c.activity)

	if k&key.Paste != 0 {
		// A paste ends the prefix as a key without a binding does.
		if !c.inDefaultTable(c.table) || c.flags&clientRepeat != 0 {
			c.setTable("")
			c.flags &^= clientRepeat
			c.redrawStatusLater()
		}
		if p := ses.current.window.active; p != nil && c.flags&clientReadOnly == 0 {
			p.pasteEvent(e)
		}
		return k
	}
	m := &e.mouse
	m.Valid = false
	if k == key.Mouse || k == key.DoubleClick {
		if c.flags&clientReadOnly != 0 {
			return k
		}
		if k = c.checkMouse(e); k == key.Unknown {
			return k
		}
		m.Valid = true
		m.Key = k
		if k&key.MaskKey == key.Dragging {
			c.tty.startSync()
			c.mouse.dragUpdate(c, m)
			return k
		}
		e.key = k
	}

	t := noTarget(0)
	if k.IsMouse() {
		t = s.targetOfMouse(m, 0)
	}
	if t.empty() {
		t = s.targetOfClient(c, 0)
	}
	p := t.pane
	switch {
	case k.IsMouse() && !ses.options.Flag("mouse"):
		c.forwardKey(p, k, m)
		return k
	case !k.IsMouse() && k&key.MaskKey != key.PasteStart && k != key.FocusIn && k != key.FocusOut &&
		k&key.Sent == 0 && c.isAssumedPaste():
		if p != nil && c.flags&clientReadOnly == 0 && e.data != nil {
			p.paste(k, e.data)
		}
		return k
	case p != nil && p.flags&paneCaptureKeys != 0 && p.flags&paneExited == 0 && !k.IsMouse() && len(p.modes) == 0,
		k == key.FocusIn, k == key.FocusOut:
		c.forwardKey(p, k, m)
		return k
	}
	if c.findBinding(it, e, k, t) {
		c.forwardKey(p, k, m)
	}
	return k
}

// findBinding looks a key up in the key tables, and runs what is bound to it.
// It returns true when the pane gets the key.
func (c *client) findBinding(it *item, e *keyEvent, k key.Code, t target) bool {
	s, ses := c.srv, c.session
	const mask = key.MaskKey | key.MaskModifiers
	table := c.table
	if p := t.pane; c.inDefaultTable(c.table) && p != nil && len(p.modes) > 0 {
		if name := p.modeTable(); name != "" {
			table = s.keyTable(name, true)
		}
	}
	first := table
	for {
		prefix, prefix2 := key.Code(ses.options.Number("prefix")), key.Code(ses.options.Number("prefix2"))
		if k0 := k & mask; (k0 == prefix&mask || k0 == prefix2&mask) && table.name != "prefix" {
			c.setTable("prefix")
			c.redrawStatusLater()
			return false
		}
		flags := c.flags
		b := table.find(k & mask)
		// The time between a key that a table does not have and the search for
		// Any is so short that C looks at the time again without an effect.
		if limit := s.options.Number("prefix-timeout"); limit > 0 && table.name == "prefix" &&
			c.activity.Sub(c.table.activity).Milliseconds() > limit &&
			(b == nil || c.flags&clientRepeat == 0 || !b.repeat) {
			c.setTable("")
			table = c.table
			first = table
			c.redrawStatusLater()
			continue
		}
		if b == nil && k.Type() != key.TypeMouseMove {
			b = table.find(key.Any)
		}
		if b != nil {
			if c.flags&clientRepeat != 0 && !b.repeat {
				c.setTable("")
				table = c.table
				first = table
				c.flags &^= clientRepeat
				c.redrawStatusLater()
				continue
			}
			if d := c.repeatTime(b); d != 0 {
				c.flags |= clientRepeat
				c.lastKey = b.key
				c.repeatTimer.stop()
				c.repeatTimer = s.after(d, c.stopRepeat)
			} else {
				c.flags &^= clientRepeat
				c.setTable("")
			}
			c.redrawStatusLater()
			s.runBinding(b, it, c, e, t)
			return false
		}
		if k.Type() == key.TypeMouseMove {
			return true
		}
		if !c.inDefaultTable(table) || c.flags&clientRepeat != 0 {
			c.setTable("")
			table = c.table
			if c.flags&clientRepeat != 0 {
				first = table
			}
			c.flags &^= clientRepeat
			c.redrawStatusLater()
			continue
		}
		// Only a key that came to the first table goes to the pane.
		if first != table && flags&clientRepeat == 0 {
			c.setTable("")
			c.redrawStatusLater()
			return false
		}
		return true
	}
}

func (c *client) forwardKey(p *pane, k key.Code, m *key.MouseEvent) {
	if c.flags&clientReadOnly != 0 || p.closeDead(k) || p == nil {
		return
	}
	p.key(c, c.session, c.session.current, k, m)
}

// runBinding runs the commands of a key.
func (s *server) runBinding(b *binding, it *item, c *client, e *keyEvent, t target) *item {
	var items []*item
	if c != nil && c.flags&clientReadOnly != 0 && !b.commands.AllHave(cmdlang.ReadOnly) {
		items = s.readOnlyItems()
	} else {
		var f stateFlags
		if b.repeat {
			f |= stateRepeat
		}
		event := noEvent()
		if e != nil {
			event = *e
		}
		items = s.commandItems(b.commands, newState(t, event, f))
	}
	if it != nil {
		return it.insertAfter(items)
	}
	if c == nil {
		return s.queue.append(items)
	}
	return c.queue.append(items)
}
