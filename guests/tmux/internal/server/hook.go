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
	"strings"
	"time"

	"github.com/xo/hail/guests/tmux/internal/cmdlang"
	"github.com/xo/hail/guests/tmux/internal/options"
)

// hook is the state of one hook that runs.
type hook struct {
	name    string
	target  target
	formats *formats
	client  *client
	// expand is set when the commands are a format.
	expand bool
}

// hookMonitor runs a hook when the value of a format changes.
type hookMonitor struct {
	options *options.Set
	set     *monitorSet
	sink    *sink
	target  target

	kind   monitorKind
	id     int
	format string
}

type monitorKey struct {
	options *options.Set
	name    string
}

// startHooks makes each hook of the table of options listen to its event.
func (s *server) startHooks() {
	for e := range options.Definitions() {
		if e.Flags&options.IsHook != 0 {
			s.addHook(e.Name)
		}
	}
}

func (s *server) addHook(name string) {
	if !s.hooks[name] {
		s.hooks[name] = true
		s.addSink(name, s.hookEvent)
	}
}

// isHook reports whether a user can run the event with a name.
func isHook(name string) bool {
	if strings.HasPrefix(name, "@") {
		return true
	}
	e := options.Lookup(name)
	return e != nil && e.Flags&options.IsHook != 0
}

func (s *server) hookEvent(name string, p *payload) {
	if p.monitor != nil {
		return
	}
	if p.item != nil {
		s.runHookOf(p.item, name, p, nil, false)
		return
	}
	// The commands of a hook run no other hooks.
	if it := s.queue.running(); it == nil || it.state.flags&stateNoHooks == 0 {
		s.runHookOf(nil, name, p, nil, false)
	}
}

// findHook returns the option with the commands of a hook, or nil.
func (h *hook) find(s *server, only *options.Set) *options.Entry {
	if !h.target.valid() {
		h.target = s.anyTarget(0)
	}
	if only != nil {
		return only.Local(h.name)
	}
	t := &h.target
	list := []*options.Set{s.sessionOptions}
	if t.session != nil {
		list[0] = t.session.options
	}
	if t.pane != nil {
		list = append(list, t.pane.options)
	}
	if t.link != nil {
		list = append(list, t.link.window.options)
	}
	for _, o := range list {
		if e := o.Get(h.name); e != nil {
			return e
		}
	}
	return nil
}

func (s *server) runHookOf(it *item, name string, p *payload, only *options.Set, expand bool) {
	if it != nil && it.state.flags&stateNoHooks != 0 {
		return
	}
	h := &hook{name: name, target: p.resolve(s), expand: expand, client: p.client("client")}
	e := h.find(s, only)
	if e == nil {
		return
	}
	if name[0] != '@' && e.Len() == 0 {
		e.Fire(s.now)
		return
	}
	h.formats = s.newFormats(h.client, it, formatNoJobs)
	p.addFormats(h.formats, "hook_")
	h.formats.add("hook", name)
	h.insert(s, it, e)
}

// runHook runs the hook that a command names (set-hook -R).
func (s *server) runHook(it *item, name string) {
	h := &hook{name: name, target: it.target, client: it.client, formats: s.newFormats(nil, nil, formatNoJobs)}
	h.formats.add("hook", name)
	h.insert(s, it, h.find(s, nil))
}

// parse reads the commands of a hook that are text.
func (h *hook) parse(s *server, text string) (*cmdlang.List, error) {
	if h.expand {
		t := &h.target
		ft := s.newFormats(nil, nil, 0)
		ft.defaults(h.client, t.session, t.link, t.pane)
		ft.merge(h.formats)
		text = ft.expand(text)
	}
	return s.parser(h.client).String(nil, text) //nolint:wrapcheck // the user reads its text
}

// insert puts the commands of a hook after an item, or at the end of the queue
// of the server when it is nil.
func (h *hook) insert(s *server, it *item, e *options.Entry) {
	if e == nil {
		s.log.Printf("hook %s not found", h.name)
		return
	}
	e.Fire(s.now)
	event := noEvent()
	if it != nil {
		event = it.state.event
	}
	state := newState(h.target, event, stateNoHooks)
	state.addFormats(s, h.formats)
	after := it
	add := func(list *cmdlang.List) {
		s.log.Printf("hook %s is: %s", h.name, list)
		items := s.commandItems(list, state)
		if after != nil {
			after = after.insertAfter(items)
		} else {
			// Without an item, each list waits for the one before it.
			after = s.queue.append(items)
		}
	}
	if h.name[0] == '@' {
		list, err := h.parse(s, e.Text())
		if err != nil {
			s.log.Printf("reading the hook %s: %v", h.name, err)
			return
		}
		add(list)
		return
	}
	for _, v := range e.Items() {
		if !h.expand {
			if list := v.Commands; list != nil {
				add(list)
			}
			continue
		}
		list, err := h.parse(s, v.Text)
		if err != nil {
			if it != nil {
				it.errorf("%v", err)
			}
			continue
		}
		add(list)
	}
}

// dropMonitors ends the monitors of a set of options that goes away.
func (s *server) dropMonitors(o *options.Set) {
	for k := range s.hookMonitors { // the order does not show
		if k.options == o {
			s.dropMonitor(o, k.name)
		}
	}
}

func (s *server) dropMonitor(o *options.Set, name string) {
	k := monitorKey{o, name}
	if m := s.hookMonitors[k]; m != nil {
		delete(s.hookMonitors, k)
		s.removeSink(m.sink)
		m.set.stop()
	}
}

// addMonitor makes the hook name of o run when the value of a format changes.
func (s *server) addMonitor(o *options.Set, sub subscription, t target, ses *session) {
	s.dropMonitor(o, sub.name)
	if o.Local(sub.name) == nil {
		o.SetText(sub.name, "", false)
	}
	m := &hookMonitor{options: o, target: t, kind: sub.kind, id: sub.id, format: sub.format}
	m.set = s.newMonitorSet(nil, ses, func(c *change) { s.monitorChanged(m, c) })
	m.sink = s.addSink(sub.name, func(name string, p *payload) {
		if p.monitor == m {
			s.runHookOf(s.queue.running(), name, p, m.options, true)
		}
	})
	s.hookMonitors[monitorKey{o, sub.name}] = m
	m.set.add(sub)
}

func (s *server) monitorChanged(m *hookMonitor, c *change) {
	p := &payload{monitor: m}
	switch {
	case c.link != nil && c.pane != nil && c.pane.window == c.link.window:
		p.setTarget(targetOfLinkPane(c.link, c.pane, 0))
	case c.link != nil:
		p.setTarget(targetOfLink(c.link, 0))
	case c.pane != nil:
		p.setTarget(targetOfPane(c.pane, 0))
	case c.session != nil:
		p.setTarget(targetOfSession(c.session, 0))
	default:
		p.setTarget(m.target)
	}
	p.setString("value", c.value)
	p.setString("last", c.last)
	if c.client != nil {
		p.setClient("client", c.client)
	}
	if c.session != nil {
		p.setSession("session", c.session)
	}
	if c.link != nil {
		if c.session == nil {
			p.setSession("session", c.link.session)
		}
		p.setWindow("window", c.link.window)
		p.setInt("window_index", c.link.index)
	}
	if c.pane != nil {
		p.setPane("pane", c.pane)
		if c.link == nil {
			p.setWindow("window", c.pane.window)
		}
	}
	s.fire(c.name, p)
}

// String returns the monitor as set-hook -B takes it, without the name.
func (m *hookMonitor) String() string { return m.kind.what(m.id) + ":" + m.format }

// fired returns how often the hook ran, and when it ran last.
func (m *hookMonitor) fired() (count int, last time.Time) {
	for _, w := range m.set.items {
		if !w.remove {
			return w.count, w.time
		}
	}
	return 0, time.Time{}
}
