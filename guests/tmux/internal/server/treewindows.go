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
	"cmp"
	"fmt"
	"slices"
	"strconv"

	"github.com/xo/hail/guests/tmux/internal/cmdlang"
	"github.com/xo/hail/guests/tmux/internal/format"
	"github.com/xo/hail/guests/tmux/internal/formatdraw"
	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/key"
	"github.com/xo/hail/guests/tmux/internal/options"
	"github.com/xo/hail/guests/tmux/internal/screen"
)

const (
	treeModeName       = "tree-mode"
	treeDefaultCommand = "switch-client -Zt '%%'"

	treeDefaultFormat = `#{?pane_format,` +
		`#{?pane_marked,#[fg=thememagenta],}#{?pane_floating_flag,#[underscore],}` +
		`#{pane_current_command}#[fg=themelightgrey]#{pane_flags}` +
		`#{?#{&&:#{pane_title},#{!=:#{pane_title},#{host_short}}},: "#{pane_title}",}` +
		`#{?pane_program_state, [#{q/e:pane_program_name} #{pane_program_state}#{?pane_program_kind, (#{q/e:pane_program_kind}),}],}` +
		`,window_format,` +
		`#{?window_marked_flag,#[fg=thememagenta],}` +
		`#{window_name}#[fg=themelightgrey]#{window_flags}` +
		`#{?#{&&:#{==:#{window_panes},1},#{&&:#{pane_title},#{!=:#{pane_title},#{host_short}}}},: "#{pane_title}",}` +
		`#{?pane_program_state, [#{q/e:pane_program_name} #{pane_program_state}#{?pane_program_kind, (#{q/e:pane_program_kind}),}],}` +
		`,` +
		`#[fg=themelightgrey]#{session_windows} windows` +
		`#{?session_grouped, ` +
		`(group #{session_group}: ` +
		`#{session_group_list}),` +
		`}` +
		`#{?session_attached, (attached),}` +
		`}`
)

// treeKind is the kind of an item of the tree of windows.
type treeKind uint8

const (
	treeNone treeKind = iota
	treeSession
	treeWindow
	treePane
)

// windowItem names a session, a window or a pane. It keeps numbers, because the
// object can end while the tree shows it.
type windowItem struct {
	kind    treeKind
	session uint32
	link    int
	pane    uint32
}

// treeMode shows the sessions with their windows and panes.
type treeMode struct {
	modeBase
	srv  *server
	tree *tree[windowItem]
	// from is the target of the command that opened the mode.
	from target
	// first is the kind of the item to select at the start.
	first treeKind

	format, keyFormat, command string
	squashGroups, hideThis     bool
	showInfo, accept           bool

	strip treeStrip
}

// treeStrip is the row of previews of the windows of a session, or of the panes
// of a window.
type treeStrip struct {
	// offset is how far the user moved the row.
	offset int
	// left and right are the columns of the arrows, or -1 for none.
	left, right int
	// start and end are the numbers of the previews that show, and each is the
	// width of one.
	start, end, each int
}

func newTreeMode() mode { return &treeMode{modeBase: modeBase{name: treeModeName}} }

func (it *item) cmdChooseTree(args *cmdlang.Args) result { return it.openTree(it.target.pane, args) }

// openTree opens the tree of windows in a pane, with the flags of choose-tree.
func (it *item) openTree(p *pane, args *cmdlang.Args) result {
	return it.openListMode(p, newTreeMode(), args)
}

func (it *item) openListMode(p *pane, m mode, args *cmdlang.Args) result {
	if _, ok := it.sortFlags(args); !ok {
		return resultError
	}
	p.setMode(m, nil, it, &it.target, args)
	return resultNormal
}

// treeOrders are the orders of the tree of windows.
func treeOrders() []sortOrder { return []sortOrder{sortIndex, sortName, sortActivity, sortZ} }

func treeMenu() []menuItem {
	// The key of Tag All is a byte and not C-t, so it does nothing. C tmux has
	// the same fault.
	return []menuItem{
		{name: "Select", key: '\r'},
		{name: "Expand", key: key.Right},
		{name: "Mark", key: 'm'},
		{},
		{name: "Tag", key: 't'},
		{name: "Tag All", key: key.C0DC4},
		{name: "Tag None", key: 'T'},
		{},
		{name: "Kill", key: 'x'},
		{name: "Kill Tagged", key: 'X'},
		{},
		{name: "Cancel", key: 'q'},
	}
}

func windowsHelp() []treeHelp {
	return []treeHelp{
		{"s", "Create a new session"},
		{"w", "Create a new window"},
		{"R", "Rename selected item or pane title"},
		{"Enter", "Choose selected item"},
		{"S-Up", "Swap current and previous window"},
		{"S-Down", "Swap current and next window"},
		{"x", "Kill selected item"},
		{"X", "Kill tagged items"},
		{"<", "Scroll previews left"},
		{">", "Scroll previews right"},
		{"m", "Set the marked pane"},
		{"M", "Clear the marked pane"},
		{"i", "Toggle session, window and pane information"},
		{":", "Run a command for each tagged item"},
		{"f", "Enter a format"},
		{"H", "Jump to the starting pane"},
	}
}

func (m *treeMode) start(_ *item, t *target, args *cmdlang.Args) *screen.Screen {
	m.srv, m.from = m.pane.srv(), *t
	switch {
	case args.Has('s'):
		m.first = treeSession
	case args.Has('w'):
		m.first = treeWindow
	default:
		m.first = treePane
	}
	m.format = flagOr(args, 'F', treeDefaultFormat)
	m.keyFormat = flagOr(args, 'K', treeKeyFormat)
	m.command = argumentOr(args, treeDefaultCommand)
	m.squashGroups, m.hideThis = !args.Has('G'), args.Has('h')
	m.showInfo, m.accept = args.Has('i'), args.Has('y')
	m.tree = newTree(m.pane, treeConfig[windowItem]{
		args: args, build: m.build, draw: m.drawPreview, search: m.search, choose: m.choose, key: m.lineKey,
		swap: m.swap, orders: treeOrders(), menu: treeMenu(), help: windowsHelp(), helpWidth: 51, noun: "item",
	})
	m.nameView()
	m.tree.start()
	m.first = treeNone
	return m.tree.screen
}

func (m *treeMode) nameView() { m.tree.viewName = viewOf(m.showInfo) }

// viewOf returns the name of a preview.
func viewOf(info bool) string {
	if info {
		return "info"
	}
	return "preview"
}

func (m *treeMode) free()                    { m.tree.free() }
func (m *treeMode) resize(width, height int) { m.tree.resize(width, height) }
func (m *treeMode) update()                  { m.tree.refresh() }

// find returns what an item names. All are nil when it is gone. For a session
// and a window, the rest is what is active there.
func (m *treeMode) find(it windowItem) (*session, *link, *pane) {
	ses := m.srv.findSessionID(it.session)
	if ses == nil {
		return nil, nil, nil
	}
	if it.kind == treeSession {
		return ses, ses.current, ses.current.window.active
	}
	l := ses.links.find(it.link)
	if l == nil {
		return nil, nil, nil
	}
	if it.kind == treeWindow {
		return ses, l, l.window.active
	}
	p := m.srv.findPane(it.pane)
	if !l.window.hasPane(p) {
		return nil, nil, nil
	}
	return ses, l, p
}

// newFormats returns formats that are for the jobs of an object. The tag keeps
// their output apart.
func (m *treeMode) newFormats(tag uint32, ses *session, l *link, p *pane) *formats {
	ft := m.srv.newFormats(nil, nil, 0)
	ft.Tag = tag
	ft.defaults(nil, ses, l, p)
	return ft
}

func activePaneTag(w *window) uint32 {
	if w.active == nil {
		return format.TagNone
	}
	return format.TagPane | w.active.id
}

func (m *treeMode) build() any {
	mine := m.from.session.group()
	for _, ses := range m.srv.sortedSessions(m.tree.sort) {
		if g := ses.group(); m.squashGroups && g != nil {
			shown := g.sessions[0]
			if g == mine {
				shown = m.from.session
			}
			if ses != shown {
				continue
			}
		}
		m.addSession(ses)
	}
	switch m.first {
	case treeSession:
		return m.from.session
	case treeWindow:
		return m.from.link
	case treePane:
		if m.from.link.window.countPanes(true) == 1 {
			return m.from.link
		}
		return m.from.pane
	}
	return nil
}

func (m *treeMode) addSession(ses *session) {
	top := m.tree.add(nil, windowItem{kind: treeSession, session: ses.id, link: -1}, ses, ses.name, m.first != treeSession)
	top.setText(m.newFormats(activePaneTag(ses.current.window), ses, nil, nil).expand(m.format))
	found := false
	for _, l := range sortedLinks(ses.links, m.tree.sort) {
		if m.addWindow(l, top) {
			found = true
		}
	}
	if !found {
		m.tree.remove(top)
	}
}

// addWindow adds a window with its panes. It returns false when the filter
// keeps none of these.
func (m *treeMode) addWindow(l *link, top *treeItem[windowItem]) bool {
	ses, w := l.session, l.window
	it := windowItem{kind: treeWindow, session: ses.id, link: l.index}
	row := m.tree.add(top, it, l, strconv.Itoa(l.index), m.first != treeSession && m.first != treeWindow)
	row.setText(m.newFormats(activePaneTag(w), ses, l, nil).expand(m.format))
	row.alignRight = true
	found := false
	for _, p := range w.sortedPanes(m.tree.sort) {
		if m.tree.building != nil && !m.tree.keeps(m.newFormats(format.TagNone, ses, l, p)) {
			continue
		}
		found = true
		if m.hideThis && p == m.pane {
			continue
		}
		it.kind, it.pane = treePane, p.id
		child := m.tree.add(row, it, p, strconv.Itoa(p.index()), true)
		child.setText(m.newFormats(format.TagPane|p.id, ses, l, p).expand(m.format))
		child.alignRight = true
	}
	if !found {
		m.tree.remove(row)
	}
	return found
}

func (m *treeMode) lineKey(it windowItem, line int) key.Code {
	ses, l, p := m.find(it)
	switch it.kind {
	case treeSession:
		l, p = nil, nil
	case treeWindow:
		p = nil
	}
	return m.tree.formatKey(m.newFormats(format.TagNone, ses, l, p), m.keyFormat, line)
}

func (m *treeMode) search(it windowItem, text string, fold bool) bool {
	ses, l, p := m.find(it)
	if ses == nil {
		return false
	}
	switch it.kind {
	case treeSession:
		return hasText(ses.name, text, fold)
	case treeWindow:
		return hasText(l.window.name, text, fold)
	case treePane:
		name := p.foregroundName()
		return name != "" && hasText(name, text, fold)
	}
	return false
}

// swap changes the places of two windows of one session. It does nothing when
// the order of the tree comes from the windows, because the lines would then
// stay where they are.
func (m *treeMode) swap(a, b windowItem) bool {
	if a.kind != treeWindow || b.kind != treeWindow {
		return false
	}
	ses, from, _ := m.find(a)
	other, to, _ := m.find(b)
	if ses == nil || ses != other || linksDiffer(from, to, m.tree.sort) {
		return false
	}
	v, w := from.window, to.window
	// Both windows keep a link all the time, so that none of them ends.
	w.links = slices.DeleteFunc(w.links, func(l *link) bool { return l == to })
	v.links = slices.DeleteFunc(v.links, func(l *link) bool { return l == from })
	to.window, from.window = v, w
	v.links = append(v.links, to)
	w.links = append(w.links, from)
	switch ses.current {
	case from:
		ses.selectLink(to)
	case to:
		ses.selectLink(from)
	}
	ses.synchronizeGroup()
	ses.redrawGroup()
	m.srv.recalculateSizes()
	return true
}

// linksDiffer reports whether an order puts one of two windows before the other
// for what the windows are, and not for their numbers.
func linksDiffer(a, b *link, by sortCriteria) bool {
	switch by.order {
	case sortIndex:
		return false
	case sortByOrder, sortNone:
		by.order = sortName
	}
	return sortedLinks([]*link{a, b}, by)[0] == sortedLinks([]*link{b, a}, by)[0]
}

// treeShot is one preview of a strip.
type treeShot struct {
	screen  *screen.Screen
	options *options.Set
	formats *formats
}

func (m *treeMode) drawPreview(w *screen.Writer, it windowItem, width, height int) {
	ses, l, p := m.find(it)
	if p == nil {
		return
	}
	if m.showInfo {
		m.drawInfo(w, it.kind, m.newFormats(format.TagNone, ses, l, p), width, height)
		return
	}
	switch it.kind {
	case treeSession:
		shot := func(i int) treeShot {
			l := ses.links[i]
			return treeShot{l.window.active.base, l.window.options, m.newFormats(format.TagWindow|l.window.id, ses, l, nil)}
		}
		m.drawStrip(w, len(ses.links), slices.Index(ses.links, ses.current), shot, width, height)
	case treeWindow:
		list := l.window.panes
		if m.hideThis {
			list = slices.DeleteFunc(slices.Clone(list), func(p *pane) bool { return p == m.pane })
		}
		if len(list) == 0 {
			return
		}
		current := slices.Index(list, l.window.active)
		if current < 0 {
			current = len(list)
		}
		shot := func(i int) treeShot {
			p := list[i]
			return treeShot{p.base, p.options, m.newFormats(format.TagPane|p.id, ses, l, p)}
		}
		m.drawStrip(w, len(list), current, shot, width, height)
	case treePane:
		if !m.hideThis || p != m.pane {
			w.Preview(p.base, width, height)
		}
	}
}

// leastShot is the least width of a preview when there are many.
const leastShot = 24

// place finds the previews that show. It returns what is left of the width.
func (st *treeStrip) place(total, current, width int) (rest int) {
	visible := total
	if width/total < leastShot {
		visible = max(width/leastShot, 1)
	}
	var start int
	switch {
	case current < visible:
	case current >= total-visible:
		start = total - visible
	default:
		start = current - visible/2
	}
	end := start + visible
	st.offset = min(max(st.offset, -start), total-end)
	start += st.offset
	end += st.offset

	left, right := start != 0, end != total
	arrows := (number(left) + number(right)) * 3
	if width <= arrows {
		left, right, arrows = false, false, 0
	}
	each := (width - arrows) / visible
	if each == 0 {
		st.each = 0
		return 0
	}
	st.left, st.right = -1, -1
	if left {
		st.left = 2
	}
	if right {
		st.right = width - 3
	}
	st.start, st.end, st.each = start, end, each
	return width - arrows - visible*each
}

// drawStrip draws the previews of windows or panes next to each other.
func (m *treeMode) drawStrip(w *screen.Writer, total, current int, shot func(int) treeShot, width, height int) {
	cx, cy := w.Screen().X, w.Screen().Y
	st := m.strip
	rest := st.place(total, current, width)
	m.strip.offset = st.offset
	if st.each == 0 {
		return
	}
	border := m.tree.borderCell()
	line := func(x int, c *grid.Cell) {
		w.MoveCursor(x, cy, false)
		w.VLine(height, false, false, c)
	}
	arrow := func(x int, text string) {
		w.MoveCursor(x, cy+height/2, false)
		w.Puts(&border, text)
	}
	x := cx
	if st.left != -1 {
		st.left += cx
		line(st.left, &border)
		arrow(cx, "<")
		x += 3
	}
	if st.right != -1 {
		st.right += cx
		line(st.right, &border)
		arrow(cx+width-1, ">")
	}
	m.strip = st
	for i := st.start; i < st.end; i++ {
		s := shot(i)
		size := st.each - 1
		if i == st.end-1 {
			size = st.each + rest
		}
		border := s.options.StyleCell("tree-mode-border-style", s.formats.expand)
		label := s.options.StyleCell("tree-mode-preview-style", s.formats.expand)
		label.BG = border.BG
		w.MoveCursor(x, cy, false)
		w.Preview(s.screen, size, height)
		if text := s.options.Text("tree-mode-preview-format"); text != "" {
			if text = s.formats.expand(text); text != "" {
				m.drawLabel(w, x, cy, size, height, &border, &label, text)
			}
		}
		if i != st.end-1 {
			line(x+size, &border)
		}
		x += st.each
	}
}

// drawLabel draws a text in a box in the middle of an area.
func (m *treeMode) drawLabel(w *screen.Writer, x, y, sx, sy int, border, look *grid.Cell, text string) {
	if sx < 5 || sy < 3 {
		return
	}
	width := format.Width(m.srv.chars, text)
	if width > sx-4 {
		text = format.TrimLeft(m.srv.chars, text, sx-4)
		width = format.Width(m.srv.chars, text)
	}
	if width == 0 {
		return
	}
	x += (sx - width + 1) / 2
	y += (sy + 1) / 2
	w.MoveCursor(x-2, y-1, false)
	w.Box(width+4, 3, screen.BoxDefault, border, "")
	w.MoveCursor(x-1, y, false)
	w.ClearCharacter(width+2, border.BG)
	w.MoveCursor(x, y, false)
	formatdraw.Draw(w, look, width, text, 0)
}

// infoFlags returns a format that shows the names of flags. Those that are set
// are green.
func infoFlags(pairs ...string) string {
	text := ""
	for i := 0; i < len(pairs); i += 2 {
		if i > 0 {
			text += " "
		}
		text += "#{?" + pairs[i+1] + ",#[fg=themegreen],#[fg=themelightgrey]}" + pairs[i] + "#[default]"
	}
	return text
}

// infoTime returns a format that shows a time and how long ago it was.
func infoTime(name string) string {
	return "#{t:" + name + "} #[fg=themelightgrey](#{t/r:" + name + "})#[default]"
}

func paneInfo() []string {
	return []string{
		treeInfo("Pane", "#{pane_index} #[fg=themelightgrey](#{pane_id})#[default]"),
		treeInfo("Title", "#{pane_title}"),
		treeInfo("Command", "#{pane_current_command} #[fg=themelightgrey](PID #{pane_pid})#[default]"),
		treeInfo("Program", "#{?pane_program_state,#{?pane_program_name,#{q/e:pane_program_name} ,}"+
			"[#{pane_program_state}#{?pane_program_kind, (#{q/e:pane_program_kind}),}]"+
			"#{?pane_program_message,: #{q/e:pane_program_message},},not set}"),
		treeInfo("Path", "#{pane_current_path}"),
		treeInfo("TTY", "#{pane_tty}"),
		treeInfo("Position", "#{pane_x},#{pane_y} #{pane_width}x#{pane_height}"),
		treeInfo("Mode", "#{?pane_in_mode,#{pane_mode},none}"),
		treeInfo("Command Line", "#{?#{!=:#{pane_command_line},},#{pane_command_line},not set}"),
		treeInfo("Command Start", "#{?#{t:pane_command_start_time},#{t:pane_command_start_time},never}"),
		treeInfo("Command End", "#{?#{t:pane_command_end_time},#{t:pane_command_end_time},never}"+
			"#{?#{!=:#{pane_command_status},}, #[fg=themelightgrey](status #{pane_command_status})#[default],}"),
		treeInfo("Flags", infoFlags("active", "pane_active", "zoomed", "window_zoomed_flag", "marked", "pane_marked",
			"sync", "pane_synchronized", "dead", "pane_dead", "piped", "pane_pipe", "running", "pane_command_running")),
	}
}

func windowInfo() []string {
	return []string{
		treeInfo("Window", "#{window_index}: #{window_name} #[fg=themelightgrey](#{window_id})#[default]"),
		treeInfo("Size", "#{window_width}x#{window_height}"),
		treeInfo("Panes", "#{window_panes}"),
		treeInfo("Activity Time", infoTime("window_activity")),
		treeInfo("Sessions", "#{s/,/ /:window_linked_sessions_list}"),
		treeInfo("Flags", infoFlags("active", "window_active", "last", "window_last_flag", "bell", "window_bell_flag",
			"activity", "window_activity_flag", "silence", "window_silence_flag", "zoomed", "window_zoomed_flag",
			"marked", "window_marked_flag")),
	}
}

func sessionInfo() []string {
	return []string{
		treeInfo("Session", "#{session_name} #[fg=themelightgrey](#{session_id})#[default]"),
		treeInfo("Created Time", infoTime("session_created")),
		treeInfo("Activity Time", infoTime("session_activity")),
		treeInfo("Attached Time", "#{?#{t:session_last_attached},"+infoTime("session_last_attached")+",never}"),
		treeInfo("Clients", "#{s/,/ /:session_attached_list}"),
		treeInfo("Windows", "#{session_windows}"),
		treeInfo("Path", "#{session_path}"),
		treeInfo("Group", "#{?session_grouped,#{session_group} (#{session_group_size}),none}"),
		treeInfo("Flags", infoFlags("attached", "session_attached", "grouped", "session_grouped", "marked", "session_marked",
			"bell", "session_bell_flag", "activity", "session_activity_flag", "silence", "session_silence_flag")),
	}
}

func (m *treeMode) drawInfo(w *screen.Writer, kind treeKind, ft *formats, width, height int) {
	var parts [][]string
	if kind == treePane {
		parts = append(parts, paneInfo())
	}
	if kind != treeSession {
		parts = append(parts, windowInfo())
	}
	parts = append(parts, sessionInfo())
	x, y := w.Screen().X, w.Screen().Y
	end := y + height
	for i, lines := range parts {
		if i > 0 && y < end {
			c := m.tree.borderCell()
			w.MoveCursor(x, y, false)
			w.HLine(width, false, false, screen.BoxDefault, &c)
			if width > treeInfoColumn {
				c.Attr |= grid.AttrCharset
				w.MoveCursor(x+treeInfoColumn, y, false)
				w.PutByte(&c, 'n')
			}
			y++
		}
		y = drawInfoLines(w, ft, lines, x, y, width, end)
	}
	if width > treeInfoColumn && y < end {
		c := m.tree.borderCell()
		w.MoveCursor(x+treeInfoColumn, y, false)
		w.VLine(end-y, false, false, &c)
	}
}

// drawInfoLines draws lines of formats from the row y on. It returns the row
// after the last.
func drawInfoLines(w *screen.Writer, ft *formats, lines []string, x, y, width, end int) int {
	base := grid.DefaultCell()
	for _, line := range lines {
		if y == end {
			break
		}
		w.MoveCursor(x, y, false)
		formatdraw.Draw(w, &base, width, ft.expand(line), 0)
		y++
	}
	return y
}

func (m *treeMode) choose(c *client, k key.Code) {
	if m.isFirstMode() {
		m.key(c, nil, nil, k, nil)
	}
}

func (m *treeMode) key(c *client, _ *session, _ *link, k key.Code, ev *key.MouseEvent) {
	before, builds := m.tree.selected(), m.tree.builds
	left := m.tree.handleKey(c, k, ev)
	if m.tree.dead {
		return
	}
	ended := left.ended
	k = left.code
	// A key that builds the tree again also moves the previews back. C tmux
	// compares the addresses of the items, and these are nearly always new.
	if m.tree.selected() != before || m.tree.builds != builds {
		m.strip.offset = 0
	}
	if k.IsMouse() && ev != nil {
		before = m.tree.selected()
		k = m.click(k, left.x, before)
		if m.tree.selected() != before {
			m.strip.offset = 0
		}
	}
	if k == '\r' {
		if name, _ := m.targetOf(m.tree.selected()); name != "" {
			m.srv.runTemplate(c, nil, m.command, name, nil)
		}
		ended = true
	} else {
		m.act(c, k)
	}
	if ended {
		m.pane.resetMode()
		return
	}
	m.tree.show()
}

func (m *treeMode) act(c *client, k key.Code) {
	it := m.tree.selected()
	switch k {
	case 's', 'w':
		m.create(c, it, k)
	case 'R':
		m.rename(c, it)
	case '<':
		m.strip.offset--
	case '>':
		m.strip.offset++
	case 'H':
		m.tree.expandTag(m.from.session)
		m.tree.expandTag(m.from.link)
		if !m.tree.selectTag(m.pane) {
			m.tree.selectTag(m.from.link)
		}
	case 'm':
		ses, l, p := m.find(it)
		m.srv.marked = target{session: ses, link: l, pane: p, index: -1}
		if l != nil {
			m.srv.marked.window = l.window
		}
		m.tree.rebuild()
	case 'M':
		m.srv.clearMarked()
		m.tree.rebuild()
	case 'i':
		m.showInfo = !m.showInfo
		m.nameView()
	case 'x':
		m.askKill(c, it)
	case 'X':
		if n := m.tree.countTagged(); n > 0 {
			m.tree.confirm(c, fmt.Sprintf("Kill %d tagged? ", n), m.accept, func(c *client) {
				m.tree.eachTagged(true, m.kill)
				m.killed(c)
			})
		}
	case ':':
		m.askCommand(c)
	}
}

// click returns the key for a click on a preview.
func (m *treeMode) click(k key.Code, x int, it windowItem) key.Code {
	if k != key.MouseKey(key.TypeMouseDown, 1, key.LocationPane) {
		return key.None
	}
	st := &m.strip
	switch {
	case st.left != -1 && x <= st.left:
		return '<'
	case st.right != -1 && x >= st.right:
		return '>'
	case st.left != -1:
		x -= st.left
	case x != 0:
		x--
	}
	if x != 0 && st.each != 0 {
		x /= st.each
	}
	if st.end == 0 {
		x = 0
	}
	at := min(st.start+x, max(st.end-1, st.start))
	ses, l, _ := m.find(it)
	if ses == nil {
		return key.None
	}
	switch it.kind {
	case treeSession:
		m.expandSelected()
		if at < len(ses.links) {
			m.tree.selectTag(ses.links[at])
		}
		return '\r'
	case treeWindow:
		m.expandSelected()
		if at < len(l.window.panes) {
			m.tree.selectTag(l.window.panes[at])
		}
		return '\r'
	}
	return key.None
}

func (m *treeMode) expandSelected() { m.tree.setExpanded(m.tree.currentItem(), true) }

// targetOf returns the name of an item for the flag -t of a command, and the
// target. The name is empty when the item is gone.
func (m *treeMode) targetOf(it windowItem) (string, target) {
	ses, l, p := m.find(it)
	if ses == nil {
		return "", noTarget(0)
	}
	name := fmt.Sprintf("$%d:", ses.id)
	switch it.kind {
	case treeWindow:
		name += fmt.Sprintf("%d.", l.index)
	case treePane:
		name += fmt.Sprintf("%d.%%%d", l.index, p.id)
	}
	return name, targetOfLinkPane(l, p, 0)
}

// done returns an item that draws the tree again after the commands before it.
func (m *treeMode) done() []*item {
	return m.srv.callback("tree done", func(*item) result {
		if !m.tree.dead {
			m.tree.refresh()
		}
		return resultNormal
	})
}

func (m *treeMode) askCommand(c *client) {
	label := "(current) "
	if n := m.tree.countTagged(); n > 0 {
		label = fmt.Sprintf("(%d tagged) ", n)
	}
	m.tree.ask(c, label, "", promptCommand, promptNoFormat, func(c *client, text string) {
		if text == "" {
			return
		}
		var last *item
		m.tree.eachTagged(true, func(it windowItem) {
			if name, about := m.targetOf(it); name != "" {
				last = cmp.Or(m.srv.runTemplate(c, &about, text, name, last), last)
			}
		})
		if last != nil {
			last.insertAfter(m.done())
		} else {
			c.queue.append(m.done())
		}
	})
}

// create makes a session, or a window behind the selected one, and selects it.
func (m *treeMode) create(c *client, it windowItem, k key.Code) {
	s := m.srv
	text, event := "new-session -d", "after-new-session"
	st := newState(noTarget(0), noEvent(), 0)
	if k == 'w' {
		ses, l, p := m.find(it)
		if p == nil {
			return
		}
		st = newState(targetOfLinkPane(l, p, 0), noEvent(), 0)
		text, event = fmt.Sprintf("new-window -ad -t $%d:%d", ses.id, l.index), "after-new-window"
	}
	list, err := s.parser(nil).String(nil, text)
	if err != nil {
		return // the text is always good
	}
	items := s.commandItems(list, st)
	command := items[0]

	// Take the result of this command, before a hook makes other things.
	var made target
	created := s.addSink(event, func(_ string, p *payload) {
		if p.item == command && p.target.session != nil && made.session == nil {
			made = p.target
		}
	})
	// The end comes before the next key, and also when the command fails.
	var last *item
	if now := c.queue.running(); now != nil {
		last = now.insertAfter(items)
	} else {
		last = c.queue.append(items)
	}
	last.insertAfter(s.callback("tree created", func(*item) result {
		s.removeSink(created)
		if !m.tree.dead {
			m.selectCreated(made, k == 'w')
		}
		return resultNormal
	}))
}

func (m *treeMode) selectCreated(made target, isWindow bool) {
	t := m.tree
	t.rebuild()
	if ses := made.session; m.srv.sessionAlive(ses) {
		if isWindow {
			t.expandTag(ses)
		}
		found := t.selectTag(ses)
		if isWindow {
			found = false
			if l := targetOfSessionWindow(ses, made.window, 0).link; l != nil {
				found = t.selectTag(l)
			}
		}
		if found {
			t.setExpanded(t.currentItem(), false)
		}
	}
	t.show()
}

func (m *treeMode) rename(c *client, it windowItem) {
	ses, l, p := m.find(it)
	if p == nil {
		return
	}
	var label, input, command string
	switch it.kind {
	case treeSession:
		label, input, command = "(session name) ", ses.name, fmt.Sprintf("rename-session -nt $%d --", ses.id)
	case treeWindow:
		label, input, command = "(window name) ", l.window.name, fmt.Sprintf("rename-window -nt @%d --", l.window.id)
	case treePane:
		label, input, command = "(pane title) ", p.base.Title, fmt.Sprintf("select-pane -nt %%%d -T", p.id)
	default:
		return
	}
	m.tree.ask(c, label, input, promptCommand, promptNoFormat, func(c *client, text string) {
		if text == "" && it.kind != treePane {
			return
		}
		var items []*item
		if list, err := m.srv.parser(nil).String(nil, command+" "+cmdlang.Escape(text)); err != nil {
			items = m.srv.errorItems(err.Error())
		} else {
			items = m.srv.commandItems(list, nil)
		}
		c.queue.append(items).insertAfter(m.done())
	})
}

func (m *treeMode) askKill(c *client, it windowItem) {
	ses, l, p := m.find(it)
	if ses == nil {
		return
	}
	var label string
	switch it.kind {
	case treeSession:
		label = fmt.Sprintf("Kill session %s? ", ses.name)
	case treeWindow:
		label = fmt.Sprintf("Kill window %d? ", l.index)
	case treePane:
		label = fmt.Sprintf("Kill pane %d? ", p.index())
	default:
		return
	}
	m.tree.confirm(c, label, m.accept, func(c *client) {
		m.kill(m.tree.selected())
		m.killed(c)
	})
}

func (m *treeMode) kill(it windowItem) {
	ses, l, p := m.find(it)
	if ses == nil {
		return
	}
	switch it.kind {
	case treeSession:
		m.srv.destroySession(ses)
		ses.destroy(true)
	case treeWindow:
		m.srv.killWindow(l.window, false)
	case treePane:
		m.srv.killPane(p)
	}
}

func (m *treeMode) killed(c *client) {
	for _, ses := range slices.Clone(m.srv.sessions) {
		ses.renumberGroup()
	}
	c.queue.append(m.done())
}
