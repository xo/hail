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
	"strconv"
	"strings"
	"time"
)

// monitorKind says what a subscription looks at.
type monitorKind uint8

const (
	monitorSession monitorKind = iota
	monitorPane
	monitorAllPanes
	monitorWindow
	monitorAllWindows
)

// what returns the middle part of a subscription.
func (k monitorKind) what(id int) string {
	switch k {
	case monitorPane:
		return "%" + strconv.Itoa(id)
	case monitorAllPanes:
		return "%*"
	case monitorWindow:
		return "@" + strconv.Itoa(id)
	case monitorAllWindows:
		return "@*"
	}
	return ""
}

// subscription asks for a report when the value of a format changes.
type subscription struct {
	name   string
	kind   monitorKind
	id     int
	format string
	// initial asks for a report of the first value, and onlyTrue for no
	// report of a value that is false.
	initial, onlyTrue bool
}

// parseSubscription reads NAME:WHAT:FORMAT.
func parseSubscription(text string) (sub subscription, ok bool) {
	name, rest, ok := strings.Cut(text, ":")
	what, format, ok2 := strings.Cut(rest, ":")
	if !ok || !ok2 {
		return sub, false
	}
	sub = subscription{name: name, format: format, id: -1}
	switch {
	case what == "%*":
		sub.kind = monitorAllPanes
	case what == "@*":
		sub.kind = monitorAllWindows
	case what == "":
		sub.kind = monitorSession
	case what[0] == '%' || what[0] == '@':
		id, ok := parseNumber(what[1:])
		if !ok || id > maxIndex {
			return sub, false
		}
		sub.id = int(id)
		if sub.kind = monitorWindow; what[0] == '%' {
			sub.kind = monitorPane
		}
	default:
		return sub, false
	}
	return sub, true
}

// change is a value of a format that changed.
type change struct {
	name        string
	value, last string

	client  *client
	session *session
	link    *link
	pane    *pane
}

// place is a pane or a window at one place of a session.
type place struct {
	id    uint32
	index int
}

// watched is a subscription and the values that it saw.
type watched struct {
	subscription
	last   map[place]string
	seen   map[place]bool
	count  int
	time   time.Time
	remove bool
}

// monitorSet looks at its formats once a second.
type monitorSet struct {
	srv *server
	// client and session say which session the set looks at. When both are
	// nil, it is the first one.
	client  *client
	session *session
	report  func(*change)

	items []*watched
	timer *timer
}

func (s *server) newMonitorSet(c *client, ses *session, report func(*change)) *monitorSet {
	return &monitorSet{srv: s, client: c, session: ses, report: report}
}

func (m *monitorSet) stop() {
	if m != nil {
		m.timer.stop()
		for _, w := range m.items {
			w.remove = true
		}
		m.items = nil
	}
}

func (m *monitorSet) search(name string) (int, bool) {
	return slices.BinarySearchFunc(m.items, name, func(w *watched, name string) int { return strings.Compare(w.name, name) })
}

func (m *monitorSet) add(sub subscription) {
	m.drop(sub.name)
	i, _ := m.search(sub.name)
	m.items = slices.Insert(m.items, i, &watched{subscription: sub, last: map[place]string{}})
	if !m.timer.pending() {
		m.timer = m.srv.after(time.Second, m.check)
	}
}

func (m *monitorSet) drop(name string) {
	if i, ok := m.search(name); ok {
		m.items[i].remove = true
		m.items = slices.Delete(slices.Clone(m.items), i, i+1)
	}
}

func (m *monitorSet) remove(name string) {
	m.drop(name)
	if len(m.items) == 0 {
		m.timer.stop()
	}
}

func (m *monitorSet) current() *session {
	s := m.srv
	switch {
	case m.client != nil:
		return m.client.session
	case m.session == nil:
		if len(s.sessions) == 0 {
			return nil
		}
		return s.sessions[0]
	case !s.sessionAlive(m.session):
		return nil
	}
	return m.session
}

// check looks at each format again. A report can add and remove subscriptions,
// and it can end the session.
func (m *monitorSet) check() {
	m.timer = m.srv.after(time.Second, m.check)
	ses := m.current()
	if ses == nil {
		return
	}
	items := m.items
	of := func(kinds ...monitorKind) []*watched {
		var list []*watched
		for _, w := range items {
			if slices.Contains(kinds, w.kind) {
				list = append(list, w)
			}
		}
		return list
	}
	if list := of(monitorSession); len(list) > 0 {
		ft := m.formats(ses, nil, nil)
		for _, w := range list {
			m.compare(w, ses, nil, nil, ft)
		}
	}
	for _, w := range of(monitorPane, monitorWindow) {
		m.checkOne(w, ses)
	}
	if list := of(monitorAllPanes); len(list) > 0 {
		m.sweep(list, ses, func(l *link, visit func(*pane)) {
			for _, p := range slices.Clone(l.window.panes) {
				visit(p)
			}
		})
	}
	if list := of(monitorAllWindows); len(list) > 0 {
		m.sweep(list, ses, func(_ *link, visit func(*pane)) { visit(nil) })
	}
}

func (m *monitorSet) checkOne(w *watched, ses *session) {
	var win *window
	var p *pane
	if w.kind == monitorPane {
		if p = m.srv.findPane(uint32(w.id)); p == nil || p.terminal == nil {
			return
		}
		win = p.window
	} else if win = m.srv.findWindow(uint32(w.id)); win == nil {
		return
	}
	for _, l := range slices.Clone(win.links) {
		if l.session == ses {
			m.compare(w, ses, l, p, m.formats(ses, l, p))
		}
	}
}

// sweep looks at each window or pane of the session, and forgets those that are
// gone.
func (m *monitorSet) sweep(list []*watched, ses *session, each func(l *link, visit func(*pane))) {
	for _, w := range list {
		w.seen = map[place]bool{}
	}
	for _, l := range slices.Clone(ses.links) {
		each(l, func(p *pane) {
			ft := m.formats(ses, l, p)
			for _, w := range list {
				w.seen[placeOf(l, p)] = true
				m.compare(w, ses, l, p, ft)
			}
		})
	}
	for _, w := range list {
		for k := range w.last {
			if !w.seen[k] {
				delete(w.last, k)
			}
		}
	}
}

func placeOf(l *link, p *pane) place {
	switch {
	case p != nil:
		return place{p.id, l.index}
	case l != nil:
		return place{l.window.id, l.index}
	}
	return place{}
}

func (m *monitorSet) formats(ses *session, l *link, p *pane) *formats {
	ft := m.srv.newFormats(nil, nil, formatNoJobs)
	ft.defaults(m.client, ses, l, p)
	return ft
}

func (m *monitorSet) compare(w *watched, ses *session, l *link, p *pane, ft *formats) {
	if w.remove {
		return
	}
	value := ft.expand(w.format)
	k := placeOf(l, p)
	last, known := w.last[k]
	w.last[k] = value
	if known && value == last || !known && !w.initial || w.onlyTrue && !formatTrue(value) {
		return
	}
	w.count++
	w.time = m.srv.now
	m.report(&change{name: w.name, value: value, last: last, client: m.client, session: ses, link: l, pane: p})
}
