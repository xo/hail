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
	"os"
	"os/user"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/guests/tmux/internal/char"
	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/format"
)

// formatVariable is a variable of tmux itself. Its function returns the zero
// Value when the formats have no such object.
type formatVariable struct {
	name  string
	value func(src *formatSource) format.Value
}

// Variable returns the value of a variable. It returns false for a name that is
// not in the table.
func (src *formatSource) Variable(name string) (format.Value, bool) {
	table := src.srv.variables
	i, ok := slices.BinarySearchFunc(table, name, func(v formatVariable, name string) int { return strings.Compare(v.name, name) })
	if !ok {
		return format.Value{}, false
	}
	return table[i].value(src), true
}

// The functions from here on turn a function about one object into one about the
// source.

func ofSession(fn func(*session) format.Value) func(*formatSource) format.Value {
	return func(src *formatSource) (v format.Value) {
		if src.session != nil {
			v = fn(src.session)
		}
		return v
	}
}

func ofGroup(fn func(*sessionGroup) format.Value) func(*formatSource) format.Value {
	return ofSession(func(ses *session) (v format.Value) {
		if g := ses.group(); g != nil {
			v = fn(g)
		}
		return v
	})
}

func ofLink(fn func(*link) format.Value) func(*formatSource) format.Value {
	return func(src *formatSource) (v format.Value) {
		if src.link != nil {
			v = fn(src.link)
		}
		return v
	}
}

func ofWindow(fn func(*window) format.Value) func(*formatSource) format.Value {
	return func(src *formatSource) (v format.Value) {
		if src.window != nil {
			v = fn(src.window)
		}
		return v
	}
}

func ofClient(fn func(*client) format.Value) func(*formatSource) format.Value {
	return func(src *formatSource) (v format.Value) {
		if src.client != nil {
			v = fn(src.client)
		}
		return v
	}
}

func ofBuffer(fn func(*pasteBuffer) format.Value) func(*formatSource) format.Value {
	return func(src *formatSource) (v format.Value) {
		if src.buffer != nil {
			v = fn(src.buffer)
		}
		return v
	}
}

func ofServer(fn func(*server) format.Value) func(*formatSource) format.Value {
	return func(src *formatSource) format.Value { return fn(src.srv) }
}

// textOrNone returns no value for an empty text.
func textOrNone(text string) (v format.Value) {
	if text != "" {
		v = format.Text(text)
	}
	return v
}

// timeOrNone returns no value for a time that is not set.
func timeOrNone(t time.Time) (v format.Value) {
	if !t.IsZero() {
		v = format.Time(t)
	}
	return v
}

// timeOrZero returns 0 for a time that is not set, as C has it.
func timeOrZero(t time.Time) format.Value {
	if t.IsZero() {
		t = time.Unix(0, 0)
	}
	return format.Time(t)
}

// names returns the names of a list with a comma between two, or no value.
func names[T any](list []T, name func(T) string) format.Value {
	texts := make([]string, len(list))
	for i, v := range list {
		texts[i] = name(v)
	}
	return textOrNone(strings.Join(texts, ","))
}

func sessionName(ses *session) string { return ses.name }
func clientName(c *client) string     { return c.name }

// clientsWith returns the clients that look at a session for which ok is true.
func (s *server) clientsWith(ok func(*session) bool) []*client {
	return slices.DeleteFunc(slices.Clone(s.clients), func(c *client) bool { return c.session == nil || !ok(c.session) })
}

// activeSessions returns the sessions in which the window is the current one.
func (w *window) activeSessions() []*session {
	var list []*session
	for _, l := range w.links {
		if l.session.current == l {
			list = append(list, l.session)
		}
	}
	return list
}

func (w *window) activeClients() []*client {
	return w.srv.clientsWith(func(ses *session) bool { return ses.current != nil && ses.current.window == w })
}

// linkedSessions counts the sessions with the window. A group counts as one.
func (w *window) linkedSessions() int {
	n := 0
	for _, g := range w.srv.groups {
		if g.sessions[0].links.findWindow(w) != nil {
			n++
		}
	}
	for _, ses := range w.srv.sessions {
		if ses.group() == nil && ses.links.findWindow(w) != nil {
			n++
		}
	}
	return n
}

// maxAlerts is the size of the lists of the alerts and of the last windows.
const maxAlerts = 1023

func cutAlerts(text string) format.Value { return format.Text(text[:min(len(text), maxAlerts)]) }

// alertText returns the letters of the alerts.
func (f linkFlags) alertText() string {
	var b strings.Builder
	for _, a := range [...]struct {
		flag linkFlags
		text string
	}{{linkActivity, "#"}, {linkBell, "!"}, {linkSilence, "~"}} {
		if f&a.flag != 0 {
			b.WriteString(a.text)
		}
	}
	return b.String()
}

// sessionAlert returns each kind of alert once, the first window first.
func sessionAlert(ses *session) format.Value {
	var b strings.Builder
	var seen linkFlags
	for _, l := range ses.links {
		b.WriteString((l.flags &^ seen).alertText())
		seen |= l.flags
	}
	return format.Text(b.String())
}

// sessionAlerts returns the numbers of the windows with an alert.
func sessionAlerts(ses *session) format.Value {
	var list []string
	for _, l := range ses.links {
		if l.hasAlert() {
			list = append(list, strconv.Itoa(l.index)+l.flags.alertText())
		}
	}
	return cutAlerts(strings.Join(list, ","))
}

// sessionStack returns the numbers of the windows, the one used last first.
func sessionStack(ses *session) (v format.Value) {
	if ses.current == nil {
		return v
	}
	list := []string{strconv.Itoa(ses.current.index)}
	for _, l := range ses.last {
		list = append(list, strconv.Itoa(l.index))
	}
	return cutAlerts(strings.Join(list, ","))
}

func sessionHas(flag linkFlags) func(*formatSource) format.Value {
	return ofSession(func(ses *session) format.Value {
		return format.Flag(slices.ContainsFunc(ses.links, func(l *link) bool { return l.flags&flag != 0 }))
	})
}

func linkHas(flag linkFlags) func(*formatSource) format.Value {
	return ofLink(func(l *link) format.Value { return format.Flag(l.flags&flag != 0) })
}

// layoutText returns a layout. The first clients of the control mode know only
// the first version of its text.
func (src *formatSource) layoutText(full bool) (v format.Value) {
	w, c := src.window, src.asked
	if w == nil {
		return v
	}
	old := c != nil && c.flags&clientControl != 0 && c.flags&clientNewLayouts == 0
	root := w.layout.Root()
	if full {
		root = w.layout.FullRoot()
	}
	return format.Text(w.layout.Dump(root, old))
}

// manualSize returns a size that a user gave, when the option window-size asks
// for it.
func (w *window) manualSize(n int) format.Value {
	if w.options.Number("window-size") != windowSizeManual {
		return format.Text("")
	}
	return format.Number(n)
}

func themeText(t colour.Theme) (v format.Value) {
	switch t {
	case colour.ThemeDark:
		v = format.Text("dark")
	case colour.ThemeLight:
		v = format.Text("light")
	}
	return v
}

// clientColours returns how many colors the terminal of a client has.
func clientColours(c *client) (v format.Value) {
	if !c.tty.isStarted() {
		return v
	}
	o := c.tty.colours()
	switch {
	case o.HasRGB:
		return format.Number(1 << 24)
	case o.Has256:
		return format.Number(256)
	case o.Colours < 8:
		return format.Number(2)
	case o.Colours < 16:
		return format.Number(8)
	}
	return format.Number(16)
}

// startedClient is for what only an open terminal has.
func startedClient(fn func(*clientTTY) int) func(*formatSource) format.Value {
	return ofClient(func(c *client) (v format.Value) {
		if c.tty.isStarted() {
			v = format.Number(fn(c.tty))
		}
		return v
	})
}

// biggerWindow is for a client that shows only a part of the window.
func biggerWindow(fn func(area) int) func(*formatSource) format.Value {
	return ofClient(func(c *client) (v format.Value) {
		if c.hasBiggerWindow() {
			v = format.Number(fn(c.windowOffset()))
		}
		return v
	})
}

// sampleWidth is how much of a buffer its sample shows.
const sampleWidth = 200

// sample returns the start of the buffer on one line.
func (b *pasteBuffer) sample() string {
	text := char.Escape(string(b.data[:min(len(b.data), sampleWidth)]), char.VisOctal|char.VisCStyle|char.VisTab|char.VisNewline)
	if len(b.data) > sampleWidth || len(text) > sampleWidth {
		// As in C, a character at the end can lose a part of its bytes.
		text = text[:min(len(text), sampleWidth)] + "..."
	}
	return text
}

// user returns the name of the user of the server, or nothing.
func (s *server) user() string {
	if s.userName == "" {
		if u, err := user.LookupId(strconv.Itoa(s.uid)); err == nil {
			s.userName = u.Username
		}
	}
	return s.userName
}

func hostName() string {
	name, err := os.Hostname()
	if err != nil {
		return ""
	}
	return name
}

// formatVariables returns the table in the order of the names.
func formatVariables() []formatVariable {
	list := slices.Concat(serverVariables(), sessionVariables(), windowVariables(), clientVariables(), bufferVariables(),
		paneVariables(), mouseVariables())
	slices.SortFunc(list, func(a, b formatVariable) int { return strings.Compare(a.name, b.name) })
	return list
}

func serverVariables() []formatVariable {
	is := func(kind formatKind) func(*formatSource) format.Value {
		return func(src *formatSource) format.Value { return format.Flag(src.about == kind) }
	}
	text := func(text string) func(*formatSource) format.Value {
		return func(*formatSource) format.Value { return format.Text(text) }
	}
	return []formatVariable{
		{"buffer_mode_format", text(bufferDefaultFormat)},
		{"client_mode_format", text(clientDefaultFormat)},
		{"config_files", ofServer(func(s *server) format.Value { return format.Text(strings.Join(s.config.ConfigFiles, ",")) })},
		{"host", func(*formatSource) format.Value { return format.Text(hostName()) }},
		{"host_short", func(*formatSource) format.Value {
			name, _, _ := strings.Cut(hostName(), ".")
			return format.Text(name)
		}},
		{"image_support", text("1")},
		{"next_session_id", ofServer(func(s *server) format.Value {
			return format.Text("$" + strconv.FormatUint(uint64(s.nextSession), 10))
		})},
		{"pane_format", is(aboutPane)},
		{"pid", func(*formatSource) format.Value { return format.Number(os.Getpid()) }},
		{"server_sessions", ofServer(func(s *server) format.Value { return format.Number(len(s.sessions)) })},
		{"session_format", is(aboutSession)},
		{"sixel_support", text("1")},
		{"socket_path", ofServer(func(s *server) format.Value { return format.Text(s.config.SocketPath) })},
		{"start_time", ofServer(func(s *server) format.Value { return format.Time(s.started) })},
		{"tree_mode_format", text(treeDefaultFormat)},
		{"uid", ofServer(func(s *server) format.Value { return format.Number(s.uid) })},
		{"user", ofServer(func(s *server) format.Value { return textOrNone(s.user()) })},
		{"version", text(Version)},
		{"window_format", is(aboutWindow)},
	}
}

func sessionVariables() []formatVariable {
	return []formatVariable{
		{"active_window_index", ofSession(func(ses *session) (v format.Value) {
			if ses.current != nil {
				v = format.Number(ses.current.index)
			}
			return v
		})},
		{"last_window_index", ofSession(func(ses *session) (v format.Value) {
			if n := len(ses.links); n > 0 {
				v = format.Number(ses.links[n-1].index)
			}
			return v
		})},
		{"session_active", func(src *formatSource) (v format.Value) {
			if src.session != nil && src.client != nil {
				v = format.Flag(src.client.session == src.session)
			}
			return v
		}},
		{"session_activity", ofSession(func(ses *session) format.Value { return timeOrZero(ses.activity) })},
		{"session_activity_flag", sessionHas(linkActivity)},
		{"session_alert", ofSession(sessionAlert)},
		{"session_alerts", ofSession(sessionAlerts)},
		{"session_attached", ofSession(func(ses *session) format.Value { return format.Number(ses.attached) })},
		{"session_attached_list", ofSession(func(ses *session) format.Value {
			return names(ses.srv.clientsWith(func(o *session) bool { return o == ses }), clientName)
		})},
		{"session_bell_flag", sessionHas(linkBell)},
		{"session_created", ofSession(func(ses *session) format.Value { return timeOrZero(ses.created) })},
		{"session_group", ofGroup(func(g *sessionGroup) format.Value { return format.Text(g.name) })},
		{"session_group_attached", ofGroup(func(g *sessionGroup) format.Value { return format.Number(g.attachedCount()) })},
		{"session_group_attached_list", ofGroup(func(g *sessionGroup) format.Value {
			return names(g.sessions[0].srv.clientsWith(func(o *session) bool { return slices.Contains(g.sessions, o) }), clientName)
		})},
		{"session_group_list", ofGroup(func(g *sessionGroup) format.Value { return names(g.sessions, sessionName) })},
		{"session_group_many_attached", ofGroup(func(g *sessionGroup) format.Value { return format.Flag(g.attachedCount() > 1) })},
		{"session_group_size", ofGroup(func(g *sessionGroup) format.Value { return format.Number(len(g.sessions)) })},
		{"session_grouped", ofSession(func(ses *session) format.Value { return format.Flag(ses.group() != nil) })},
		{"session_id", ofSession(func(ses *session) format.Value {
			return format.Text("$" + strconv.FormatUint(uint64(ses.id), 10))
		})},
		{"session_last_attached", ofSession(func(ses *session) format.Value { return timeOrZero(ses.lastAttached) })},
		{"session_many_attached", ofSession(func(ses *session) format.Value { return format.Flag(ses.attached > 1) })},
		{"session_marked", ofSession(func(ses *session) format.Value {
			return format.Flag(ses.srv.checkMarked() && ses.srv.marked.session == ses)
		})},
		{"session_name", ofSession(func(ses *session) format.Value { return format.Text(ses.name) })},
		{"session_path", ofSession(func(ses *session) format.Value { return format.Text(ses.cwd) })},
		{"session_silence_flag", sessionHas(linkSilence)},
		{"session_stack", ofSession(sessionStack)},
		{"session_windows", ofSession(func(ses *session) format.Value { return format.Number(len(ses.links)) })},
	}
}

func windowVariables() []formatVariable {
	return []formatVariable{
		{"window_active", ofLink(func(l *link) format.Value { return format.Flag(l == l.session.current) })},
		{"window_active_clients", ofLink(func(l *link) format.Value { return format.Number(len(l.window.activeClients())) })},
		{"window_active_clients_list", ofLink(func(l *link) format.Value { return names(l.window.activeClients(), clientName) })},
		{"window_active_sessions", ofLink(func(l *link) format.Value { return format.Number(len(l.window.activeSessions())) })},
		{"window_active_sessions_list", ofLink(func(l *link) format.Value { return names(l.window.activeSessions(), sessionName) })},
		{"window_activity", ofWindow(func(w *window) format.Value { return timeOrZero(w.activity) })},
		{"window_activity_flag", linkHas(linkActivity)},
		{"window_bell_flag", linkHas(linkBell)},
		{"window_bigger", ofClient(func(c *client) format.Value { return format.Flag(c.hasBiggerWindow()) })},
		{"window_cell_height", ofWindow(func(w *window) format.Value { return format.Number(w.ypixel) })},
		{"window_cell_width", ofWindow(func(w *window) format.Value { return format.Number(w.xpixel) })},
		{"window_end_flag", ofLink(func(l *link) format.Value {
			ls := l.session.links
			return format.Flag(len(ls) > 0 && ls[len(ls)-1] == l)
		})},
		{"window_flags", ofLink(func(l *link) format.Value { return format.Text(l.printableFlags(true)) })},
		{"window_height", ofWindow(func(w *window) format.Value { return format.Number(w.height) })},
		{"window_id", ofWindow(func(w *window) format.Value {
			return format.Text("@" + strconv.FormatUint(uint64(w.id), 10))
		})},
		{"window_index", ofLink(func(l *link) format.Value { return format.Number(l.index) })},
		{"window_last_flag", ofLink(func(l *link) format.Value {
			return format.Flag(len(l.session.last) > 0 && l.session.last[0] == l)
		})},
		{"window_layout", func(src *formatSource) format.Value { return src.layoutText(true) }},
		{"window_linked", ofLink(func(l *link) format.Value { return format.Flag(len(l.window.links) > 1) })},
		{"window_linked_sessions", ofLink(func(l *link) format.Value { return format.Number(l.window.linkedSessions()) })},
		{"window_linked_sessions_list", ofLink(func(l *link) format.Value {
			return names(l.window.links, func(o *link) string { return o.session.name })
		})},
		{"window_manual_height", ofWindow(func(w *window) format.Value { return w.manualSize(w.manualHeight) })},
		{"window_manual_width", ofWindow(func(w *window) format.Value { return w.manualSize(w.manualWidth) })},
		{"window_marked_flag", ofLink(func(l *link) format.Value {
			s := l.session.srv
			return format.Flag(s.checkMarked() && s.marked.link == l)
		})},
		{"window_modal_pane", ofWindow(func(w *window) (v format.Value) {
			if w.modal != nil {
				v = w.modal.idText()
			}
			return v
		})},
		{"window_name", ofWindow(func(w *window) format.Value { return format.Text(w.name) })},
		{"window_offset_x", biggerWindow(func(a area) int { return a.x })},
		{"window_offset_y", biggerWindow(func(a area) int { return a.y })},
		{"window_panes", ofWindow(func(w *window) format.Value { return format.Number(w.countPanes(true)) })},
		{"window_raw_flags", ofLink(func(l *link) format.Value { return format.Text(l.printableFlags(false)) })},
		{"window_silence_flag", linkHas(linkSilence)},
		{"window_stack_index", ofLink(func(l *link) format.Value { return format.Number(slices.Index(l.session.last, l) + 1) })},
		{"window_start_flag", ofLink(func(l *link) format.Value {
			ls := l.session.links
			return format.Flag(len(ls) > 0 && ls[0] == l)
		})},
		{"window_visible_layout", func(src *formatSource) format.Value { return src.layoutText(false) }},
		{"window_width", ofWindow(func(w *window) format.Value { return format.Number(w.width) })},
		{"window_zoomed_flag", ofWindow(func(w *window) format.Value { return format.Flag(w.flags&windowZoomed != 0) })},
	}
}

func clientVariables() []formatVariable {
	has := func(flag clientFlags) func(*formatSource) format.Value {
		return ofClient(func(c *client) format.Value { return format.Flag(c.flags&flag != 0) })
	}
	return []formatVariable{
		{"client_active_theme", ofClient(func(c *client) format.Value { return themeText(c.activeTheme) })},
		{"client_activity", ofClient(func(c *client) format.Value { return timeOrZero(c.activity) })},
		{"client_cell_height", startedClient(func(t *clientTTY) int { _, y := t.pixels(); return y })},
		{"client_cell_width", startedClient(func(t *clientTTY) int { x, _ := t.pixels(); return x })},
		{"client_colours", ofClient(clientColours)},
		{"client_control_mode", has(clientControl)},
		{"client_created", ofClient(func(c *client) format.Value { return timeOrZero(c.created) })},
		{"client_discarded", ofClient(func(c *client) format.Value { return format.Number(c.tty.discarded()) })},
		{"client_flags", ofClient(func(c *client) format.Value { return format.Text(c.flagText()) })},
		{"client_height", startedClient(func(t *clientTTY) int { _, y := t.size(); return y })},
		{"client_key_table", ofClient(func(c *client) format.Value { return format.Text(c.table.name) })},
		{"client_last_session", ofClient(func(c *client) (v format.Value) {
			if c.srv.sessionAlive(c.lastSession) {
				v = format.Text(c.lastSession.name)
			}
			return v
		})},
		{"client_name", ofClient(func(c *client) format.Value { return textOrNone(c.name) })},
		{"client_pending", ofClient(func(c *client) (v format.Value) {
			if c.tty.isOpen() {
				v = format.Number(c.tty.pendingOutput())
			}
			return v
		})},
		{"client_pid", ofClient(func(c *client) format.Value { return format.Number(c.pid) })},
		{"client_prefix", ofClient(func(c *client) format.Value { return format.Flag(!c.inDefaultTable(c.table)) })},
		{"client_readonly", has(clientReadOnly)},
		{"client_session", ofClient(func(c *client) (v format.Value) {
			if c.session != nil {
				v = format.Text(c.session.name)
			}
			return v
		})},
		{"client_termfeatures", ofClient(func(c *client) format.Value { return format.Text(c.features.String()) })},
		{"client_termname", ofClient(func(c *client) format.Value { return textOrNone(c.term) })},
		{"client_termtype", ofClient(func(c *client) format.Value { return format.Text(c.tty.typeName()) })},
		{"client_theme", ofClient(func(c *client) format.Value { return themeText(c.theme) })},
		// A client without a terminal has an empty name of one.
		{"client_tty", ofClient(func(c *client) format.Value { return format.Text(c.ttyName) })},
		{"client_uid", ofClient(func(c *client) (v format.Value) {
			if c.uid != -1 {
				v = format.Number(c.uid)
			}
			return v
		})},
		{"client_user", ofClient(func(c *client) format.Value { return textOrNone(c.user) })},
		{"client_utf8", has(clientUTF8)},
		{"client_width", ofClient(func(c *client) format.Value {
			x, _ := c.tty.size()
			return format.Number(x)
		})},
		{"client_written", ofClient(func(c *client) format.Value { return format.Number(c.tty.written()) })},
	}
}

func bufferVariables() []formatVariable {
	return []formatVariable{
		{"buffer_created", ofBuffer(func(b *pasteBuffer) format.Value { return format.Time(b.created) })},
		{"buffer_full", ofBuffer(func(b *pasteBuffer) format.Value {
			text, _, _ := strings.Cut(string(b.data), "\x00")
			return format.Text(text)
		})},
		{"buffer_name", ofBuffer(func(b *pasteBuffer) format.Value { return format.Text(b.name) })},
		{"buffer_sample", ofBuffer(func(b *pasteBuffer) format.Value { return format.Text(b.sample()) })},
		{"buffer_size", ofBuffer(func(b *pasteBuffer) format.Value { return format.Number(len(b.data)) })},
	}
}
