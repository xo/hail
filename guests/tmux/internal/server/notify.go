/*
 * Copyright (c) 2012 Nicholas Marriott <nicholas.marriott@gmail.com>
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

import "fmt"

// eachControl calls fn for each client that gets notifications.
func (s *server) eachControl(fn func(*client)) {
	for _, c := range s.clients {
		if c.control != nil && c.flags&clientControl != 0 && c.flags&clientExit == 0 {
			fn(c)
		}
	}
}

// notifyControl sends a notification to each client in control mode.
func (s *server) notifyControl(format string, args ...any) {
	line := fmt.Sprintf(format, args...)
	s.eachControl(func(c *client) { c.control.notify(line) })
}

// startNotifications makes the clients in control mode hear of the events. They
// hear of one before its hook runs.
func (s *server) startNotifications() {
	for _, e := range []struct {
		name string
		fn   func(*server, *payload)
	}{
		{"pane-mode-changed", (*server).notifyPaneMode},
		{"window-layout-changed", forWindow((*server).notifyLayout)},
		{"window-pane-changed", forWindow((*server).notifyActivePane)},
		{"window-unlinked", forWindow(func(s *server, w *window) { s.notifyWindow(w, "window-close", "") })},
		{"window-linked", forWindow(func(s *server, w *window) { s.notifyWindow(w, "window-add", "") })},
		{"window-renamed", forWindow(func(s *server, w *window) { s.notifyWindow(w, "window-renamed", " "+w.name) })},
		{"client-session-changed", (*server).notifyClientSession},
		{"client-detached", (*server).notifyDetached},
		{"session-renamed", (*server).notifySessionRenamed},
		{"session-created", (*server).notifySessions},
		{"session-closed", (*server).notifySessions},
		{"session-window-changed", (*server).notifyCurrentWindow},
		{"paste-buffer-changed", (*server).notifyBuffer},
		{"paste-buffer-deleted", (*server).notifyBuffer},
	} {
		s.addSink(e.name, func(_ string, p *payload) { e.fn(s, p) })
	}
}

func forWindow(fn func(*server, *window)) func(*server, *payload) {
	return func(s *server, p *payload) {
		if w, _ := p.get("window").(*window); w != nil {
			fn(s, w)
		}
	}
}

func (s *server) notifyPaneMode(p *payload) {
	if v := p.get("pane"); v != nil {
		s.notifyControl("%%pane-mode-changed %s", payloadItem{value: v})
	}
}

func (s *server) notifyLayout(w *window) {
	// A window without its last pane has no layout. It goes away soon.
	if len(w.links) == 0 || w.layout.Root() == nil {
		return
	}
	s.eachControl(func(c *client) {
		if c.session == nil {
			return
		}
		if l := c.session.links.findWindow(w); l != nil {
			ft := s.newFormats(c, nil, 0)
			ft.defaults(c, c.session, l, nil)
			c.control.notify(ft.expand("%layout-change #{window_id} #{window_layout} " +
				"#{window_visible_layout} #{window_raw_flags}"))
		}
	})
}

func (s *server) notifyActivePane(w *window) {
	if w.active != nil {
		s.notifyControl("%%window-pane-changed @%d %%%d", w.id, w.active.id)
	}
}

// notifyWindow tells of a window. The word is another one for a client whose
// session does not have the window.
func (s *server) notifyWindow(w *window, word, rest string) {
	s.eachControl(func(c *client) {
		if c.session == nil {
			return
		}
		prefix := "%"
		// While a group gets new links, a window still knows its old ones.
		if c.session.links.findWindow(w) == nil {
			prefix = "%unlinked-"
		}
		c.control.notify(fmt.Sprintf("%s%s @%d%s", prefix, word, w.id, rest))
	})
}

func (s *server) notifyClientSession(p *payload) {
	who := p.client("client")
	if who == nil || who.session == nil {
		return
	}
	ses := who.session
	s.eachControl(func(c *client) {
		switch {
		case c.session == nil:
		case c == who:
			c.control.notify(fmt.Sprintf("%%session-changed $%d %s", ses.id, ses.name))
		default:
			c.control.notify(fmt.Sprintf("%%client-session-changed %s $%d %s", who.name, ses.id, ses.name))
		}
	})
}

func (s *server) notifyDetached(p *payload) {
	if who := p.client("client"); who != nil {
		s.notifyControl("%%client-detached %s", who.name)
	}
}

func (s *server) notifySessionRenamed(p *payload) {
	if ses, _ := p.get("session").(*session); ses != nil {
		s.notifyControl("%%session-renamed $%d %s", ses.id, ses.name)
	}
}

func (s *server) notifySessions(*payload) { s.notifyControl("%%sessions-changed") }

func (s *server) notifyCurrentWindow(p *payload) {
	// The session can be gone by now.
	if ses, _ := p.get("session").(*session); ses != nil && ses.current != nil {
		s.notifyControl("%%session-window-changed $%d @%d", ses.id, ses.current.window.id)
	}
}

func (s *server) notifyBuffer(p *payload) {
	name, _ := p.get("event").(string)
	if buffer, ok := p.get("paste_buffer").(string); ok {
		s.notifyControl("%%%s %s", name, buffer)
	}
}
