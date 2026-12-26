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
	"time"
)

// alertKind is what a window tells the user of.
type alertKind struct {
	name string
	win  windowFlags
	link linkFlags
	// again is set when an alert comes again while the last one shows.
	again bool
}

func alertKinds() [3]alertKind {
	return [3]alertKind{
		{"bell", windowBell, linkBell, true},
		{"activity", windowActivity, linkActivity, false},
		{"silence", windowSilence, linkSilence, false},
	}
}

// resetAlerts starts the time of silence again.
func (w *window) resetAlerts() {
	w.flags &^= windowSilence
	w.alertsTimer.stop()
	if n := w.options.Number("monitor-silence"); n != 0 {
		w.alertsTimer = w.srv.after(time.Duration(n)*time.Second, func() { w.queueAlerts(windowSilence) })
	}
}

// queueAlerts remembers that something happened. The check comes after the
// other work of the server.
func (w *window) queueAlerts(flags windowFlags) {
	s := w.srv
	w.resetAlerts()
	w.flags |= flags
	enabled := false
	for _, k := range alertKinds() {
		if flags&k.win != 0 && w.options.Number("monitor-"+k.name) != 0 {
			enabled = true
		}
	}
	if !enabled {
		return
	}
	if !w.alertsQueued {
		w.alertsQueued = true
		s.alerts = append(s.alerts, w)
	}
	if !s.alertsPending {
		s.alertsPending = true
		s.after(0, s.checkAlerts)
	}
}

func (s *server) checkAlerts() {
	for len(s.alerts) > 0 {
		w := s.alerts[0]
		w.checkAlerts()
		w.alertsQueued = false
		w.flags &^= windowAlertFlags
		s.alerts = slices.Delete(s.alerts, 0, 1)
	}
	s.alertsPending = false
}

func (w *window) checkAlerts() {
	for _, k := range alertKinds() {
		if w.flags&k.win != 0 && w.options.Number("monitor-"+k.name) != 0 {
			w.alert(k)
		}
	}
}

// alert tells the sessions with the window of an alert.
func (w *window) alert(k alertKind) {
	for _, l := range w.links {
		l.session.alerted = false
	}
	for _, l := range slices.Clone(w.links) {
		if !k.again && l.flags&k.link != 0 {
			continue
		}
		ses := l.session
		if ses.current != l || ses.attached == 0 {
			l.flags |= k.link
			w.srv.redrawStatusOfSession(ses)
		}
		if !l.alertApplies(k.name + "-action") {
			continue
		}
		w.srv.fireLink("alert-"+k.name, l)
		if !ses.alerted {
			ses.alerted = true
			l.showAlert(k.name)
		}
	}
}

// The values of the options bell-action, activity-action and silence-action.
const (
	alertNone = iota
	alertAny
	alertCurrent
	alertOther
)

func (l *link) alertApplies(option string) bool {
	switch l.session.options.Number(option) {
	case alertAny:
		return true
	case alertCurrent:
		return l == l.session.current
	case alertOther:
		return l != l.session.current
	}
	return false
}

// The values of the options visual-bell, visual-activity and visual-silence.
const (
	visualOff = iota
	visualOn
	visualBoth
)

// showAlert rings the bell of each client of the session, or shows a message,
// or both.
func (l *link) showAlert(name string) {
	ses := l.session
	visual := ses.options.Number("visual-" + name)
	title := string(name[0]-'a'+'A') + name[1:]
	for _, c := range ses.srv.clients {
		if c.session != ses || c.flags&clientControl != 0 {
			continue
		}
		if visual != visualOn {
			c.tty.bell()
		}
		if visual == visualOff {
			continue
		}
		if ses.current == l {
			c.showMessage(message{delay: -1, ignoreStyles: true}, "%s in current window", title)
		} else {
			c.showMessage(message{delay: -1, ignoreStyles: true}, "%s in window %d", title, l.index)
		}
	}
}
