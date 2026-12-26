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
	"fmt"
	"time"

	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/format"
)

// This file gives the engine of formats the objects of the server: the loops,
// the searches by name, the terminal of the client and the jobs.

// Names returns the names of the variables in the order of the table.
func (src *formatSource) Names() []string {
	names := make([]string, len(src.srv.variables))
	for i, v := range src.srv.variables {
		names[i] = v.name
	}
	return names
}

// HasSession reports whether a session has this name.
func (src *formatSource) HasSession(name string) bool { return src.srv.findSession(name) != nil }

// HasWindow reports whether a window of the session has this name.
func (src *formatSource) HasWindow(name string) (found, ok bool) {
	if src.session == nil {
		return false, false
	}
	for _, l := range src.session.links {
		if l.window.name == name {
			return true, true
		}
	}
	return false, true
}

// Same returns formats about the same objects.
func (src *formatSource) Same(setup func(*format.Tree)) *format.Tree {
	return src.child(src.asked, 0, setup, src.client, src.session, src.link, src.pane)
}

// child returns formats for a step of a loop. The variables of setup come
// before the objects, because the mode of a pane can replace them.
func (src *formatSource) child(asked *client, tag uint32, setup func(*format.Tree), c *client, ses *session, l *link, p *pane) *format.Tree {
	ft := src.srv.newFormats(asked, src.item, 0)
	ft.Tag = tag
	setup(ft.Tree)
	ft.defaults(c, ses, l, p)
	return ft.Tree
}

// sortOf returns the order of a loop.
func sortOf(by format.Sort) sortCriteria {
	order := sortByOrder
	switch by.Order {
	case format.ByOrder:
	case format.ByActivity:
		order = sortActivity
	case format.ByCreation:
		order = sortCreation
	case format.ByIndex:
		order = sortIndex
	case format.ByName:
		order = sortName
	case format.ByZ:
		order = sortZ
	}
	return sortCriteria{order: order, reversed: by.Reversed}
}

// Children returns the objects of a loop.
func (src *formatSource) Children(kind format.Kind, by format.Sort) (children []format.Child, ok bool) {
	order := sortOf(by)
	switch kind {
	case format.Sessions:
		return src.sessionChildren(order), true
	case format.Windows:
		if src.session == nil {
			return nil, false
		}
		return src.windowChildren(order), true
	case format.Panes:
		if src.window == nil {
			return nil, false
		}
		return src.paneChildren(order), true
	case format.Clients:
		return src.clientChildren(order), true
	}
	return nil, false
}

func (src *formatSource) sessionChildren(by sortCriteria) []format.Child {
	list := src.srv.sortedSessions(by)
	out := make([]format.Child, 0, len(list))
	for _, ses := range list {
		out = append(out, format.Child{
			Name:    fmt.Sprintf("$%d", ses.id),
			Current: src.client != nil && src.client.session == ses,
			Tree: func(setup func(*format.Tree)) *format.Tree {
				return src.child(src.asked, format.TagNone, setup, src.client, ses, nil, nil)
			},
		})
	}
	return out
}

func (src *formatSource) windowChildren(by sortCriteria) []format.Child {
	ses := src.session
	list := sortedLinks(ses.links, by)
	out := make([]format.Child, 0, len(list))
	for _, l := range list {
		out = append(out, format.Child{
			Name:    fmt.Sprintf("%d @%d", l.index, l.window.id),
			Current: l == ses.current,
			Tree: func(setup func(*format.Tree)) *format.Tree {
				return src.child(src.asked, format.TagWindow|l.window.id, setup, src.client, ses, l, nil)
			},
			Neighbour: l.eachNeighbourVariable,
		})
	}
	return out
}

// eachNeighbourVariable calls add for what the windows beside this one can read.
func (l *link) eachNeighbourVariable(add func(name, value string)) {
	add("window_index", fmt.Sprint(l.index))
	add("window_active", fmt.Sprint(number(l == l.session.current)))
	for o := range l.window.options.Entries() {
		if name := o.Name(); name != "" && name[0] == '@' {
			add(name, o.Format("", true))
		}
	}
}

func (src *formatSource) paneChildren(by sortCriteria) []format.Child {
	list := src.window.sortedPanes(by)
	out := make([]format.Child, 0, len(list))
	for _, p := range list {
		out = append(out, format.Child{
			Name:    fmt.Sprintf("%%%d", p.id),
			Current: p == src.window.active,
			Tree: func(setup func(*format.Tree)) *format.Tree {
				return src.child(src.asked, format.TagPane|p.id, setup, src.client, src.session, src.link, p)
			},
		})
	}
	return out
}

func (src *formatSource) clientChildren(by sortCriteria) []format.Child {
	list := src.srv.sortedClients(by)
	out := make([]format.Child, 0, len(list))
	for _, c := range list {
		out = append(out, format.Child{
			Name: c.name,
			Tree: func(setup func(*format.Tree)) *format.Tree {
				return src.child(c, format.TagNone, setup, c, src.session, src.link, src.pane)
			},
		})
	}
	return out
}

// Pane returns the pane to search, or nil.
func (src *formatSource) Pane() format.Pane {
	if src.pane == nil {
		return nil // and not a nil pane in an interface
	}
	return src.pane
}

// formatTerminal shows the terminal of a client to a format.
type formatTerminal struct{ tty *clientTTY }

// HasCapability reports whether the terminal has a capability of terminfo.
func (t formatTerminal) HasCapability(name string) bool { return t.tty.hasNamed(name) }

// HasFeature reports whether the terminal has a feature of tmux.
func (t formatTerminal) HasFeature(name string) bool { return t.tty.hasFeature(name) }

// Terminal returns the terminal of the client, or nil.
func (src *formatSource) Terminal() format.Terminal {
	c := src.client
	if c == nil || !c.tty.isOpen() || c.flags&clientUnattached != 0 {
		return nil
	}
	return formatTerminal{c.tty}
}

// Output says which colors the client can show.
func (src *formatSource) Output() *colour.Output {
	c := src.client
	if c == nil {
		return nil
	}
	out := colour.Output{Has256: true, HasRGB: true}
	if c.tty.isOpen() {
		out = c.tty.colours()
	}
	out.Theme = &c.themeColours
	return &out
}

// animationInterval is the time between two frames of an animation.
const animationInterval = 100 * time.Millisecond

// animateStatus draws the status line again for the next frame.
func (c *client) animateStatus() {
	if c.animationTimer.pending() || c.flags&clientDead != 0 {
		return
	}
	c.animationTimer = c.srv.after(animationInterval, func() {
		if c.message == nil && c.prompt == nil {
			c.redrawStatusLater()
		}
	})
}

// formatJobs returns the jobs of the formats of a client, which can be nil. A
// client that is gone runs none.
func (s *server) formatJobs(c *client) *format.Jobs {
	switch {
	case c == nil:
		return s.ownJobs
	case c.flags&clientDead != 0:
		return nil
	case c.formatJobs == nil:
		c.formatJobs = s.newFormatJobs(c)
	}
	return c.formatJobs
}

// newFormatJobs returns an empty set of jobs for a client, which can be nil.
func (s *server) newFormatJobs(c *client) *format.Jobs {
	run := func(command string, out *format.Output) (stop func(), ok bool) {
		take := func(j *job) { out.Write(j.takeOutput()) } //nolint:errcheck // it takes all
		j, err := s.startJob(jobConfig{
			command: command, cwd: s.cwdOf(c, nil), flags: jobNoWait, updated: take,
			completed: func(j *job) {
				take(j)
				_ = out.Close() // it returns no error
			},
		})
		if err != nil {
			s.log.Printf("starting the job of a format: %v", err)
			return nil, false
		}
		return j.free, true
	}
	if c == nil {
		return format.NewJobs(run, nil)
	}
	return format.NewJobs(run, c.redrawStatusLater)
}

// formatClientLost ends the jobs of a client that is gone.
func (s *server) formatClientLost(c *client) {
	c.animationTimer.stop()
	if c.formatJobs != nil {
		c.formatJobs.Close()
		c.formatJobs = nil
	}
}

// tidyFormats forgets the jobs that did not run for an hour.
func (s *server) tidyFormats() {
	s.ownJobs.Tidy(s.now)
	for _, c := range s.clients {
		if c.formatJobs != nil {
			c.formatJobs.Tidy(s.now)
		}
	}
}
