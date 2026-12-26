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

	"github.com/xo/hail/guests/tmux/internal/cmdlang"
)

// waits are the commands wait-for that wait.
type waits struct {
	channels []*waitChannel // in the order of the name
	events   []*eventWait   // the oldest first
}

type waitChannel struct {
	name            string
	locked, woken   bool
	waiters, queued []*item
}

// eventWait waits for an event.
type eventWait struct {
	item           *item
	name           string
	filter, format string
	hasFormat      bool
	hasFilter      bool
	stream         bool
	verbose        bool
	firing         bool
	sink           *sink
}

func (s *server) searchChannel(name string) (int, bool) {
	return slices.BinarySearchFunc(s.waits.channels, name, func(w *waitChannel, name string) int {
		return strings.Compare(w.name, name)
	})
}

func (s *server) findChannel(name string) *waitChannel {
	if i, ok := s.searchChannel(name); ok {
		return s.waits.channels[i]
	}
	return nil
}

func (s *server) channel(name string) *waitChannel {
	i, ok := s.searchChannel(name)
	if !ok {
		s.waits.channels = slices.Insert(s.waits.channels, i, &waitChannel{name: name})
	}
	return s.waits.channels[i]
}

func (s *server) dropChannel(w *waitChannel) {
	s.waits.channels = slices.DeleteFunc(s.waits.channels, func(o *waitChannel) bool { return o == w })
}

// dropWoken removes a channel that is awake and that nobody waits for.
func (s *server) dropWoken(w *waitChannel) {
	if !w.locked && w.woken && len(w.waiters) == 0 {
		s.dropChannel(w)
	}
}

func (s *server) dropEmpty(w *waitChannel) {
	if !w.locked && !w.woken && len(w.waiters) == 0 && len(w.queued) == 0 {
		s.dropChannel(w)
	}
}

func (it *item) clientName() string {
	if it.client == nil {
		return ""
	}
	return it.client.name
}

func (it *item) cmdWaitFor(args *cmdlang.Args) result {
	s := it.srv
	name, _ := args.Text(0)
	if args.Has('E') {
		return it.waitForEvent(name, args)
	}
	w := s.findChannel(name)
	switch {
	case args.Has('l'):
		if w != nil {
			for _, o := range slices.Concat(w.waiters, w.queued) {
				it.printf("%s", o.clientName())
			}
		}
	case args.Has('w'):
		client, _ := args.Get('w')
		s.wakeClient(w, client)
	case args.Has('S'):
		s.signalChannel(s.channel(name))
	case args.Has('L'):
		if it.client == nil {
			it.errorf("not able to lock")
			return resultError
		}
		if w = s.channel(name); w.locked {
			w.queued = append(w.queued, it)
			return resultWait
		}
		w.locked = true
	case args.Has('U'):
		if w == nil || !w.locked {
			it.errorf("channel %s not locked", name)
			return resultError
		}
		if len(w.queued) > 0 {
			o := w.queued[0]
			w.queued = w.queued[1:]
			o.proceed()
		} else {
			w.locked = false
			s.dropWoken(w)
		}
	default:
		if it.client == nil {
			it.errorf("not able to wait")
			return resultError
		}
		if w = s.channel(name); !w.woken {
			w.waiters = append(w.waiters, it)
			return resultWait
		}
		s.dropWoken(w)
	}
	return resultNormal
}

func (s *server) signalChannel(w *waitChannel) {
	if len(w.waiters) == 0 && !w.woken {
		w.woken = true
		return
	}
	waiters := w.waiters
	w.waiters = nil
	for _, o := range waiters {
		o.proceed()
	}
	s.dropWoken(w)
}

// wakeClient ends one wait of a client.
func (s *server) wakeClient(w *waitChannel, name string) {
	if w == nil {
		return
	}
	is := func(o *item) bool { return o.clientName() == name }
	if i := slices.IndexFunc(w.waiters, is); i >= 0 {
		o := w.waiters[i]
		w.waiters = slices.Delete(w.waiters, i, i+1)
		o.proceed()
		s.dropEmpty(w)
	} else if i := slices.IndexFunc(w.queued, is); i >= 0 {
		o := w.queued[i]
		w.queued = slices.Delete(w.queued, i, i+1)
		o.errorf("channel %s still locked", w.name)
		o.proceed()
		s.dropEmpty(w)
	}
}

func (it *item) waitForEvent(name string, args *cmdlang.Args) result {
	s, c := it.srv, it.client
	if !isHook(name) {
		it.errorf("invalid event: %s", name)
		return resultError
	}
	if args.Has('l') {
		for _, e := range slices.Clone(s.waits.events) {
			if e.name == name {
				it.printf("%s", e.item.clientName())
			}
		}
		return resultNormal
	}
	if client, ok := args.Get('w'); ok {
		for _, e := range s.waits.events {
			if e.name == name && e.item.clientName() == client {
				s.endEventWait(e)
				return resultNormal
			}
		}
		it.errorf("waiter %s not found", client)
		return resultError
	}
	e := &eventWait{item: it, name: name, stream: args.Has('s'), verbose: args.Has('v')}
	e.filter, e.hasFilter = args.Get('F')
	e.format, e.hasFormat = args.Get('o')
	problem := ""
	switch {
	case e.stream && e.verbose:
		problem = "-s and -v cannot be used together"
	case c == nil:
		problem = "not able to wait"
	case e.stream && (c.session != nil || !c.canPrint()):
		problem = "can't stream from attached or control client"
	case e.verbose && e.hasFilter && c.flags&clientControl != 0:
		problem = "-v and -F cannot be used together in control mode"
	}
	if problem != "" {
		it.errorf("%s", problem)
		return resultError
	}
	e.sink = s.addSink(name, e.arrived)
	s.waits.events = append(s.waits.events, e)
	return resultWait
}

func (s *server) endEventWait(e *eventWait) {
	s.waits.events = slices.DeleteFunc(slices.Clone(s.waits.events), func(o *eventWait) bool { return o == e })
	s.removeSink(e.sink)
	e.item.proceed()
}

func (e *eventWait) arrived(name string, p *payload) {
	if e.firing {
		return
	}
	e.firing = true
	defer func() { e.firing = false }()
	it := e.item
	if e.verbose {
		for _, v := range p.items {
			if !strings.HasPrefix(v.name, "_") {
				it.printf("%s=%s", v.name, v)
			}
		}
	}
	var ft *formats
	if e.hasFilter || e.hasFormat {
		ft = it.srv.newFormats(it.client, it, formatNoJobs)
		p.addFormats(ft, "")
		p.addFormats(ft, "event_")
	}
	if e.hasFilter && !formatTrue(ft.expand(e.filter)) {
		return
	}
	if e.hasFormat {
		it.printf("%s", ft.expand(e.format))
	} else if e.stream {
		it.printf("%s", name)
	}
	if !e.stream {
		it.srv.endEventWait(e)
	}
}

// waitClientLost ends each wait of a client that is gone.
func (s *server) waitClientLost(c *client) {
	s.endWaits(func(it *item) bool { return it.client == c })
	for _, w := range slices.Clone(s.waits.channels) {
		s.dropEmpty(w)
	}
}

// flushWaits ends all waits.
func (s *server) flushWaits() {
	s.endWaits(func(*item) bool { return true })
	s.waits.channels = nil
}

func (s *server) endWaits(is func(*item) bool) {
	for _, e := range slices.Clone(s.waits.events) {
		if is(e.item) {
			s.endEventWait(e)
		}
	}
	for _, w := range s.waits.channels {
		for _, list := range []*[]*item{&w.waiters, &w.queued} {
			for _, o := range *list {
				if is(o) {
					o.proceed()
				}
			}
			*list = slices.DeleteFunc(*list, is)
		}
	}
}
