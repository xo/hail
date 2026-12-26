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
	"math"
	"strings"

	"github.com/xo/hail/guests/tmux/internal/cmdlang"
	"github.com/xo/hail/guests/tmux/internal/fnmatch"
	"github.com/xo/hail/guests/tmux/internal/key"
)

// target is what a command works on. A field can be nil when the user named
// less, and index can name a window that does not exist yet.
type target struct {
	flags   cmdlang.FindFlags
	session *session
	link    *link
	window  *window
	pane    *pane
	// index is the number of a window, or -1.
	index int
}

var (
	windowNames = map[string]string{
		"{start}": "^", "{last}": "!", "{end}": "$", "{next}": "+", "{previous}": "-", "{current}": "@",
	}
	paneNames = map[string]string{
		"{last}": "!", "{next}": "+", "{previous}": "-", "{top}": "top", "{bottom}": "bottom",
		"{left}": "left", "{right}": "right", "{top-left}": "top-left", "{top-right}": "top-right",
		"{bottom-left}": "bottom-left", "{bottom-right}": "bottom-right",
	}
)

func noTarget(flags cmdlang.FindFlags) target { return target{flags: flags, index: -1} }

// copyOf returns o with the flags of t.
func (t target) copyOf(o target) target {
	o.flags = t.flags
	return o
}

// valid reports whether all parts of the target exist and belong together.
func (t *target) valid() bool {
	if t.session == nil || t.link == nil || t.window == nil || t.pane == nil || !t.session.srv.sessionAlive(t.session) {
		return false
	}
	i, ok := t.session.links.search(t.link.index)
	return ok && t.session.links[i] == t.link && t.link.window == t.window && t.window.hasPane(t.pane)
}

func (t *target) empty() bool {
	return t.session == nil && t.link == nil && t.window == nil && t.pane == nil
}

// targetOfSession returns the current window and pane of a session.
func targetOfSession(ses *session, flags cmdlang.FindFlags) target {
	return targetOfLink(ses.current, flags)
}

func targetOfLink(l *link, flags cmdlang.FindFlags) target {
	return target{flags: flags, session: l.session, link: l, window: l.window, pane: l.window.active, index: -1}
}

func targetOfLinkPane(l *link, p *pane, flags cmdlang.FindFlags) target {
	return target{flags: flags, session: l.session, link: l, window: l.window, pane: p, index: l.index}
}

// targetOfWindow returns the best session with a window. The target is empty
// when there is none.
func targetOfWindow(w *window, flags cmdlang.FindFlags) target {
	t := target{flags: flags, window: w, index: -1}
	if !t.bestSessionWithWindow(w.srv) {
		return noTarget(flags)
	}
	t.pane = w.active
	return t
}

func targetOfSessionWindow(ses *session, w *window, flags cmdlang.FindFlags) target {
	t := target{flags: flags, session: ses, window: w, index: -1}
	if !t.bestLinkWithWindow() {
		return noTarget(flags)
	}
	t.pane = w.active
	return t
}

func targetOfPane(p *pane, flags cmdlang.FindFlags) target {
	t := targetOfWindow(p.window, flags)
	if t.window != nil {
		t.pane = p
	}
	return t
}

// anyTarget returns the best session of all. The target is empty when there is
// no session.
func (s *server) anyTarget(flags cmdlang.FindFlags) target {
	ses := s.bestSession(s.sessions, flags)
	if ses == nil {
		return noTarget(flags)
	}
	t := targetOfSession(ses, flags)
	t.index = t.link.index
	return t
}

// targetOfMouse returns the pane under the mouse, or an empty target.
func (s *server) targetOfMouse(m *key.MouseEvent, flags cmdlang.FindFlags) target {
	t := noTarget(flags)
	if !m.Valid {
		return t
	}
	ses, l, p := s.mousePane(m)
	if p == nil {
		return t
	}
	t.session, t.link, t.window, t.pane = ses, l, l.window, p
	return t
}

// targetOfClient returns what a client looks at. For a client that is not
// attached, it is the session with the pane that the client runs in, or else the
// best session. The client can be nil.
func (s *server) targetOfClient(c *client, flags cmdlang.FindFlags) target {
	if c == nil {
		return s.anyTarget(flags)
	}
	if c.session != nil {
		return targetOfSession(c.session, flags)
	}
	if p := s.paneAround(c); p != nil {
		t := target{flags: flags, window: p.window, index: -1}
		if t.bestSessionWithWindow(s) {
			t.link = t.session.current
			t.window = t.link.window
			t.pane = t.window.active
			return t
		}
	}
	return s.anyTarget(flags)
}

// paneAround returns the pane that a client runs in, or nil.
func (s *server) paneAround(c *client) *pane {
	if c == nil {
		return nil
	}
	for _, p := range s.panes {
		if p.terminal != nil && p.ttyName == c.ttyName {
			return p
		}
	}
	if e, ok := c.environ.Find("TMUX_PANE"); ok {
		return s.paneByID(e.Value)
	}
	return nil
}

// bestClient returns the client that somebody used last, of those that look at
// ses. When none does, it takes any client with a session.
func (s *server) bestClient(ses *session) *client {
	var best *client
	for _, c := range s.clients {
		if c.session == nil || ses.attached != 0 && c.session != ses {
			continue
		}
		if best == nil || c.activity.After(best.activity) {
			best = c
		}
	}
	return best
}

// bestSession returns the session that somebody used last, or nil. The flag
// FindPreferUnattached puts those without a client first.
func (s *server) bestSession(list []*session, flags cmdlang.FindFlags) *session {
	var best *session
	for _, ses := range list {
		switch {
		case !s.sessionAlive(ses) || ses.current == nil || ses.current.window == nil || ses.current.window.active == nil:
			continue
		case best == nil:
		case flags&cmdlang.FindPreferUnattached != 0 && (best.attached != 0) != (ses.attached != 0):
			if ses.attached != 0 {
				continue
			}
		case !ses.activity.After(best.activity):
			continue
		}
		best = ses
	}
	return best
}

// bestSessionWithWindow finds the session and the link for the window of t.
func (t *target) bestSessionWithWindow(s *server) bool {
	var list []*session
	for _, ses := range s.sessions {
		if ses.has(t.window) {
			list = append(list, ses)
		}
	}
	if t.session = s.bestSession(list, t.flags); t.session == nil {
		return false
	}
	return t.bestLinkWithWindow()
}

// bestLinkWithWindow finds the link in the session of t: the current one, or the
// first.
func (t *target) bestLinkWithWindow() bool {
	l := t.session.current
	if l == nil || l.window != t.window {
		l = t.session.links.findWindow(t.window)
	}
	if l == nil {
		return false
	}
	t.link, t.index = l, l.index
	return true
}

func (t *target) setLink(l *link) bool {
	if t.link = l; l == nil {
		return false
	}
	t.index, t.window = l.index, l.window
	return true
}

// findSession finds a session by its ID, its name, a client, the start of its
// name or a pattern.
func (t *target) findSession(s *server, name string) bool {
	if strings.HasPrefix(name, "$") {
		t.session = s.sessionByID(name)
		return t.session != nil
	}
	if t.session = s.findSession(name); t.session != nil {
		return true
	}
	if c := s.findClient(name); c != nil {
		t.session = c.session
		return true
	}
	if t.flags&cmdlang.FindExactSession != 0 {
		return false
	}
	for _, match := range []func(string) bool{
		func(o string) bool { return strings.HasPrefix(o, name) },
		func(o string) bool { return fnmatch.Match(name, o, false) },
	} {
		for _, ses := range s.sessions {
			if !match(ses.name) {
				continue
			}
			if t.session != nil {
				t.session = nil
				return false
			}
			t.session = ses
		}
		if t.session != nil {
			return true
		}
	}
	return false
}

// findWindow finds a window by its ID, in the current session, or as a session
// unless only is set.
func (t *target) findWindow(s *server, current target, name string, only bool) bool {
	if len(name) > 1 && name[0] == '@' {
		t.window = s.windowByID(name)
		return t.window != nil && t.bestSessionWithWindow(s)
	}
	t.session = current.session
	if t.findWindowInSession(s, name) {
		return true
	}
	if only || !t.findSession(s, name) {
		return false
	}
	t.link = t.session.current
	t.window = t.link.window
	if t.flags&cmdlang.FindWindowIndex == 0 {
		t.index = t.link.index
	}
	return true
}

// offset reads the number of +N or -N, which is 1 when it is missing.
func offset(text string) (int, bool) {
	if len(text) == 1 {
		return 1, true
	}
	n, ok := parseNumber(text[1:])
	return int(n), ok && n >= 1 && n <= math.MaxInt32
}

func (t *target) findWindowInSession(s *server, name string) bool {
	exact := t.flags&cmdlang.FindExactWindow != 0
	ses := t.session
	// When only a number is found, the window is the current one.
	t.link = ses.current
	t.window = t.link.window
	if !exact && name == "@" {
		t.index = t.link.index
		return true
	}
	if strings.HasPrefix(name, "@") {
		t.window = s.windowByID(name)
		return t.window != nil && ses.has(t.window) && t.bestLinkWithWindow()
	}
	relative := name != "" && (name[0] == '+' || name[0] == '-')
	if !exact {
		if relative {
			n, ok := offset(name)
			if !ok {
				return false
			}
			if name[0] == '-' {
				n = -n
			}
			if t.flags&cmdlang.FindWindowIndex == 0 {
				return t.setLink(ses.links.step(ses.current, n))
			}
			index := ses.current.index + n
			if index < 0 || index > maxIndex {
				return false
			}
			t.index = index
			return true
		}
		switch name {
		case "!":
			if len(ses.last) == 0 {
				return false
			}
			return t.setLink(ses.last[0])
		case "^":
			return t.setLink(ses.links[0])
		case "$":
			return t.setLink(ses.links[len(ses.links)-1])
		}
	}
	if !relative {
		if n, ok := parseNumber(name); ok && n <= maxIndex {
			if l := ses.links.find(int(n)); l != nil {
				return t.setLink(l)
			}
			t.link = nil
			if t.flags&cmdlang.FindWindowIndex != 0 {
				t.index = int(n)
				return true
			}
		}
	}
	return t.findWindowByName(name, exact)
}

func (t *target) findWindowByName(name string, exact bool) bool {
	ses := t.session
	t.link = nil
	for i, match := range []func(string) bool{
		func(o string) bool { return o == name },
		func(o string) bool { return strings.HasPrefix(o, name) },
		func(o string) bool { return fnmatch.Match(name, o, false) },
	} {
		if i > 0 && exact {
			return false
		}
		var found links
		for _, l := range ses.links {
			if match(l.window.name) {
				found = append(found, l)
			}
		}
		switch {
		case len(found) == 0:
			continue
		case len(found) > 1:
			if t.flags&cmdlang.FindBestWindow == 0 {
				t.link = found[0]
				return false
			}
			// The current window, then the one that was last used, then the
			// first.
			for _, l := range append(links{ses.current}, ses.last...) {
				if match(l.window.name) {
					return t.setLink(l)
				}
			}
		}
		return t.setLink(found[0])
	}
	return false
}

// findPane finds a pane by its ID, in the current window, or as a window unless
// only is set.
func (t *target) findPane(s *server, current target, name string, only bool) bool {
	if strings.HasPrefix(name, "%") {
		if t.pane = s.paneByID(name); t.pane == nil {
			return false
		}
		t.window = t.pane.window
		return t.bestSessionWithWindow(s)
	}
	t.session, t.link, t.index, t.window = current.session, current.link, current.index, current.window
	if t.findPaneInWindow(s, name) {
		return true
	}
	if only || !t.findWindow(s, current, name, false) {
		return false
	}
	t.pane = t.window.active
	return true
}

func (t *target) findPaneInSession(s *server, name string) bool {
	if strings.HasPrefix(name, "%") {
		if t.pane = s.paneByID(name); t.pane == nil {
			return false
		}
		t.window = t.pane.window
		return t.bestLinkWithWindow()
	}
	t.setLink(t.session.current)
	return t.findPaneInWindow(s, name)
}

func (t *target) findPaneInWindow(s *server, name string) bool {
	w := t.window
	switch name {
	case "!":
		t.pane = nil
		if len(w.last) > 0 {
			t.pane = w.last[0]
		}
		return t.pane != nil
	case "{up-of}":
		t.pane = w.active.neighbor(directionUp)
		return t.pane != nil
	case "{down-of}":
		t.pane = w.active.neighbor(directionDown)
		return t.pane != nil
	case "{left-of}":
		t.pane = w.active.neighbor(directionLeft)
		return t.pane != nil
	case "{right-of}":
		t.pane = w.active.neighbor(directionRight)
		return t.pane != nil
	}
	switch name[0] {
	case '%':
		t.pane = s.paneByID(name)
		return t.pane != nil && t.pane.window == w
	case '+', '-':
		n, ok := offset(name)
		if !ok {
			return false
		}
		if name[0] == '-' {
			n = -n
		}
		t.pane = w.stepPane(w.active, n)
		return true
	}
	if n, ok := parseNumber(name); ok && n <= math.MaxInt32 {
		if t.pane = w.paneByIndex(int(n)); t.pane != nil {
			return true
		}
	}
	t.pane = w.paneAtName(name)
	return t.pane != nil
}

// cutPrefix removes the first of the prefixes that text starts with.
func cutPrefix(text string, prefixes ...string) (string, bool) {
	for _, p := range prefixes {
		if rest, ok := strings.CutPrefix(text, p); ok {
			return rest, true
		}
	}
	return text, false
}

// findTarget finds what the argument of a flag such as -t names. An empty text
// is the current target. When ok is false, the item has the error. With
// CanFail it always succeeds, and the target can be incomplete.
func (it *item) findTarget(text string, kind cmdlang.FindType, flags cmdlang.FindFlags) (t target, ok bool) {
	if flags&cmdlang.FindCanFail != 0 {
		flags |= cmdlang.FindQuiet
	}
	t = noTarget(flags)
	message := it.resolve(&t, text, kind)
	if message == "" {
		return t, true
	}
	if flags&cmdlang.FindQuiet == 0 || message == "no current client" {
		it.errorf("%s", message)
	}
	return t, flags&cmdlang.FindCanFail != 0
}

// resolve does the work of findTarget and returns the text of an error.
func (it *item) resolve(t *target, text string, kind cmdlang.FindType) string {
	s := it.srv
	flags := t.flags
	var current target
	if s.checkMarked() && flags&cmdlang.FindDefaultMarked != 0 {
		current = s.marked
	} else if it.state.current.valid() {
		current = it.state.current
	} else if current = s.targetOfClient(it.client, flags); !current.valid() {
		return "no current target"
	}
	switch text {
	case "":
		*t = t.copyOf(current)
		if flags&cmdlang.FindWindowIndex != 0 {
			t.index = -1
		}
		return ""
	case "@", "{active}", "{current}":
		if it.client == nil || it.client.session == nil {
			return "no current client"
		}
		*t = targetOfSession(it.client.session, flags)
		return ""
	case "=", "{mouse}":
		return it.resolveMouse(t, kind)
	case "~", "{marked}":
		if !s.checkMarked() {
			return "no marked target"
		}
		*t = t.copyOf(s.marked)
		return ""
	}

	first, rest, colon := strings.Cut(text, ":")
	if !colon {
		rest = first
	}
	middle, pane, period := strings.Cut(rest, ".")
	var ses, window string
	windowOnly := colon
	switch {
	case colon:
		ses, window = first, middle
	case period:
		window = middle
	case text[0] == '$':
		ses = text
	case text[0] == '@':
		window = text
	case text[0] == '%':
		pane = text
	case kind == cmdlang.FindSession:
		ses = text
	case kind == cmdlang.FindWindow:
		window = text
	default:
		pane = text
	}

	var cut bool
	if ses, cut = cutPrefix(ses, "=", "{exact}"); cut {
		t.flags |= cmdlang.FindExactSession
	}
	if window, cut = cutPrefix(window, "{best}"); cut {
		t.flags |= cmdlang.FindBestWindow
		windowOnly = true
	}
	if window, cut = cutPrefix(window, "=", "{exact}"); cut {
		t.flags |= cmdlang.FindExactWindow
	}
	if name, ok := windowNames[window]; ok {
		window = name
	}
	if name, ok := paneNames[pane]; ok {
		pane = name
	}
	if pane != "" && flags&cmdlang.FindWindowIndex != 0 {
		return "can't specify pane here"
	}

	noWindow, noPane := "can't find window: "+window, "can't find pane: "+pane
	switch {
	case ses != "":
		if !t.findSession(s, ses) {
			return "can't find session: " + ses
		}
		if window == "" && pane == "" {
			*t = targetOfSession(t.session, t.flags)
			return ""
		}
		if window == "" {
			if !t.findPaneInSession(s, pane) {
				return noPane
			}
			return ""
		}
		if !t.findWindowInSession(s, window) {
			return noWindow
		}
	case window != "":
		if !t.findWindow(s, current, window, windowOnly) {
			return noWindow
		}
	case pane != "":
		if !t.findPane(s, current, pane, period) {
			return noPane
		}
		return ""
	default:
		*t = t.copyOf(current)
		if flags&cmdlang.FindWindowIndex != 0 {
			t.index = -1
		}
		return ""
	}
	if pane != "" {
		if !t.findPaneInWindow(s, pane) {
			return noPane
		}
	} else if t.link != nil { // nil when only the number is known
		t.pane = t.link.window.active
	}
	return ""
}

func (it *item) resolveMouse(t *target, kind cmdlang.FindType) string {
	m := &it.state.event.mouse
	if kind == cmdlang.FindPane {
		if t.session, t.link, t.pane = it.srv.mousePane(m); t.pane != nil {
			t.window = t.link.window
			return ""
		}
	}
	t.session, t.link = it.srv.mouseWindow(m)
	if t.link == nil && t.session != nil {
		t.link = t.session.current
	}
	if t.link != nil {
		t.window = t.link.window
		t.pane = t.window.active
	}
	if t.pane == nil {
		return "no mouse target"
	}
	return ""
}

// currentClient returns the client that a command works on when the user names
// none.
func (it *item) currentClient(quiet bool) *client {
	s := it.srv
	c := it.client
	if c != nil && c.session != nil {
		return c
	}
	var found *client
	if p := s.paneAround(c); p != nil {
		t := target{flags: cmdlang.FindQuiet, window: p.window, index: -1}
		if t.bestSessionWithWindow(s) {
			found = s.bestClient(t.session)
		}
	} else if ses := s.bestSession(s.sessions, cmdlang.FindQuiet); ses != nil {
		found = s.bestClient(ses)
	}
	if found == nil && !quiet {
		it.errorf("no current client")
	}
	return found
}

// findClient returns the client with a session that a name or the path of a
// terminal names, or nil.
func (s *server) findClient(name string) *client {
	name = strings.TrimSuffix(name, ":")
	for _, c := range s.clients {
		if c.session == nil {
			continue
		}
		if name == c.name || c.ttyName != "" && (name == c.ttyName || "/dev/"+name == c.ttyName) {
			return c
		}
	}
	return nil
}

// findTargetClient returns the client that the argument of a flag names.
func (it *item) findTargetClient(name string, given, quiet bool) *client {
	if !given {
		return it.currentClient(quiet)
	}
	c := it.srv.findClient(name)
	if c == nil && !quiet {
		it.errorf("can't find client: %s", strings.TrimSuffix(name, ":"))
	}
	return c
}
