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

// payload is what an event says about itself. The formats of a hook show its
// items as hook_NAME.
type payload struct {
	items  []payloadItem
	target target

	// item is the command that fired the event, or nil. monitor is the
	// monitor of a hook that did. No format shows them.
	item    *item
	monitor *hookMonitor
}

// payloadItem is one fact. value is a string, an int, a time.Time, a *client, a
// *session, a *window or a *pane.
type payloadItem struct {
	name  string
	value any
}

func (p *payload) set(name string, value any) {
	i, ok := slices.BinarySearchFunc(p.items, name, func(it payloadItem, name string) int {
		return strings.Compare(it.name, name)
	})
	if ok {
		p.items[i].value = value
		return
	}
	p.items = slices.Insert(p.items, i, payloadItem{name, value})
}

func (p *payload) setString(name, value string)         { p.set(name, value) }
func (p *payload) setInt(name string, value int)        { p.set(name, value) }
func (p *payload) setTime(name string, value time.Time) { p.set(name, value) }
func (p *payload) setClient(name string, c *client)     { p.set(name, c) }
func (p *payload) setSession(name string, ses *session) { p.set(name, ses) }
func (p *payload) setWindow(name string, w *window)     { p.set(name, w) }
func (p *payload) setPane(name string, value *pane)     { p.set(name, value) }
func (p *payload) setTarget(t target)                   { p.target = t }

// get returns the value of an item. It returns nil when there is none.
func (p *payload) get(name string) any {
	for _, it := range p.items {
		if it.name == name {
			return it.value
		}
	}
	return nil
}

// client returns the client with a name, or nil.
func (p *payload) client(name string) *client {
	c, _ := p.get(name).(*client)
	return c
}

// String returns the value as a format shows it.
func (it payloadItem) String() string {
	switch v := it.value.(type) {
	case string:
		return v
	case int:
		return strconv.Itoa(v)
	case time.Time:
		return strconv.FormatInt(v.Unix(), 10)
	case *client:
		return v.name
	case *session:
		return "$" + strconv.FormatUint(uint64(v.id), 10)
	case *window:
		return "@" + strconv.FormatUint(uint64(v.id), 10)
	case *pane:
		return "%" + strconv.FormatUint(uint64(v.id), 10)
	}
	return ""
}

// addFormats adds the items to a set of formats, each with prefix.
func (p *payload) addFormats(ft *formats, prefix string) {
	for _, it := range p.items {
		ft.add(prefix+it.name, it.String())
		switch v := it.value.(type) {
		case *session:
			ft.add(prefix+it.name+"_name", v.name)
		case *window:
			ft.add(prefix+it.name+"_name", v.name)
		}
	}
}

// resolve returns the target of the event, or what is left of it when a part is
// gone since.
func (p *payload) resolve(s *server) target {
	t := p.target
	ses, w, pn := t.session, t.window, t.pane
	alive := s.sessionAlive(ses)
	var l *link
	if t.link != nil && alive {
		// The group can have replaced the link by one with the same number.
		if l = ses.links.find(t.link.index); l != nil && l.window != w {
			l = nil
		}
	}
	try := []func() target{
		func() target { return target{session: ses, window: w, pane: pn, link: l, index: -1} },
		func() target {
			if l == nil || pn == nil || !l.window.hasPane(pn) {
				return target{}
			}
			return targetOfLinkPane(l, pn, 0)
		},
		func() target {
			if pn == nil {
				return target{}
			}
			return targetOfPane(pn, 0)
		},
		func() target {
			if l == nil {
				return target{}
			}
			return targetOfLink(l, 0)
		},
		func() target {
			if !alive || w == nil {
				return target{}
			}
			return targetOfSessionWindow(ses, w, 0)
		},
		func() target {
			if !alive || ses.current == nil {
				return target{}
			}
			return targetOfSession(ses, 0)
		},
	}
	for _, f := range try {
		if t := f(); t.valid() {
			return t
		}
	}
	return s.anyTarget(0)
}

// sink takes the events with one name.
type sink struct {
	name string
	fn   func(name string, p *payload)
	gone bool
}

func (s *server) addSink(name string, fn func(name string, p *payload)) *sink {
	k := &sink{name: name, fn: fn}
	s.sinks = append(s.sinks, k)
	return k
}

func (s *server) removeSink(k *sink) {
	if k != nil {
		k.gone = true
		s.sinks = slices.DeleteFunc(slices.Clone(s.sinks), func(o *sink) bool { return o == k })
	}
}

// fire tells each sink of an event. A sink that a sink adds does not get the
// event, and one that a sink removes does not get it either.
func (s *server) fire(name string, p *payload) {
	p.setString("event", name)
	if s.log.Level() != 0 {
		var b strings.Builder
		for i, it := range p.items {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(it.name + "=" + it.String())
		}
		s.log.Printf("fire: %s: %s", name, b.String())
	}
	for _, k := range s.sinks {
		if k.name == name && !k.gone {
			k.fn(name, p)
		}
	}
}

func (s *server) fireClient(name string, c *client) {
	p, _ := c.newPayload()
	s.fire(name, p)
}

func (s *server) fireSession(name string, ses *session) {
	p := &payload{target: noTarget(0)}
	if s.sessionAlive(ses) {
		p.setTarget(targetOfSession(ses, 0))
	}
	p.setSession("session", ses)
	s.fire(name, p)
}

func (s *server) fireWindow(name string, w *window) {
	p := &payload{target: targetOfWindow(w, 0)}
	p.setWindow("window", w)
	s.fire(name, p)
}

func (s *server) firePane(name string, pn *pane) {
	p := &payload{target: targetOfPane(pn, 0)}
	p.setPane("pane", pn)
	p.setWindow("window", pn.window)
	s.fire(name, p)
}

func (s *server) fireLink(name string, l *link) {
	p := &payload{target: targetOfLink(l, 0)}
	p.setSession("session", l.session)
	p.setWindow("window", l.window)
	p.setInt("window_index", l.index)
	s.fire(name, p)
}
