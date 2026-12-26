/*
 * Copyright (c) 2026 Dane Jensen <dhcjensen@gmail.com>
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
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/xo/hail/guests/tmux/internal/key"
)

// This file sorts the lists that sort.c of tmux sorts, for the commands and the
// loops of formats.

// attachedList returns the clients that look at a session.
func (s *server) attachedList() []*client {
	var list []*client
	for _, c := range s.clients {
		if c.flags&clientUnattached == 0 && c.flags&clientAttached != 0 {
			list = append(list, c)
		}
	}
	return list
}

func (s *server) sortedClients(by sortCriteria) []*client {
	return sorted(s.attachedList(), by, func(a, b *client) int {
		n := 0
		switch by.order {
		case sortSize:
			ax, ay := a.tty.size()
			bx, by := b.tty.size()
			n = cmp.Or(cmp.Compare(ax, bx), cmp.Compare(ay, by))
		case sortCreation:
			n = compareTimes(a.created, b.created)
		case sortActivity:
			n = compareTimes(b.activity, a.activity)
		}
		return cmp.Or(n, strings.Compare(a.name, b.name))
	})
}

// compareTimes compares two times as C does, which counts microseconds.
func compareTimes(a, b time.Time) int { return cmp.Compare(a.UnixMicro(), b.UnixMicro()) }

func sortedLinks(list []*link, by sortCriteria) []*link {
	return sorted(list, by, func(a, b *link) int {
		v, w := a.window, b.window
		n := 0
		switch by.order {
		case sortIndex:
			n = cmp.Compare(a.index, b.index)
		case sortCreation:
			n = compareTimes(v.created, w.created)
		case sortActivity:
			n = compareTimes(w.activity, v.activity)
		case sortSize:
			n = cmp.Compare(v.width*v.height, w.width*w.height)
		}
		return cmp.Or(n, strings.Compare(v.name, w.name))
	})
}

// allLinks returns the windows of all sessions.
func (s *server) allLinks() []*link {
	var list []*link
	for _, ses := range s.sessions {
		list = append(list, ses.links...)
	}
	return list
}

func (w *window) sortedPanes(by sortCriteria) []*pane {
	return sorted(w.panes, by, func(a, b *pane) int {
		n := 0
		switch by.order {
		case sortActivity:
			n = cmp.Compare(a.activePoint, b.activePoint)
		case sortCreation:
			n = cmp.Compare(a.id, b.id)
		case sortSize:
			n = cmp.Compare(a.width*a.height, b.width*b.height)
		case sortIndex:
			n = cmp.Compare(a.index(), b.index())
		case sortZ:
			n = cmp.Compare(a.depth(), b.depth())
		}
		return cmp.Or(n, strings.Compare(a.view.Shown.Title, b.view.Shown.Title))
	})
}

// depth returns how many floating panes are in front of the pane. For a tiled
// pane it is one more.
func (p *pane) depth() int {
	w, n := p.window, 0
	for _, o := range w.front {
		raised := o == w.modal || o.isFloating()
		if o == p {
			if !raised {
				n++
			}
			break
		}
		if raised {
			n++
		}
	}
	return n
}

func (s *server) sortedBuffers(by sortCriteria) []*pasteBuffer {
	return sorted(s.buffers.list, by, func(a, b *pasteBuffer) int {
		n := 0
		switch by.order {
		case sortCreation:
			n = cmp.Compare(b.order, a.order)
		case sortSize:
			n = cmp.Compare(len(a.data), len(b.data))
		}
		return cmp.Or(n, strings.Compare(a.name, b.name))
	})
}

func sortedBindings(list []*binding, by sortCriteria) []*binding {
	return sorted(list, by, func(a, b *binding) int {
		n := 0
		switch by.order {
		case sortIndex:
			n = cmp.Compare(a.key, b.key)
		case sortModifier:
			n = cmp.Compare(a.key&key.MaskModifiers, b.key&key.MaskModifiers)
		}
		return cmp.Or(n, compareFold(a.table, b.table), cmp.Compare(a.key, b.key))
	})
}

// compareFold is strcasecmp.
func compareFold(a, b string) int {
	lower := func(c byte) byte {
		if c >= 'A' && c <= 'Z' {
			return c + 'a' - 'A'
		}
		return c
	}
	return slices.CompareFunc([]byte(a), []byte(b), func(x, y byte) int { return cmp.Compare(lower(x), lower(y)) })
}
