/*
 * Copyright (c) 2017 Nicholas Marriott <nicholas.marriott@gmail.com>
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

	"github.com/xo/hail/guests/tmux/internal/cmdlang"
	"github.com/xo/hail/guests/tmux/internal/feature"
	"github.com/xo/hail/guests/tmux/internal/key"
	"github.com/xo/hail/guests/tmux/internal/proto"
	"github.com/xo/hail/guests/tmux/internal/screen"
)

const (
	clientModeName       = "client-mode"
	clientDefaultCommand = "detach-client -t '%%'"
	clientDefaultFormat  = "#[fg=themelightgrey]#{t/p:client_activity}: session #[default]#{session_name}"
)

// clientMode shows the clients that look at a session.
type clientMode struct {
	modeBase
	srv  *server
	tree *tree[*client]

	format, keyFormat, command string
	hideThis, showInfo         bool
}

func (it *item) cmdChooseClient(args *cmdlang.Args) result {
	if _, ok := it.sortFlags(args); ok && it.srv.attachedClients() == 0 {
		return resultNormal
	}
	return it.openListMode(it.target.pane, &clientMode{modeBase: modeBase{name: clientModeName}}, args)
}

func clientMenu() []menuItem {
	return []menuItem{
		{name: "Detach", key: 'd'},
		{name: "Detach Tagged", key: 'D'},
		{},
		{name: "Tag", key: 't'},
		{name: "Tag All", key: key.C0DC4}, // it does nothing, as in treeMenu
		{name: "Tag None", key: 'T'},
		{},
		{name: "Cancel", key: 'q'},
	}
}

func clientHelp() []treeHelp {
	return []treeHelp{
		{"i", "Toggle info view"},
		{"Enter", "Choose selected %1"},
		{"d", "Detach selected %1"},
		{"D", "Detach tagged %1s"},
		{"x", "Detach selected %1"},
		{"X", "Detach tagged %1s"},
		{"z", "Suspend selected %1"},
		{"Z", "Suspend tagged %1s"},
		{"f", "Enter a filter"},
	}
}

func (m *clientMode) start(_ *item, _ *target, args *cmdlang.Args) *screen.Screen {
	m.srv = m.pane.srv()
	m.hideThis, m.showInfo = args.Has('h'), args.Has('i')
	m.format = flagOr(args, 'F', clientDefaultFormat)
	m.keyFormat = flagOr(args, 'K', treeKeyFormat)
	m.command = argumentOr(args, clientDefaultCommand)
	m.tree = newTree(m.pane, treeConfig[*client]{
		args: args, build: m.build, draw: m.drawPreview, choose: m.choose, key: m.lineKey,
		orders: []sortOrder{sortName, sortSize, sortCreation, sortActivity}, menu: clientMenu(), help: clientHelp(), noun: "client",
	})
	m.tree.viewName = viewOf(m.showInfo)
	m.tree.start()
	return m.tree.screen
}

func (m *clientMode) free()                    { m.tree.free() }
func (m *clientMode) resize(width, height int) { m.tree.resize(width, height) }
func (m *clientMode) update()                  { m.tree.refresh() }

func (m *clientMode) newFormats(c *client) *formats {
	ft := m.srv.newFormats(nil, nil, 0)
	ft.defaults(c, nil, nil, nil)
	return ft
}

func (m *clientMode) build() any {
	for _, c := range m.srv.sortedClients(m.tree.sort) {
		if c.session == nil || c.flags&clientUnattached != 0 {
			continue
		}
		if ft := m.newFormats(c); m.tree.keeps(ft) {
			m.tree.add(nil, c, c, c.name, true).setText(ft.expand(m.format))
		}
	}
	return nil
}

func (m *clientMode) lineKey(c *client, line int) key.Code {
	return m.tree.formatKey(m.newFormats(c), m.keyFormat, line)
}

func (m *clientMode) drawPreview(w *screen.Writer, c *client, width, height int) {
	if c.session == nil || c.flags&clientUnattached != 0 {
		return
	}
	if m.showInfo {
		m.drawInfo(w, c, width, height)
		return
	}
	win := c.session.current.window
	p := win.active
	if m.hideThis && p == m.pane {
		p = nil
		if len(win.last) > 0 {
			p = win.last[0]
		}
	}
	x, y := w.Screen().X, w.Screen().Y
	lines := c.statusLines()
	if lines >= height {
		lines = 0
	}
	// The preview has the place of the status line, a line, and the pane. With
	// the status line at the top, the line is always in the third row.
	paneRow, lineRow, statusRow := 0, height-1-lines, height-lines
	if c.statusAt() == 0 && lines != 0 {
		paneRow, lineRow, statusRow = lines, 2, 0
	}
	if rows := height - 2 - lines; p != nil && rows > 0 {
		w.MoveCursor(x, y+paneRow, false)
		w.Preview(p.base, width, rows)
	}
	border := win.options.StyleCell("tree-mode-border-style", m.srv.expandSimple)
	w.MoveCursor(x, y+lineRow, false)
	w.HLine(width, false, false, screen.BoxDefault, &border)
	if scr := c.status.own; scr != nil && lines > 0 {
		w.MoveCursor(x, y+statusRow, false)
		w.Copy(scr, 0, 0, width, lines)
	}
}

// clientFeatures returns formats that show the features of a terminal, four on
// a line. Those that the terminal has are green.
func clientFeatures() []string {
	names := []string{
		"256", "RGB", "bpaste", "ccolour", "clipboard", "cstyle", "ecmasgr", "extkeys", "focus", "hyperlinks", "ignorefkeys",
		"imagescroll", "kittygraphics", "margins", "mouse", "osc7", "overline", "programstatus", "progressbar", "rectfill",
		"sixel", "strikethrough", "sync", "title", "usstyle", "utf8",
	}
	var lines []string
	for i := 0; i < len(names); i += 4 {
		var parts []string
		for _, name := range names[i:min(i+4, len(names))] {
			parts = append(parts, "#{?#{I/f:"+name+"},#[fg=themegreen],#[fg=themelightgrey]}#{p/15:#{l:"+name+"}}#[default]")
		}
		label := ""
		if i == 0 {
			label = "Features"
		}
		lines = append(lines, treeInfo(label, strings.Join(parts, " ")))
	}
	return lines
}

// clientInfo returns the formats of the preview with information. An option is
// red when it is on and the terminal cannot do what it asks for.
func clientInfo() []string {
	const off = "#[fg=themelightgrey]off"
	clipboard := func(name string) string {
		return treeInfo(name, "#{?#{!=:#{"+name+"},off},#{?#{I/c:Ms},,#[fg=themered]}#{"+name+"},"+off+"} "+
			"#{?#{I/c:Ms},,#[align=right]unavailable: [Ms] #{?clipboard_invalid,invalid,missing}}")
	}
	lines := []string{
		treeInfo("Client Name", "#{client_name} #[fg=themelightgrey](PID #{client_pid})#[default]"),
		treeInfo("Session", "#{session_name}"),
		treeInfo("Attach Time", infoTime("client_created")),
		treeInfo("Activity Time", infoTime("client_activity")),
		treeInfo("Terminal Type", "#{?client_termtype,#{client_termtype},Unknown}"),
		treeInfo("TERM", "#{client_termname}"),
		treeInfo("Size", "#{client_width}x#{client_height} "+
			"#[fg=themelightgrey](cell #{client_cell_width}x#{client_cell_height})#[default]"),
		treeInfo("Bytes Written", "#{client_written} #[fg=themelightgrey](#{client_discarded} discarded)#[default]"),
	}
	lines = append(lines, clientFeatures()...)
	return append(lines,
		"#[#{E:tree-mode-border-style},acs]qqqqqqqqqqqqqqn#{R:q,#{window_width}}#[default]",
		treeInfo("prefix", "#{prefix}"),
		treeInfo("mouse", "#{?mouse,#{?#{I/c:kmous},,#[fg=themered]}on,"+off+"} "+
			"#{?#{I/c:kmous},,#[align=right]unavailable: [kmous] missing}"),
		clipboard("set-clipboard"),
		clipboard("get-clipboard"),
		treeInfo("focus-events", "#{?focus-events,#{?#{I/f:focus},,#[fg=themered]}on,"+off+"} "+
			"#{?#{I/f:focus},,#[align=right]unavailable: [Enfcs] or [Dcfcs] missing}"),
		treeInfo("extended-keys", "#{?#{!=:#{extended-keys},off},#{?#{I/f:extkeys},,#[fg=themered]}#{extended-keys},"+off+"} "+
			"#{?#{I/f:extkeys},,#[align=right]unavailable: [Eneks] or [Dseks] missing}"),
		treeInfo("set-titles", "#{?set-titles,on,"+off+"}"),
		treeInfo("escape-time", "#{escape-time} ms"),
	)
}

// hasBadClipboard reports whether the capability Ms of the terminal is not
// valid.
func (t *clientTTY) hasBadClipboard() bool {
	return t.isOpen() && t.tty.Term().Flags()&feature.InvalidMs != 0
}

func (m *clientMode) drawInfo(w *screen.Writer, c *client, width, height int) {
	ft := m.newFormats(c)
	ft.add("clipboard_invalid", flagText(c.tty.hasBadClipboard()))
	x, y := w.Screen().X, w.Screen().Y
	end := y + height
	y = drawInfoLines(w, ft, clientInfo(), x, y, width, end)
	if width > treeInfoColumn && y < end {
		border := c.session.current.window.options.StyleCell("tree-mode-border-style", m.srv.expandSimple)
		w.MoveCursor(x+treeInfoColumn, y, false)
		w.VLine(end-y, false, false, &border)
	}
}

func (m *clientMode) choose(c *client, k key.Code) {
	if m.isFirstMode() {
		m.key(c, nil, nil, k, nil)
	}
}

func (m *clientMode) key(c *client, _ *session, _ *link, k key.Code, ev *key.MouseEvent) {
	left := m.tree.handleKey(c, k, ev)
	if m.tree.dead {
		return
	}
	ended := left.ended
	switch k := left.code; k {
	case 'd', 'x', 'z':
		if o := m.tree.selected(); o != nil {
			m.end(o, k)
		}
		m.tree.rebuild()
	case 'D', 'X', 'Z':
		m.tree.eachTagged(false, func(o *client) { m.end(o, k) })
		m.tree.rebuild()
	case 'i':
		m.showInfo = !m.showInfo
		m.tree.viewName = viewOf(m.showInfo)
		m.tree.rebuild()
	case '\r':
		if o := m.tree.selected(); o != nil {
			m.srv.runTemplate(c, nil, m.command, o.ttyName, nil)
		}
		ended = true
	}
	if ended || m.srv.attachedClients() == 0 {
		m.pane.resetMode()
		return
	}
	m.tree.show()
}

// end detaches a client, with the end of its parent for x, or suspends it.
func (m *clientMode) end(c *client, k key.Code) {
	if m.tree.isSelected(c) {
		m.tree.down(false)
	}
	switch k {
	case 'd', 'D':
		c.detach(proto.TypeDetach)
	case 'x', 'X':
		c.detach(proto.TypeDetachKill)
	case 'z', 'Z':
		c.suspend()
	}
}
