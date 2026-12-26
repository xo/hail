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
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/xo/hail/guests/tmux/internal/environ"
	"github.com/xo/hail/guests/tmux/internal/options"
	"github.com/xo/hail/guests/tmux/internal/term"
)

// session is a list of windows that a client looks at.
type session struct {
	srv  *server
	id   uint32
	name string
	cwd  string

	created, lastAttached, activity time.Time

	lockTimer *timer

	// current is the link that the clients see. It is nil when the session
	// is destroyed.
	current *link
	// last holds the links that were current, the newest first.
	last []*link
	// links is in the order of the index.
	links links

	status statusCache

	options *options.Set
	environ *environ.Env
	alerted bool
	// attached is how many clients look at the session.
	attached int
	// modes are the modes of the terminal of the client that made the
	// session. New panes get their control characters.
	modes *term.Modes
}

// sessionGroup is a set of sessions with the same windows.
type sessionGroup struct {
	name     string
	sessions []*session
}

// sessionAlive reports whether ses is not destroyed.
func (s *server) sessionAlive(ses *session) bool {
	return ses != nil && slices.Contains(s.sessions, ses)
}

func (s *server) searchSession(name string) (int, bool) {
	return slices.BinarySearchFunc(s.sessions, name, func(ses *session, name string) int {
		return strings.Compare(ses.name, name)
	})
}

// findSession returns the session with a name, or nil.
func (s *server) findSession(name string) *session {
	if i, ok := s.searchSession(name); ok {
		return s.sessions[i]
	}
	return nil
}

// sessionByID returns the session that $NUMBER names, or nil.
func (s *server) sessionByID(text string) *session {
	id, ok := parseID('$', text)
	if !ok {
		return nil
	}
	for _, ses := range s.sessions {
		if ses.id == id {
			return ses
		}
	}
	return nil
}

func (s *server) insertSession(ses *session) {
	i, _ := s.searchSession(ses.name)
	s.sessions = slices.Insert(s.sessions, i, ses)
}

// sessionConfig is what a new session starts with.
type sessionConfig struct {
	// name is the name when named is true. It can be empty. Another session
	// takes its number as its name, after prefix and a hyphen when prefix is
	// not empty.
	name, prefix string
	named        bool
	cwd          string
	environ      *environ.Env
	options      *options.Set
	modes        *term.Modes
}

func (s *server) newSession(c sessionConfig) *session {
	ses := &session{srv: s, cwd: c.cwd, environ: c.environ, options: c.options, modes: c.modes}
	ses.updateStatusCache()
	ses.id = s.nextSession
	s.nextSession++
	ses.name = c.name
	if !c.named {
		for {
			ses.name = fmt.Sprint(ses.id)
			if c.prefix != "" {
				ses.name = c.prefix + "-" + ses.name
			}
			if s.findSession(ses.name) == nil {
				break
			}
			ses.id = s.nextSession
			s.nextSession++
		}
	}
	s.insertSession(ses)
	s.log.Printf("new session %s $%d", ses.name, ses.id)
	ses.created = time.Now()
	ses.updateActivity(ses.created)
	return ses
}

// rename gives the session another name and keeps the order of the sessions.
func (ses *session) rename(name string) {
	s := ses.srv
	s.sessions = slices.DeleteFunc(s.sessions, func(o *session) bool { return o == ses })
	ses.name = name
	s.insertSession(ses)
}

// destroy ends the session. Its windows end when no other session has them.
func (ses *session) destroy(notify bool) {
	s := ses.srv
	s.log.Printf("session %s destroyed", ses.name)
	if ses.current == nil {
		return
	}
	ses.current = nil
	s.sessions = slices.DeleteFunc(s.sessions, func(o *session) bool { return o == ses })
	if notify {
		s.fireSession("session-closed", ses)
	}
	ses.modes = nil
	ses.lockTimer.stop()
	ses.leaveGroup()
	ses.last = nil
	for len(ses.links) > 0 {
		l := ses.links[0]
		s.fireLink("window-unlinked", l)
		ses.links.remove(l)
	}
	s.dropMonitors(ses.options)
}

func (ses *session) lockTimeout() {
	if ses.attached == 0 {
		return
	}
	ses.srv.lockSession(ses)
	ses.srv.recalculateSizes()
}

// updateActivity says that somebody used the session at a time. The time to
// lock it starts again.
func (ses *session) updateActivity(at time.Time) {
	ses.activity = at
	ses.lockTimer.stop()
	if ses.attached == 0 {
		return
	}
	if n := ses.options.Number("lock-after-time"); n != 0 {
		ses.lockTimer = ses.srv.after(time.Duration(n)*time.Second, ses.lockTimeout)
	}
}

// neighbor returns the session that is step places after ses in the order that
// the user asked for.
func (ses *session) neighbor(step int, order sortCriteria) *session {
	if !ses.srv.sessionAlive(ses) {
		return nil
	}
	list := ses.srv.sortedSessions(order)
	i := slices.Index(list, ses) + step
	return list[(i+len(list))%len(list)]
}

// attach links a window to the session.
func (ses *session) attach(w *window, index int) (*link, error) {
	l := ses.links.add(index)
	if l == nil {
		return nil, fmt.Errorf("index in use: %d", index)
	}
	l.session = ses
	l.setWindow(w)
	ses.srv.fireLink("window-linked", l)
	ses.synchronizeGroup()
	return l, nil
}

// detach removes a link. It returns true, and removes nothing, when the link is
// the only one. The caller must then destroy the session.
func (ses *session) detach(l *link) bool {
	if len(ses.links) == 1 && ses.links[0] == l {
		return true
	}
	if ses.current == l && !ses.selectLast().moved() && !ses.selectPrevious(false).moved() {
		ses.selectNext(false)
	}
	l.flags &^= alertFlags
	ses.srv.fireLink("window-unlinked", l)
	ses.dropLast(l)
	ses.links.remove(l)
	ses.synchronizeGroup()
	return false
}

func (ses *session) has(w *window) bool {
	return slices.ContainsFunc(w.links, func(l *link) bool { return l.session == ses })
}

// isLinked reports whether a window of the session is in a session outside its
// group too.
func (ses *session) isLinked(w *window) bool {
	if g := ses.group(); g != nil {
		return len(w.links) != len(g.sessions)
	}
	return len(w.links) != 1
}

// selected says what a change of the current window did.
type selected int

const (
	selectedNone selected = -1 // there is no such window
	selectedNew  selected = 0
	selectedSame selected = 1
)

func (r selected) moved() bool { return r == selectedNew }

func (l *link) hasAlert() bool { return l.flags&alertFlags != 0 }

// step finds the next link in a direction, or the first one from the other end.
func (ses *session) step(step int, alert bool) selected {
	if ses.current == nil {
		return selectedNone
	}
	n := len(ses.links)
	at := slices.Index(ses.links, ses.current)
	for i := 1; i <= n; i++ {
		l := ses.links[((at+i*step)%n+n)%n]
		if !alert || l.hasAlert() {
			return ses.selectLink(l)
		}
	}
	return selectedNone
}

func (ses *session) selectNext(alert bool) selected     { return ses.step(1, alert) }
func (ses *session) selectPrevious(alert bool) selected { return ses.step(-1, alert) }

func (ses *session) selectIndex(index int) selected { return ses.selectLink(ses.links.find(index)) }

// selectLast goes back to the window before the current one.
func (ses *session) selectLast() selected {
	if len(ses.last) == 0 {
		return selectedNone
	}
	return ses.selectLink(ses.last[0])
}

// pushLast makes l the newest of the links that were current.
func (ses *session) pushLast(l *link) {
	if l != nil {
		ses.dropLast(l)
		ses.last = slices.Insert(ses.last, 0, l)
	}
}

func (ses *session) dropLast(l *link) {
	ses.last = slices.DeleteFunc(ses.last, func(o *link) bool { return o == l })
}

// selectLink makes l the current link.
func (ses *session) selectLink(l *link) selected {
	old := ses.current
	switch l {
	case nil:
		return selectedNone
	case old:
		return selectedSame
	}
	s := ses.srv
	ses.dropLast(l)
	ses.pushLast(old)
	ses.current = l
	l.window.flags |= windowUpdatePointer
	if s.options.Flag("focus-events") {
		if old != nil {
			old.window.updateFocus()
		}
		l.window.updateFocus()
	}
	l.clearAlerts()
	l.window.updateActivity()
	s.updateWindowOffset(l.window)

	p := &payload{}
	p.setTarget(targetOfLink(l, 0))
	p.setSession("session", ses)
	p.setWindow("window", l.window)
	p.setWindow("new_window", l.window)
	p.setInt("window_index", l.index)
	p.setInt("new_window_index", l.index)
	if old != nil {
		p.setWindow("old_window", old.window)
		p.setInt("old_window_index", old.index)
	}
	s.fire("session-window-changed", p)
	return selectedNew
}

// group returns the group of the session, or nil.
func (ses *session) group() *sessionGroup {
	for _, g := range ses.srv.groups {
		if slices.Contains(g.sessions, ses) {
			return g
		}
	}
	return nil
}

func (s *server) searchGroup(name string) (int, bool) {
	return slices.BinarySearchFunc(s.groups, name, func(g *sessionGroup, name string) int {
		return cmp.Compare(g.name, name)
	})
}

func (s *server) findGroup(name string) *sessionGroup {
	if i, ok := s.searchGroup(name); ok {
		return s.groups[i]
	}
	return nil
}

// newGroup returns the group with a name, and makes it when there is none.
func (s *server) newGroup(name string) *sessionGroup {
	i, ok := s.searchGroup(name)
	if !ok {
		s.groups = slices.Insert(s.groups, i, &sessionGroup{name: name})
	}
	return s.groups[i]
}

func (s *server) fireGroup(name string, g *sessionGroup, ses *session) {
	p := &payload{}
	if s.sessionAlive(ses) {
		p.setTarget(targetOfSession(ses, 0))
	}
	p.setSession("session", ses)
	p.setString("group", g.name)
	p.setInt("group_size", len(g.sessions))
	s.fire(name, p)
}

func (s *server) addToGroup(g *sessionGroup, ses *session) {
	if ses.group() != nil {
		return
	}
	g.sessions = append(g.sessions, ses)
	if len(g.sessions) > 1 {
		ses.synchronize(g.sessions[0])
	}
	s.fireGroup("session-added-to-group", g, ses)
}

func (ses *session) leaveGroup() {
	g := ses.group()
	if g == nil {
		return
	}
	s := ses.srv
	s.fireGroup("session-removed-from-group", g, ses)
	g.sessions = slices.DeleteFunc(g.sessions, func(o *session) bool { return o == ses })
	if len(g.sessions) == 0 {
		s.groups = slices.DeleteFunc(s.groups, func(o *sessionGroup) bool { return o == g })
	}
}

// attachedCount returns how many clients look at a session of the group.
func (g *sessionGroup) attachedCount() int {
	n := 0
	for _, ses := range g.sessions {
		n += ses.attached
	}
	return n
}

// synchronizeGroup gives the windows of ses to the other sessions of its group.
func (ses *session) synchronizeGroup() {
	g := ses.group()
	if g == nil {
		return
	}
	for _, o := range g.sessions {
		if o != ses {
			o.synchronize(ses)
		}
	}
}

// synchronize replaces the links of ses by those of target. It keeps the
// current window and the order of the last ones as far as they exist.
func (ses *session) synchronize(target *session) {
	if len(target.links) == 0 {
		return // it ends soon
	}
	if ses.current != nil && target.links.find(ses.current.index) == nil &&
		!ses.selectLast().moved() && !ses.selectPrevious(false).moved() {
		ses.selectNext(false)
	}
	old, oldLast := ses.links, ses.last
	ses.links, ses.last = nil, nil
	for _, l := range target.links {
		n := ses.links.add(l.index)
		n.session = ses
		n.setWindow(l.window)
		ses.srv.fireLink("window-linked", n)
		n.flags |= l.flags & alertFlags
	}
	if ses.current != nil {
		ses.current = ses.links.find(ses.current.index)
	}
	if ses.current == nil {
		ses.current = ses.links[0]
	}
	for _, l := range oldLast {
		if n := ses.links.find(l.index); n != nil {
			ses.last = append(ses.last, n)
		}
	}
	for len(old) > 0 {
		l := old[0]
		if ses.links.findWindow(l.window) == nil {
			ses.srv.fireLink("window-unlinked", l)
		}
		old.remove(l)
	}
}

// renumber gives the windows the numbers from the option base-index on.
func (ses *session) renumber() {
	s := ses.srv
	index := int(ses.options.Number("base-index"))
	if len(ses.links) > maxIndex-index+1 {
		return
	}
	old, oldLast := ses.links, ses.last
	ses.links, ses.last = nil, nil
	var current, marked *link
	for i, l := range old {
		n := ses.links.add(index + i)
		n.session = ses
		n.setWindow(l.window)
		n.flags |= l.flags & alertFlags
		if l == s.marked.link {
			marked = n
		}
		if l == ses.current {
			current = n
		}
	}
	for _, l := range oldLast {
		// C tmux puts a window with two links into its list twice, and then
		// never comes to the end of the list.
		if n := ses.links.findWindow(l.window); n != nil && !slices.Contains(ses.last, n) {
			ses.last = append(ses.last, n)
		}
	}
	if marked != nil {
		s.marked.link = marked
	}
	if current == nil {
		current = ses.links.find(0)
	}
	ses.current = current
	for len(old) > 0 {
		old.remove(old[0])
	}
}

// themeChanged tells each pane of the session that the colors changed.
func (ses *session) themeChanged() {
	if ses == nil {
		return
	}
	for _, l := range ses.links {
		for _, p := range l.window.panes {
			p.flags |= paneThemeChanged
		}
	}
}

// updateHistory uses the option history-limit for each pane.
func (ses *session) updateHistory() {
	limit := int(ses.options.Number("history-limit"))
	for _, l := range ses.links {
		for _, p := range l.window.panes {
			p.base.Grid.HLimit = limit
			p.base.Grid.CollectHistory(true)
		}
	}
}
