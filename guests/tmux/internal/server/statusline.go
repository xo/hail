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
	"strconv"
	"time"

	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/formatdraw"
	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/screen"
	"github.com/xo/hail/guests/tmux/internal/style"
)

// maxStatusLines is the most lines that the option status gives.
const maxStatusLines = 5

// statusCache holds the options of a session that say where its status lines
// are.
type statusCache struct {
	lines int
	// at is 0 for the top, 1 for the bottom and -1 for no status line.
	at int
	// sideAt is 0 for the left, 1 for the right and -1 for no side status
	// line.
	sideAt    int
	sideWidth int
}

// statusLine is the status line of a client.
type statusLine struct {
	// own is the screen of the status line itself. active is the screen that
	// the terminal shows: own, or another one while a message or a prompt is
	// there. shown counts these.
	own, active *screen.Screen
	shown       int

	timer *timer
	look  grid.Cell
	lines [maxStatusLines]statusRow

	// promptX is the column of the cursor of the prompt.
	promptX int

	// messageTimer ends the message. ignoreKeys stays from one message to the
	// next that has no delay, as in C tmux.
	messageTimer *timer
	ignoreKeys   bool
}

// statusRow is one line of a status line, as it was drawn last.
type statusRow struct {
	drawn  bool
	text   string
	ranges style.Ranges
}

// sideStatus is the side status line of a client.
type sideStatus struct {
	screen *screen.Screen
	look   grid.Cell
	// line is the column of the line that separates it from the window, or -1.
	line int
	statusRow
}

// initStatus makes the screens of the status lines.
func (c *client) initStatus() {
	width, _ := c.tty.size()
	c.status.own = c.srv.screens.New(width, 1, 0)
	c.status.active = c.status.own
	c.sideStatus.screen = c.srv.screens.New(1, 1, 0)
	c.sideStatus.line = -1
}

// stopStatusTimers stops the timers of a client that ends and frees its
// screens.
func (c *client) stopStatusTimers() {
	sl := &c.status
	sl.timer.stop()
	sl.messageTimer.stop()
	if sl.active != sl.own {
		sl.active.Free()
	}
	sl.own.Free()
	c.sideStatus.screen.Free()
	sl.own, sl.active, c.sideStatus.screen = nil, nil, nil
}

// statusTick draws the status line again, and once more after the time of the
// option status-interval.
func (c *client) statusTick() {
	if c.session == nil {
		return
	}
	if c.message == nil && c.prompt == nil {
		c.redrawStatusLater()
	}
	c.status.timer.stop()
	if n := c.session.options.Number("status-interval"); n != 0 {
		c.status.timer = c.srv.after(time.Duration(n)*time.Second, c.statusTick)
	}
}

func (c *client) startStatusTimer() {
	c.status.timer.stop()
	if c.session != nil &&
		(c.session.options.Number("status") != 0 || c.session.options.Number("side-status") != 0) {
		c.statusTick()
	}
}

func (ses *session) updateStatusCache() {
	o, st := ses.options, &ses.status
	st.lines = int(o.Number("status"))
	switch {
	case st.lines == 0:
		st.at = -1
	case o.Number("status-position") == 0:
		st.at = 0
	default:
		st.at = 1
	}
	st.sideAt = int(o.Number("side-status")) - 1
	st.sideWidth = int(o.Number("side-status-width"))
}

// statusAt returns the row of the terminal at which the status line starts, or
// -1 when there is none.
func (c *client) statusAt() int {
	if c.session == nil || c.flags&(clientStatusOff|clientControl) != 0 {
		return -1
	}
	if at := c.session.status.at; at != 1 {
		return at
	}
	_, height := c.tty.size()
	return height - c.statusLines()
}

// statusLines returns how many rows the status line has.
func (c *client) statusLines() int {
	if c.flags&(clientStatusOff|clientControl) != 0 {
		return 0
	}
	if c.session == nil {
		return int(c.srv.sessionOptions.Number("status"))
	}
	return c.session.status.lines
}

// sideStatusWidth returns how many columns the side status line has.
func (c *client) sideStatusWidth() int {
	if c.flags&(clientSideStatusOff|clientControl) != 0 || c.session == nil || c.session.status.sideAt == -1 {
		return 0
	}
	return c.session.status.sideWidth
}

// sideStatusAt returns the column at which the side status line starts, or -1
// when there is none.
func (c *client) sideStatusAt() int {
	n := c.sideStatusWidth()
	if n == 0 {
		return -1
	}
	if c.session.status.sideAt == 0 {
		return 0
	}
	width, _ := c.tty.size()
	return width - n
}

// sideStatusRows returns how many rows the side status line has.
func (c *client) sideStatusRows() int {
	if c.sideStatusWidth() == 0 {
		return 0
	}
	_, height := c.tty.size()
	return max(height-c.statusLines(), 0)
}

// messageLine returns the line of the status line on which a message or a
// prompt is.
func (c *client) messageLine() int {
	n := c.statusLines()
	if n == 0 {
		return 0
	}
	return min(int(c.session.options.Number("message-line")), n-1)
}

func (c *client) statusRange(x, y int) (style.Range, bool) {
	if y < 0 || y >= maxStatusLines {
		return style.Range{}, false
	}
	return c.status.lines[y].ranges.At(x)
}

// pushStatus gives a message or a prompt a screen of its own.
func (c *client) pushStatus() {
	sl := &c.status
	if sl.active == sl.own {
		width, _ := c.tty.size()
		sl.active = c.srv.screens.New(width, c.statusLines(), 0)
	}
	sl.shown++
}

// popStatus brings the status line back after the last message or prompt.
func (c *client) popStatus() {
	sl := &c.status
	if sl.shown--; sl.shown == 0 {
		sl.active.Free()
		sl.active = sl.own
	}
}

// makeStatusLine draws the message, the prompt or the status line on the screen
// status.active. It reports whether the terminal has to show it again.
func (c *client) makeStatusLine() bool {
	switch {
	case c.message != nil:
		return c.drawMessage()
	case c.prompt != nil:
		return c.drawPrompt()
	}
	return c.drawStatusLine()
}

// statusFormats returns the formats of a status line.
func (c *client) statusFormats() *formats {
	f := formatStatus
	if c.flags&clientStatusForce != 0 {
		f |= formatForce
	}
	ft := c.srv.newFormats(c, nil, f)
	ft.defaults(c, nil, nil, nil)
	return ft
}

func (c *client) drawStatusLine() bool {
	sl, o := &c.status, c.session.options
	lines := c.statusLines()
	width, height := c.tty.size()
	if height == 0 || lines == 0 {
		return true
	}
	ft := c.statusFormats()
	base := o.StyleCell("status-style", ft.expand)
	if n := colour.Colour(o.Number("status-fg")); !n.IsDefault() { //nolint:gosec // the option is a colour
		base.FG = n
	}
	if n := colour.Colour(o.Number("status-bg")); !n.IsDefault() { //nolint:gosec // the option is a colour
		base.BG = n
	}
	force, changed := false, false
	if !base.Equal(&sl.look) {
		force = true
		sl.look = base
	}
	if sl.own.SX() != width || sl.own.SY() != lines {
		sl.own.Resize(width, lines, false)
		force = true
	}
	w := screen.NewWriter(sl.own)
	defer w.Stop()
	clearRow := func(y int) {
		w.MoveCursor(0, y, false)
		for range width {
			w.PutByte(&base, ' ')
		}
		w.MoveCursor(0, y, false)
	}
	list := o.Get("status-format")
	for y := range min(lines, maxStatusLines) {
		row := &sl.lines[y]
		v, ok := list.Item(strconv.Itoa(y))
		if !ok {
			// The row keeps its ranges, as in C tmux.
			clearRow(y)
			continue
		}
		text := ft.expandTime(v.Text)
		if !force && row.drawn && text == row.text {
			continue
		}
		changed = true
		clearRow(y)
		*row = statusRow{drawn: true, text: text, ranges: formatdraw.Draw(w, &base, width, text, 0)}
	}
	return force || changed
}

// sideStatusLine returns the column of the side status line that has the line
// next to the window, or -1.
func (c *client) sideStatusLine() int {
	switch n := c.sideStatusWidth(); {
	case n < 2:
		return -1
	case c.session.status.sideAt == 0:
		return n - 1
	}
	return 0
}

func (c *client) sideStatusRange(x, y int) (style.Range, bool) {
	if c.sideStatusLine() == 0 {
		if x == 0 {
			return style.Range{}, false
		}
		x--
	}
	return c.sideStatus.ranges.AtRow(x, y)
}

// makeSideStatus draws the side status line. It reports whether the terminal
// has to show it again.
func (c *client) makeSideStatus() bool {
	ss := &c.sideStatus
	width, rows := c.sideStatusWidth(), c.sideStatusRows()
	if width == 0 || rows == 0 {
		return false
	}
	o, ft := c.session.options, c.statusFormats()
	base := o.StyleCell("side-status-style", ft.expand)
	force := false
	if !base.Equal(&ss.look) {
		force = true
		ss.look = base
	}
	if ss.screen.SX() != width || ss.screen.SY() != rows {
		ss.screen.Resize(width, rows, false)
		force = true
	}
	line := c.sideStatusLine()
	if line != ss.line {
		force = true
		ss.line = line
	}
	text := ft.expandTime(o.Text("side-status-format"))
	if !force && ss.drawn && text == ss.text {
		return false
	}
	w := screen.NewWriter(ss.screen)
	defer w.Stop()
	w.MoveCursor(0, 0, false)
	for range width * rows {
		w.PutByte(&base, ' ')
	}
	area := formatdraw.Area{Width: width, Height: rows}
	if line != -1 {
		border := base
		border.Attr |= grid.AttrCharset
		for y := range rows {
			w.MoveCursor(line, y, false)
			w.PutByte(&border, 'x')
		}
		area.Width--
		if line == 0 {
			area.X = 1
		}
	}
	w.MoveCursor(0, 0, false)
	_, ranges := formatdraw.DrawLines(w, &base, area, text, 0)
	ss.statusRow = statusRow{drawn: true, text: text, ranges: ranges}
	return true
}
