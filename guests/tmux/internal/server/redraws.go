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
	"errors"
	"slices"
	"strconv"
	"time"

	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/screen"
)

// eachClient calls fn for each client whose current window is w.
func (w *window) eachClient(fn func(*client)) {
	for _, c := range w.srv.clients {
		if c.session != nil && c.session.current != nil && c.session.current.window == w {
			fn(c)
		}
	}
}

func (w *window) redrawAll()     { w.eachClient((*client).redraw) }
func (w *window) redrawMenu()    { w.eachClient(func(c *client) { c.flags |= clientRedrawMenu }) }
func (w *window) redrawBorders() { w.eachClient(func(c *client) { c.flags |= clientRedrawBorders }) }

// redrawStatus draws the status line of each session with the window again.
func (w *window) redrawStatus() {
	for _, ses := range w.srv.sessions {
		if ses.has(w) {
			w.srv.redrawStatusOfSession(ses)
		}
	}
}

func (c *client) redraw()            { c.flags |= clientRedrawAll }
func (c *client) redrawStatusLater() { c.flags |= clientRedrawStatus }

func (s *server) redrawStatusOfSession(ses *session) {
	for _, c := range s.clients {
		if c.session == ses {
			c.redrawStatusLater()
		}
	}
}

func (s *server) redrawSession(ses *session) {
	for _, c := range s.clients {
		if c.session == ses {
			c.redraw()
		}
	}
}

// withGroup returns the sessions of the group of ses, or ses alone.
func (ses *session) withGroup() []*session {
	if g := ses.group(); g != nil {
		return slices.Clone(g.sessions)
	}
	return []*session{ses}
}

func (ses *session) redrawGroup() {
	for _, o := range ses.withGroup() {
		ses.srv.redrawSession(o)
	}
}

func (ses *session) redrawGroupStatus() {
	for _, o := range ses.withGroup() {
		ses.srv.redrawStatusOfSession(o)
	}
}

func (s *server) lockAll() {
	for _, c := range slices.Clone(s.clients) {
		if c.session != nil {
			c.lock()
		}
	}
}

func (s *server) lockSession(ses *session) {
	for _, c := range slices.Clone(s.clients) {
		if c.session == ses {
			c.lock()
		}
	}
}

// closePane removes a pane from the layout and the window.
func (w *window) closePane(p *pane) {
	w.srv.forgetMousePane(p)
	w.layout.Close(p)
	w.removePane(p)
}

func (s *server) killPane(p *pane) {
	w := p.window
	if len(w.panes) == 1 {
		s.killWindow(w, true)
		s.recalculateSizes()
		return
	}
	w.pushZoom(false, p.flags&paneAlwaysOnTop != 0)
	w.closePane(p)
	w.popZoom()
	w.redrawAll()
}

// killWindow removes the window from each session. A session without another
// window ends.
func (s *server) killWindow(w *window, renumber bool) {
	for {
		i := slices.IndexFunc(s.sessions, func(ses *session) bool { return ses.has(w) })
		if i < 0 {
			break
		}
		ses := s.sessions[i]
		if w.unzoom(true) {
			w.redrawAll()
		}
		ended := false
		for l := ses.links.findWindow(w); l != nil && !ended; l = ses.links.findWindow(w) {
			if ended = ses.detach(l); ended {
				s.destroySessionGroup(ses)
			} else {
				ses.redrawGroup()
			}
		}
		if renumber && !ended {
			ses.renumberGroup()
		}
	}
	s.recalculateSizes()
}

// renumberGroup numbers the windows again when the option renumber-windows says
// so.
func (ses *session) renumberGroup() {
	if ses.options.Flag("renumber-windows") {
		for _, o := range ses.withGroup() {
			o.renumber()
		}
	}
}

// linkWindow puts the window of a link into another session too.
func (s *server) linkWindow(from *link, to *session, index int, kill, selectIt bool) error {
	if g := from.session.group(); from.session != to && g != nil && g == to.group() {
		return errors.New("sessions are grouped")
	}
	var l *link
	if index != -1 {
		l = to.links.find(index)
	}
	if l != nil {
		if l.window == from.window {
			return errors.New("same index: " + strconv.Itoa(index))
		}
		if kill {
			// The session can lose its only window here.
			s.fireLink("window-unlinked", l)
			l.flags &^= alertFlags
			to.dropLast(l)
			to.links.remove(l)
			if l == to.current {
				selectIt = true
				to.current = nil
			}
		}
	}
	if index == -1 {
		index = -1 - int(to.options.Number("base-index"))
	}
	n, err := to.attach(from.window, index)
	if err != nil {
		return err
	}
	if s.marked.link == from {
		s.marked.link = n
	}
	if selectIt {
		to.selectLink(n)
	}
	to.redrawGroup()
	return nil
}

func (s *server) unlinkWindow(l *link) {
	ses := l.session
	if ses.detach(l) {
		s.destroySessionGroup(ses)
	} else {
		ses.redrawGroup()
	}
}

// destroyPane is for a pane whose program ended. The pane goes away, or stays
// with a line that says so.
func (s *server) destroyPane(p *pane, notify bool) {
	w := p.window
	p.view.FlushBatch()
	p.detachTerminal()
	p.pipe.close()
	p.pipe = nil
	if p.flags&paneStatusReady == 0 {
		return
	}
	if p.program.State != "" {
		p.clearProgram(false)
		w.redrawStatus()
		w.redrawBorders()
	}
	remains := false
	switch p.options.Number("remain-on-exit") {
	case remainOn, remainKey:
		remains = true
	case remainFailed, remainKeyFailed:
		remains = !p.status.Success()
	}
	if remains {
		p.showEnd(notify)
		return
	}
	if notify {
		p.fireEnd("pane-exited")
	}
	w.pushZoom(false, p.flags&paneAlwaysOnTop != 0)
	w.closePane(p)
	if len(w.panes) == 0 {
		s.killWindow(w, true)
	} else {
		w.popZoom()
		w.redrawAll()
	}
}

// showEnd keeps a pane whose program ended.
func (p *pane) showEnd(notify bool) {
	if p.flags&paneStatusDrawn != 0 {
		return
	}
	p.flags |= paneStatusDrawn
	p.diedAt = time.Now()
	if notify {
		p.fireEnd("pane-died")
	}
	if format := p.options.Text("remain-on-exit-format"); format != "" {
		sy := p.base.SY()
		w := p.view.Writer(p.base)
		w.SetScrollRegion(0, sy-1)
		w.MoveCursor(0, sy-1, false)
		w.Linefeed(true, 8)
		base := grid.DefaultCell()
		drawFormat(w, &base, p.base.SX(), p.srv().expandFor(format, nil, nil, nil, p))
		w.Stop()
	}
	p.base.Mode &^= screen.ModeCursor
	p.flags |= paneRedraw
	p.finishWait()
}

func (p *pane) fireEnd(name string) {
	e := &payload{}
	e.setTarget(targetOfPane(p, 0))
	e.setPane("pane", p)
	e.setWindow("window", p.window)
	if p.status.Signal != 0 {
		e.setString("exit_signal", strconv.Itoa(p.status.Signal))
	} else {
		e.setInt("exit_status", int(p.status.Code))
	}
	e.setInt("exit_success", number(p.status.Success()))
	p.srv().fire(name, e)
}

func (s *server) destroySessionGroup(ses *session) {
	for _, o := range ses.withGroup() {
		s.destroySession(o)
		o.destroy(true)
	}
}

// newest returns the session that somebody used last, other than ses, or nil.
func (s *server) newest(ses *session, detached bool) *session {
	var best *session
	for _, o := range s.sessions {
		if o != ses && (!detached || o.attached == 0) && (best == nil || o.activity.After(best.activity)) {
			best = o
		}
	}
	return best
}

// The values of the option detach-on-destroy.
const (
	detachOff = iota
	detachOn
	detachNoDetached
	detachPrevious
	detachNext
)

// destroySession moves the clients of a session that ends to another one, or
// ends them.
func (s *server) destroySession(ses *session) {
	var next, other *session
	kind := ses.options.Number("detach-on-destroy")
	switch kind {
	case detachOff:
		next = s.newest(ses, false)
	case detachNoDetached:
		next = s.newest(ses, true)
	case detachPrevious:
		next = ses.neighbor(-1, sortCriteria{order: sortName})
	case detachNext:
		next = ses.neighbor(1, sortCriteria{order: sortName})
	}
	if next == ses {
		next = nil
	}
	if next == nil && (kind == detachOn || kind == detachNoDetached) {
		other = s.newest(ses, false)
	}
	for _, c := range slices.Clone(s.clients) {
		if c.session != ses {
			continue
		}
		to := next
		if to == nil && c.flags&clientNoDetachOnDestroy != 0 {
			to = other
		}
		c.session, c.lastSession = nil, nil
		c.setSession(to)
		if to == nil {
			c.flags |= clientExit
		}
	}
	s.recalculateSizes()
}

// The values of the option destroy-unattached.
const (
	unattachedStay = iota
	unattachedEnd
	unattachedKeepLast
	unattachedKeepGroup
)

// checkUnattached ends the sessions that no client looks at, when their option
// destroy-unattached says so.
func (s *server) checkUnattached() {
	for _, ses := range slices.Clone(s.sessions) {
		if ses.attached != 0 || !s.sessionAlive(ses) {
			continue
		}
		g := ses.group()
		switch ses.options.Number("destroy-unattached") {
		case unattachedStay:
			continue
		case unattachedKeepLast:
			if g == nil || len(g.sessions) <= 1 {
				continue
			}
		case unattachedKeepGroup:
			if g != nil && len(g.sessions) == 1 {
				continue
			}
		}
		s.destroySession(ses)
		ses.destroy(true)
	}
}
