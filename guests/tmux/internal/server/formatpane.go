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
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/guests/tmux/internal/cmdlang"
	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/format"
	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/screen"
	"github.com/xo/hail/guests/tmux/internal/style"
)

// This file has the variables of a pane and of the mouse.

func ofPane(fn func(*pane) format.Value) func(*formatSource) format.Value {
	return func(src *formatSource) (v format.Value) {
		if src.pane != nil {
			v = fn(src.pane)
		}
		return v
	}
}

func (p *pane) idText() format.Value { return format.Text("%" + strconv.FormatUint(uint64(p.id), 10)) }

// currentCommand returns the name of the program in front.
func (p *pane) currentCommand() (v format.Value) {
	if p.shell == "" {
		return v
	}
	return format.Text(commandName(cmp.Or(p.foregroundName(), cmdlang.JoinVector(p.args), p.shell)))
}

// startCommandList returns the command with each argument in quotes.
func (p *pane) startCommandList() format.Value {
	list := make([]string, len(p.args))
	for i, arg := range p.args {
		list[i] = "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
	}
	return format.Text(strings.Join(list, " "))
}

// The sizes in bytes of a line, a cell and a long cell of C tmux on a system
// with 64 bits.
const (
	bytesOfLine     = 56
	bytesOfCell     = 5
	bytesOfLongCell = 24
)

// countCells returns how many lines, cells and long cells C tmux has in memory.
func (p *pane) countCells() (lines, cells, long int) {
	g := p.base.Grid
	lines = g.HSize + g.SY
	for y := range lines {
		l := g.Line(y)
		cells += l.Size()
		long += l.LongAlloc()
	}
	return lines, cells, long
}

func (p *pane) historyBytes() format.Value {
	lines, cells, long := p.countCells()
	return format.Number(lines*bytesOfLine + cells*bytesOfCell + long*bytesOfLongCell)
}

func (p *pane) historyAllBytes() format.Value {
	lines, cells, long := p.countCells()
	return format.Text(fmt.Sprintf("%d,%d,%d,%d,%d,%d", lines, lines*bytesOfLine, cells, cells*bytesOfCell, long, long*bytesOfLongCell))
}

func (p *pane) tabs() format.Value {
	var list []string
	for x := range p.base.Grid.SX {
		if p.base.HasTab(x) {
			list = append(list, strconv.Itoa(x))
		}
	}
	return textOrNone(strings.Join(list, ","))
}

// isSeparate reports whether the pane is tiled and has a border of its own.
func (p *pane) isSeparate() bool { return !p.isFloating() && p.window.bordersSeparate() }

func (p *pane) isAtTop() bool {
	switch {
	case p.isSeparate():
		return p.y <= 1
	case p.paneStatus() == paneStatusTop:
		return p.y == 1
	}
	return p.y == 0
}

func (p *pane) isAtBottom() bool {
	bottom, height := p.y+p.height, p.window.height
	switch {
	case p.isSeparate():
		return bottom >= height-1
	case p.paneStatus() == paneStatusBottom:
		return bottom == height-1
	}
	return bottom == height
}

// scrollbarSpace returns the columns that a scrollbar on a side takes.
func (p *pane) scrollbarSpace(side int) int {
	if p.window.scrollbarsPosition != side || !p.scrollbarReserve() {
		return 0
	}
	return p.scrollbarStyle.Width + p.scrollbarStyle.Pad
}

func (p *pane) isAtLeft() bool {
	x := p.x - p.scrollbarSpace(scrollbarsLeft)
	return x == 0 || x == 1 && p.isSeparate()
}

func (p *pane) isAtRight() bool {
	right := p.x + p.width + p.scrollbarSpace(scrollbarsRight)
	return right == p.window.width || right == p.window.width-1 && p.isSeparate()
}

func (p *pane) cursorCharacter() (v format.Value) {
	c := p.base.Grid.View().Cell(p.base.X, p.base.Y)
	if c.Flags&grid.FlagPadding == 0 {
		v = format.Text(c.Data.String())
	}
	return v
}

func (p *pane) cursorColour() format.Value {
	s := p.view.Shown
	if s.CursorColour != colour.None {
		return format.Text(s.CursorColour.String())
	}
	return format.Text(s.DefaultCursorColour.String())
}

func (p *pane) cursorShape() format.Value {
	switch p.view.Shown.CursorStyle {
	case screen.CursorBlock:
		return format.Text("block")
	case screen.CursorUnderline:
		return format.Text("underline")
	case screen.CursorBar:
		return format.Text("bar")
	}
	return format.Text("default")
}

func (p *pane) keyMode() format.Value {
	switch p.view.Shown.Mode & screen.ModesExtendedKeys {
	case screen.ModeKeysExtended:
		return format.Text("Ext 1")
	case screen.ModeKeysExtended2:
		return format.Text("Ext 2")
	}
	return format.Text("VT10x")
}

// privateModes returns the numbers of the private modes that are on.
func (p *pane) privateModes() format.Value {
	var list []string
	for _, m := range [...]struct {
		mode   screen.Mode
		number int
	}{
		{screen.ModeKeyCursor, 1}, {screen.ModeOrigin, 6}, {screen.ModeWrap, 7}, {screen.ModeCursorBlinking, 12},
		{screen.ModeCursor, 25}, {screen.ModeMouseStandard, 1000}, {screen.ModeMouseButton, 1002},
		{screen.ModeMouseAll, 1003}, {screen.ModeFocus, 1004}, {screen.ModeMouseUTF8, 1005},
		{screen.ModeMouseSGR, 1006}, {screen.ModeBracketPaste, 2004}, {screen.ModeSync, 2026},
		{screen.ModeThemeUpdates, 2031},
	} {
		// The option cursor-style can make the cursor blink too. Only what the
		// program asked for counts.
		if p.base.Mode&m.mode == 0 || m.mode == screen.ModeCursorBlinking && p.base.Mode&screen.ModeCursorBlinkingSet == 0 {
			continue
		}
		list = append(list, strconv.Itoa(m.number))
	}
	return format.Text(strings.Join(list, ","))
}

func (p *pane) progressState() (v format.Value) {
	switch p.base.Progress.State {
	case screen.ProgressHidden:
		v = format.Text("hidden")
	case screen.ProgressNormal:
		v = format.Text("normal")
	case screen.ProgressError:
		v = format.Text("error")
	case screen.ProgressIndeterminate:
		v = format.Text("indeterminate")
	case screen.ProgressPaused:
		v = format.Text("paused")
	}
	return v
}

// isDrawn reports whether a client draws the pane.
func (p *pane) isDrawn() bool {
	if p.flags&paneDestroyed != 0 {
		return false
	}
	p.srv().updateScenes()
	return p.scenes != 0
}

func (p *pane) hasStatus() bool { return p.flags&paneStatusReady != 0 }

// savedCursor returns a place that the alternate screen kept. C shows the
// largest number when there is none.
func savedCursor(n int, ok bool) format.Value {
	if !ok {
		return format.Number(uint32(math.MaxUint32))
	}
	return format.Number(n)
}

func paneVariables() []formatVariable {
	has := func(flag paneFlags) func(*formatSource) format.Value {
		return ofPane(func(p *pane) format.Value { return format.Flag(p.flags&flag != 0) })
	}
	base := func(m screen.Mode) func(*formatSource) format.Value {
		return ofPane(func(p *pane) format.Value { return format.Flag(p.base.Mode&m != 0) })
	}
	shown := func(m screen.Mode) func(*formatSource) format.Value {
		return ofPane(func(p *pane) format.Value { return format.Flag(p.view.Shown.Mode&m != 0) })
	}
	is := func(fn func(*pane) bool) func(*formatSource) format.Value {
		return ofPane(func(p *pane) format.Value { return format.Flag(fn(p)) })
	}
	number := func(fn func(*pane) int) func(*formatSource) format.Value {
		return ofPane(func(p *pane) format.Value { return format.Number(fn(p)) })
	}
	counter := func(fn func(*grid.Grid) uint32) func(*formatSource) format.Value {
		return ofPane(func(p *pane) format.Value { return format.Number(fn(p.base.Grid)) })
	}
	program := func(fn func(*programStatus) string) func(*formatSource) format.Value {
		return ofPane(func(p *pane) format.Value { return textOrNone(fn(&p.program)) })
	}
	return []formatVariable{
		{"alternate_on", is(func(p *pane) bool { return p.base.IsAlternate() })},
		{"alternate_saved_height", ofPane(func(p *pane) (v format.Value) {
			if g := p.base.SavedGrid(); g != nil {
				v = format.Number(g.SY)
			}
			return v
		})},
		{"alternate_saved_width", ofPane(func(p *pane) (v format.Value) {
			if g := p.base.SavedGrid(); g != nil {
				v = format.Number(g.SX)
			}
			return v
		})},
		{"alternate_saved_x", ofPane(func(p *pane) format.Value {
			x, _, ok := p.base.SavedCursor()
			return savedCursor(x, ok)
		})},
		{"alternate_saved_y", ofPane(func(p *pane) format.Value {
			_, y, ok := p.base.SavedCursor()
			return savedCursor(y, ok)
		})},
		{"bracket_paste_flag", shown(screen.ModeBracketPaste)},
		{"cursor_blinking", shown(screen.ModeCursorBlinking)},
		{"cursor_character", ofPane((*pane).cursorCharacter)},
		{"cursor_colour", ofPane((*pane).cursorColour)},
		{"cursor_flag", base(screen.ModeCursor)},
		{"cursor_shape", ofPane((*pane).cursorShape)},
		{"cursor_very_visible", shown(screen.ModeCursorVeryVisible)},
		{"cursor_x", number(func(p *pane) int { return p.base.X })},
		{"cursor_y", number(func(p *pane) int { return p.base.Y })},
		{"history_added", counter(func(g *grid.Grid) uint32 { return g.ScrollAdded })},
		{"history_all_bytes", ofPane((*pane).historyAllBytes)},
		{"history_bytes", ofPane((*pane).historyBytes)},
		{"history_collected", counter(func(g *grid.Grid) uint32 { return g.ScrollCollected })},
		{"history_generation", counter(func(g *grid.Grid) uint32 { return g.ScrollGeneration })},
		{"history_limit", number(func(p *pane) int { return p.base.Grid.HLimit })},
		{"history_scrolled", number(func(p *pane) int { return p.base.Grid.HScrolled })},
		{"history_size", number(func(p *pane) int { return p.base.Grid.HSize })},
		{"insert_flag", base(screen.ModeInsert)},
		{"keypad_cursor_flag", base(screen.ModeKeyCursor)},
		{"keypad_flag", base(screen.ModeKeyKeypad)},
		{"mouse_all_flag", base(screen.ModeMouseAll)},
		{"mouse_any_flag", base(screen.ModesMouse)},
		{"mouse_button_flag", base(screen.ModeMouseButton)},
		{"mouse_sgr_flag", base(screen.ModeMouseSGR)},
		{"mouse_standard_flag", base(screen.ModeMouseStandard)},
		{"mouse_utf8_flag", base(screen.ModeMouseUTF8)},
		{"origin_flag", base(screen.ModeOrigin)},
		{"pane_active", is((*pane).IsActive)},
		{"pane_at_bottom", is((*pane).isAtBottom)},
		{"pane_at_left", is((*pane).isAtLeft)},
		{"pane_at_right", is((*pane).isAtRight)},
		{"pane_at_top", is((*pane).isAtTop)},
		{"pane_bg", ofPane(func(p *pane) format.Value { return format.Text(p.defaultStyle().BG.String()) })},
		{"pane_bottom", number(func(p *pane) int { return p.y + p.height - 1 })},
		{"pane_command_duration", ofPane(func(p *pane) (v format.Value) {
			if c := &p.lastCommand; !c.started.IsZero() {
				v = format.Number(c.duration(time.Now()))
			}
			return v
		})},
		{"pane_command_end_time", ofPane(func(p *pane) format.Value { return timeOrNone(p.lastCommand.ended) })},
		{"pane_command_line", ofPane(func(p *pane) (v format.Value) {
			if p.lastCommand.hasLine {
				v = format.Text(p.lastCommand.line)
			}
			return v
		})},
		{"pane_command_running", is(func(p *pane) bool { return p.lastCommand.running })},
		{"pane_command_start_time", ofPane(func(p *pane) format.Value { return timeOrNone(p.lastCommand.started) })},
		{"pane_command_status", ofPane(func(p *pane) (v format.Value) {
			if p.lastCommand.status != -1 {
				v = format.Number(p.lastCommand.status)
			}
			return v
		})},
		{"pane_current_command", ofPane((*pane).currentCommand)},
		{"pane_current_path", ofPane(func(p *pane) format.Value { return textOrNone(p.foregroundPath()) })},
		{"pane_dead", is(func(p *pane) bool { return p.terminal == nil && p.hasStatus() })},
		{"pane_dead_signal", ofPane(func(p *pane) (v format.Value) {
			if p.hasStatus() && p.status.Signal != 0 {
				v = format.Number(p.status.Signal)
			}
			return v
		})},
		{"pane_dead_status", ofPane(func(p *pane) (v format.Value) {
			if p.hasStatus() && p.status.Signal == 0 {
				v = format.Number(p.status.Code)
			}
			return v
		})},
		{"pane_dead_time", ofPane(func(p *pane) (v format.Value) {
			if p.flags&paneStatusDrawn != 0 {
				v = format.Time(p.diedAt)
			}
			return v
		})},
		{"pane_fg", ofPane(func(p *pane) format.Value { return format.Text(p.defaultStyle().FG.String()) })},
		{"pane_flags", ofPane(func(p *pane) format.Value { return format.Text(p.printableFlags()) })},
		{"pane_floating_flag", is((*pane).floatsWithoutZoom)},
		{"pane_height", number(func(p *pane) int { return p.height })},
		{"pane_id", ofPane((*pane).idText)},
		{"pane_in_mode", number(func(p *pane) int { return len(p.modes) })},
		{"pane_index", ofPane(func(p *pane) (v format.Value) {
			if p.window.hasPane(p) {
				v = format.Number(p.index())
			}
			return v
		})},
		{"pane_input_off", has(paneInputOff)},
		{"pane_key_mode", ofPane((*pane).keyMode)},
		{"pane_last", is(func(p *pane) bool { return len(p.window.last) > 0 && p.window.last[0] == p })},
		{"pane_last_output_time", ofPane(func(p *pane) format.Value { return timeOrNone(p.outputAt) })},
		{"pane_last_prompt_time", ofPane(func(p *pane) format.Value { return timeOrNone(p.lastCommand.promptAt) })},
		{"pane_left", number(func(p *pane) int { return p.x })},
		{"pane_marked", is(func(p *pane) bool { return p.srv().checkMarked() && p.srv().marked.pane == p })},
		{"pane_marked_set", is(func(p *pane) bool { return p.srv().checkMarked() })},
		{"pane_modal_flag", is(func(p *pane) bool { return p == p.window.modal })},
		{"pane_mode", ofPane(func(p *pane) format.Value { return textOrNone(p.modeName()) })},
		{"pane_output_generation", ofPane(func(p *pane) format.Value { return format.Number(p.outputs) })},
		{"pane_path", ofPane(func(p *pane) format.Value { return format.Text(p.base.Path) })},
		{"pane_pb_progress", number(func(p *pane) int { return p.base.Progress.Percent })},
		{"pane_pb_state", ofPane((*pane).progressState)},
		{"pane_pid", ofPane(func(p *pane) (v format.Value) {
			if p.terminal != nil {
				v = format.Number(p.pid)
			}
			return v
		})},
		{"pane_pipe", is(func(p *pane) bool { return p.pipe != nil })},
		{"pane_pipe_pid", ofPane(func(p *pane) (v format.Value) {
			if p.pipe != nil {
				v = format.Number(p.pipe.pid)
			}
			return v
		})},
		{"pane_private_modes", ofPane((*pane).privateModes)},
		{"pane_program_kind", program(func(st *programStatus) string { return st.Kind })},
		{"pane_program_message", program(func(st *programStatus) string { return st.Message })},
		{"pane_program_name", program(func(st *programStatus) string { return st.Name })},
		{"pane_program_state", program(func(st *programStatus) string { return st.State })},
		{"pane_right", number(func(p *pane) int { return p.x + p.width - 1 })},
		{"pane_search_string", ofPane(func(p *pane) format.Value { return format.Text(p.search.text) })},
		{"pane_start_command", ofPane(func(p *pane) format.Value { return format.Text(cmdlang.JoinVector(p.args)) })},
		{"pane_start_command_list", ofPane((*pane).startCommandList)},
		{"pane_start_path", ofPane(func(p *pane) format.Value { return format.Text(p.cwd) })},
		{"pane_synchronized", is(func(p *pane) bool { return p.options.Number("synchronize-panes") != 0 })},
		{"pane_tabs", ofPane((*pane).tabs)},
		{"pane_title", ofPane(func(p *pane) format.Value { return format.Text(p.base.Title) })},
		{"pane_top", number(func(p *pane) int { return p.y })},
		{"pane_tty", ofPane(func(p *pane) format.Value { return format.Text(p.ttyName) })},
		{"pane_unseen_changes", has(paneUnseenChanges)},
		{"pane_unzoomed_height", ofPane(func(p *pane) (v format.Value) {
			if g, ok := p.window.layout.PaneGeometry(p, true); ok {
				v = format.Number(g.Height)
			}
			return v
		})},
		{"pane_unzoomed_width", ofPane(func(p *pane) (v format.Value) {
			if g, ok := p.window.layout.PaneGeometry(p, true); ok {
				v = format.Number(g.Width)
			}
			return v
		})},
		{"pane_visible", is((*pane).isDrawn)},
		{"pane_width", number(func(p *pane) int { return p.width })},
		{"pane_x", number(func(p *pane) int { return p.x })},
		{"pane_y", number(func(p *pane) int { return p.y })},
		{"pane_z", ofPane(func(p *pane) (v format.Value) {
			if slices.Contains(p.window.front, p) {
				v = format.Number(p.depth())
			}
			return v
		})},
		{"pane_zoomed_flag", has(paneZoomed)},
		{"scroll_region_lower", number(func(p *pane) int { return p.base.Lower })},
		{"scroll_region_upper", number(func(p *pane) int { return p.base.Upper })},
		{"synchronized_output_flag", base(screen.ModeSync)},
		{"wrap_flag", base(screen.ModeWrap)},
	}
}

// floatsWithoutZoom reports whether the pane floats when no pane is zoomed.
func (p *pane) floatsWithoutZoom() bool {
	l := p.window.layout
	c := l.SavedCell(p)
	if c == nil {
		c = l.Cell(p)
	}
	return c != nil && c.IsFloating()
}

// mousePlace returns the pane under the mouse and the place in it.
func (src *formatSource) mousePlace() (p *pane, x, y int, ok bool) {
	if !src.mouse.Valid {
		return nil, 0, 0, false
	}
	if _, _, p = src.srv.mousePane(&src.mouse); p == nil {
		return nil, 0, 0, false
	}
	x, y, ok = p.mouseAt(&src.mouse, false)
	return p, x, y, ok
}

// mouseText returns a text under the mouse. A mode without text of its own has
// none.
func (src *formatSource) mouseText(mode func(m mouseText, x, y int) string, program func(p *pane, x, y int) string) (v format.Value) {
	p, x, y, ok := src.mousePlace()
	if !ok {
		return v
	}
	if len(p.modes) == 0 {
		return textOrNone(program(p, x, p.base.Grid.HSize+y))
	}
	if m, ok := p.modes[0].(mouseText); ok {
		v = textOrNone(mode(m, x, y))
	}
	return v
}

// mouseStatus returns the place of the mouse in the status line, or in the one
// at the side.
func (src *formatSource) mouseStatus() (x, y int, side, ok bool) {
	m := &src.mouse
	if !m.Valid || src.client == nil || !src.client.tty.isStarted() {
		return 0, 0, false, false
	}
	x, y = int(m.X), int(m.Y)
	switch {
	case m.StatusAt == 0 && y < int(m.StatusLines):
		return x, y, false, true
	case m.StatusAt > 0 && y >= m.StatusAt:
		return x, y - m.StatusAt, false, true
	case m.SideAt == -1 || x < m.SideAt || x >= m.SideAt+int(m.SideWidth):
		return 0, 0, false, false
	case m.StatusAt == 0:
		y -= int(m.StatusLines)
	}
	return x - m.SideAt, y, true, true
}

func (src *formatSource) mouseStatusRange() (v format.Value) {
	x, y, side, ok := src.mouseStatus()
	if !ok {
		return v
	}
	var r style.Range
	if side {
		r, ok = src.client.sideStatusRange(x, y)
	} else {
		r, ok = src.client.statusRange(x, y)
	}
	if !ok {
		return v
	}
	switch r.Type {
	case style.RangeLeft:
		v = format.Text("left")
	case style.RangeRight:
		v = format.Text("right")
	case style.RangePane:
		v = format.Text("pane")
	case style.RangeWindow:
		v = format.Text("window")
	case style.RangeSession:
		v = format.Text("session")
	case style.RangeUser:
		v = format.Text(r.String)
	case style.RangeControl:
		v = format.Text("control")
	}
	return v
}

// mouseAxis returns the place of the mouse in the status line or in a pane.
func mouseAxis(axis func(x, y int) int) func(*formatSource) format.Value {
	return func(src *formatSource) (v format.Value) {
		if x, y, _, ok := src.mouseStatus(); ok {
			return format.Number(axis(x, y))
		}
		if _, x, y, ok := src.mousePlace(); ok {
			v = format.Number(axis(x, y))
		}
		return v
	}
}

func mouseVariables() []formatVariable {
	event := func(fn func(*formatSource) format.Value) func(*formatSource) format.Value {
		return func(src *formatSource) (v format.Value) {
			if src.mouse.Valid {
				v = fn(src)
			}
			return v
		}
	}
	return []formatVariable{
		{"mouse_absolute_x", event(func(src *formatSource) format.Value { return format.Number(src.mouse.X) })},
		{"mouse_absolute_y", event(func(src *formatSource) format.Value { return format.Number(src.mouse.Y) })},
		{"mouse_hyperlink", func(src *formatSource) format.Value {
			return src.mouseText(func(m mouseText, x, y int) string { return m.hyperlinkAt(x, y) },
				func(p *pane, x, y int) string { return format.Hyperlink(p.base.Grid, x, y, p.view.Shown.Links) })
		}},
		{"mouse_line", func(src *formatSource) format.Value {
			return src.mouseText(func(m mouseText, _, y int) string { return m.lineAt(y) },
				func(p *pane, _, y int) string { return format.Line(p.base.Grid, y) })
		}},
		{"mouse_pane", event(func(src *formatSource) (v format.Value) {
			if _, _, p := src.srv.mousePane(&src.mouse); p != nil {
				v = p.idText()
			}
			return v
		})},
		{"mouse_status_line", func(src *formatSource) (v format.Value) {
			if _, y, _, ok := src.mouseStatus(); ok {
				v = format.Number(y)
			}
			return v
		}},
		{"mouse_status_range", (*formatSource).mouseStatusRange},
		{"mouse_word", func(src *formatSource) format.Value {
			return src.mouseText(func(m mouseText, x, y int) string { return m.wordAt(x, y) },
				func(p *pane, x, y int) string {
					return format.Word(p.base.Grid, x, y, p.srv().sessionOptions.Text("word-separators"))
				})
		}},
		{"mouse_x", mouseAxis(func(x, _ int) int { return x })},
		{"mouse_y", mouseAxis(func(_, y int) int { return y })},
	}
}
