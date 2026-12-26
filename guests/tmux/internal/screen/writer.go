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

// This file translates screen-write.c of tmux (D107).

package screen

import (
	"github.com/xo/hail/guests/tmux/internal/char"
	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/grid"
)

// Writer writes to a screen. The caller makes one, calls its methods, and then
// calls Stop. Between two writers of a screen, the caller can use the screen
// itself.
//
// Most methods take the background of the cells that they erase. A count of 0
// means 1, as in an escape sequence.
//
// [Writer.Add] and [Writer.AddText] keep the text until another method needs
// it. Before any other method, the caller calls [Writer.End].
type Writer struct {
	// Input says that the writer writes the output of the program in the
	// pane. The changes can then wait for a short time, and they remove the
	// images under them (SCREEN_WRITE_INPUT).
	Input bool

	s *Screen
	// pane and host are nil when no pane shows the screen.
	pane *Pane
	host Host

	// text is the item that Add makes. Its characters are in the pendingLine.
	text item
	cmd  Command

	// started says that OpSyncStart was sent.
	started bool
	// collectRedraws makes the redraws of a scroll wait too.
	collectRedraws   bool
	checked, covered bool
}

// NewWriter returns a writer to a screen that no pane shows
// (screen_write_start). [Pane.Writer] returns one to a screen of a pane.
func NewWriter(s *Screen) *Writer {
	if s.pending.lines == nil {
		s.makePending()
	}
	return &Writer{s: s}
}

// Screen returns the screen of the writer.
func (w *Writer) Screen() *Screen { return w.s }

// Pane returns the pane of the writer, or nil.
func (w *Writer) Pane() *Pane { return w.pane }

// Stop sends the changes, or leaves them in the pane for later.
func (w *Writer) Stop() {
	w.End()
	w.flush(false)
	if w.pane == nil || !w.Input || w.s.Mode&ModeSync != 0 {
		return
	}
	if !w.pane.canBatch() {
		w.pane.FlushBatch()
		return
	}
	if !w.pane.batching {
		w.pane.flushPending()
	}
	w.pane.startBatch()
}

// Flush sends the changes before something that cannot wait.
func (w *Writer) Flush() {
	w.End()
	w.flush(false)
	if w.pane != nil {
		w.pane.FlushBatch()
	}
}

// isObscured asks the host once.
func (w *Writer) isObscured() bool {
	if !w.checked {
		w.checked = true
		w.covered = w.pane != nil && w.host.IsObscured()
	}
	return w.covered
}

// start sends OpSyncStart before the first command. With moves, the commands
// after it move the cursor of the terminal.
func (w *Writer) start(moves bool) {
	if w.pane == nil || w.started {
		return
	}
	w.started = true
	c := w.fill(OpSyncStart)
	// The cursor of another pane, or of a mode, always moves.
	c.Sync = moves || !w.host.IsActive() || w.pane.Shown != w.pane.Base
	w.host.Draw(c)
}

func (w *Writer) fill(op Op) *Command {
	s := w.s
	w.cmd = Command{
		Op: op, Screen: s, SX: s.SX(), SY: s.SY(), X: s.X, Y: s.Y, Upper: s.Upper, Lower: s.Lower,
		Style: w.host.Style(), host: w.host,
	}
	return &w.cmd
}

// command returns a command at the cursor, after a call of start. With
// obscured, it says whether something covers the pane. The result is good until
// the next call. Without a pane, nobody draws it.
func (w *Writer) command(op Op, moves, obscured bool) *Command {
	if w.pane == nil {
		w.cmd = Command{Screen: w.s}
		return &w.cmd
	}
	w.start(moves)
	c := w.fill(op)
	c.Obscured = obscured && w.isObscured()
	return c
}

func (w *Writer) draw(c *Command) {
	if w.pane != nil {
		w.host.Draw(c)
	}
}

// shouldDraw reports whether a client can draw an area now. When the changes
// wait, it makes the client draw the area later.
func (w *Writer) shouldDraw(x, y, nx, ny int) bool {
	if w.pane != nil && w.host.AwaitsRedraw() {
		return false
	}
	if w.keepPending() {
		if w.pane != nil {
			w.s.collectRedraw(x, y, nx, ny)
		}
		return false
	}
	return true
}

func (w *Writer) shouldDrawLines(y, n int) bool {
	return w.shouldDraw(0, y, w.s.SX(), n)
}

// drawLines sends the command for a change of the rows from y. When something
// covers the pane, it draws every cell again.
func (w *Writer) drawLines(c *Command, y, n int) {
	if !w.shouldDrawLines(y, n) {
		return
	}
	if c.Obscured {
		w.redrawPane(c)
		return
	}
	w.draw(c)
}

// drawLine is drawLines for a change of the row of the cursor.
func (w *Writer) drawLine(c *Command) {
	if !w.shouldDrawLines(w.s.Y, 1) {
		return
	}
	if c.Obscured {
		w.redrawLine(c, w.s.Y)
		return
	}
	w.draw(c)
}

// isSingle reports whether c is one printable character of ASCII.
func isSingle(c *grid.Cell) bool {
	b := c.Data.Bytes[0]
	return c.Data.Width == 1 && c.Data.Size == 1 && b >= 0x20 && b != 0x7f &&
		c.Flags&(grid.FlagCleared|grid.FlagPadding|grid.FlagTab) == 0
}

// redrawLine draws the visible cells of a row.
func (w *Writer) redrawLine(c *Command, y int) {
	if w.pane == nil {
		return
	}
	for _, r := range w.host.Visible(0, y, w.s.SX()) {
		c.X, c.Y, c.N = r.X, y, r.N
		c.Op = OpRedrawLine
		if r.N == 1 {
			if cell := w.s.Grid.View().Cell(r.X, y); isSingle(&cell) {
				if cell.Flags&grid.FlagSelected != 0 {
					cell, _ = w.s.SelectedCell(&cell)
				}
				c.Op, c.Cell = OpCell, &cell
			}
		}
		w.host.Draw(c)
	}
}

func (w *Writer) redrawPane(c *Command) {
	for y := range w.s.SY() {
		w.redrawLine(c, y)
	}
}

// setCursor moves the cursor. A value of -1 keeps the column or the row.
func (w *Writer) setCursor(x, y int) {
	s := w.s
	if x == s.X && y == s.Y {
		return
	}
	// A negative number counts as a large one, as in C tmux.
	if x != -1 {
		if x < 0 || x > s.SX() {
			x = s.SX() - 1
		}
		s.X = x
	}
	if y != -1 {
		if y < 0 || y > s.SY()-1 {
			y = s.SY() - 1
		}
		s.Y = y
	}
	if w.pane != nil {
		w.host.CursorMoved()
	}
}

// Reset sets the screen back after the sequence RIS.
func (w *Writer) Reset() {
	w.Flush()
	w.s.ResetTabs()
	w.SetScrollRegion(0, w.s.SY()-1)
	w.s.resetMode(0)
	w.ClearScreen(colour.Default)
	w.setCursor(0, 0)
}

// SetMode sets modes.
func (w *Writer) SetMode(m Mode) { w.s.Mode |= m }

// ClearMode clears modes.
func (w *Writer) ClearMode(m Mode) { w.s.Mode &^= m }

// EndSync ends the synchronized update of the pane. Without a pane it does
// nothing.
func (w *Writer) EndSync() {
	if w.pane == nil {
		return
	}
	if w.pane.Base.Mode&ModeSync != 0 {
		w.flush(false)
	}
	w.pane.StopSync()
}

// CursorUp moves the cursor up by n rows, and not out of the scroll region.
func (w *Writer) CursorUp(n int) {
	x, y := w.s.X, w.s.Y
	n = max(n, 1)
	if y < w.s.Upper {
		n = min(n, y)
	} else {
		n = min(n, y-w.s.Upper)
	}
	if x == w.s.SX() {
		x--
	}
	w.setCursor(x, y-n)
}

// CursorDown moves the cursor down by n rows, and not out of the scroll region.
func (w *Writer) CursorDown(n int) {
	x, y := w.s.X, w.s.Y
	n = max(n, 1)
	if y > w.s.Lower {
		n = min(n, w.s.SY()-1-y)
	} else {
		n = min(n, w.s.Lower-y)
	}
	if x == w.s.SX() {
		x--
	}
	w.setCursor(x, y+n)
}

// CursorRight moves the cursor right by n columns.
func (w *Writer) CursorRight(n int) {
	w.setCursor(min(w.s.X+max(n, 1), w.s.SX()-1), w.s.Y)
}

// CursorLeft moves the cursor left by n columns.
func (w *Writer) CursorLeft(n int) {
	w.setCursor(max(w.s.X-max(n, 1), 0), w.s.Y)
}

// Backspace moves the cursor left, and from the first column to the end of the
// line before when that line is wrapped.
func (w *Writer) Backspace() {
	x, y := w.s.X, w.s.Y
	switch {
	case x > 0:
		x--
	case y == 0:
		return
	default:
		if w.line(y-1).Flags&grid.LineWrapped != 0 {
			x, y = w.s.SX()-1, y-1
		}
	}
	w.setCursor(x, y)
}

// line returns a row of the screen.
func (w *Writer) line(y int) *grid.Line {
	return w.s.Grid.Line(w.s.Grid.HSize + y)
}

// AlignmentTest fills the screen with the letter E.
func (w *Writer) AlignmentTest() {
	s := w.s
	sx, sy := s.SX(), s.SY()
	w.damageImages(0, 0, sx, sy)

	c := grid.DefaultCell()
	c.Data = char.OneByte('E')
	for y := range sy {
		for x := range sx {
			s.Grid.View().SetCell(x, y, &c)
		}
	}
	w.setCursor(0, 0)
	s.Upper, s.Lower = 0, sy-1

	// The last line stays, as in C tmux.
	s.clearItems(0, sy-1)
	w.drawLines(w.command(OpAlignmentTest, true, true), 0, sy)
}

// clearPadding turns the character that covers the column x of the row of the
// cursor into spaces, when it starts before x. It reports whether there was
// one.
func (w *Writer) clearPadding(x int) bool {
	s, v := w.s, w.s.Grid.View()
	if x >= s.SX() {
		return false
	}
	c := v.Cell(x, s.Y)
	if c.Flags&grid.FlagPadding == 0 {
		return false
	}
	for x > 0 && c.Flags&grid.FlagPadding != 0 {
		x--
		c = v.Cell(x, s.Y)
	}

	// The spaces of a tab keep its look.
	tab := c.Flags&grid.FlagTab != 0
	blank := c
	blank.Flags &^= grid.FlagTab
	blank.Data = char.OneByte(' ')
	for {
		if tab {
			v.SetCell(x, s.Y, &blank)
		} else {
			w.clearCell(x, s.Y)
		}
		if x++; x == s.SX() {
			return true
		}
		if c = v.Cell(x, s.Y); c.Flags&grid.FlagPadding == 0 {
			return true
		}
	}
}

// clearCell erases a cell that was a part of a character, and keeps its
// background.
func (w *Writer) clearCell(x, y int) {
	v := w.s.Grid.View()
	c := grid.DefaultCell()
	c.BG = v.Cell(x, y).BG
	w.damageImages(x, y, 1, 1)
	v.SetCell(x, y, &c)
}

// columns limits a count to the columns from the cursor. The result is 0 after
// the last column.
func (w *Writer) columns(n int) int {
	return min(max(n, 1), w.s.SX()-w.s.X)
}

// InsertCharacter inserts n empty columns at the cursor.
func (w *Writer) InsertCharacter(n int, bg colour.Colour) {
	s := w.s
	if n = w.columns(n); n <= 0 {
		return
	}
	w.start(false)
	w.redrawImages(0, s.Y, s.SX(), 1)
	w.clearPadding(s.X)
	w.clearPadding(s.SX() - n)
	s.Grid.View().InsertCells(s.X, s.Y, n, bg)
	w.changedCells(OpInsertCharacter, n, bg)
}

// DeleteCharacter removes n columns at the cursor.
func (w *Writer) DeleteCharacter(n int, bg colour.Colour) {
	s := w.s
	if n = w.columns(n); n <= 0 {
		return
	}
	w.start(false)
	w.redrawImages(0, s.Y, s.SX(), 1)
	w.clearPadding(s.X)
	w.clearPadding(s.X + n)
	s.Grid.View().DeleteCells(s.X, s.Y, n, bg)
	w.changedCells(OpDeleteCharacter, n, bg)
}

// ClearCharacter erases n columns from the cursor.
func (w *Writer) ClearCharacter(n int, bg colour.Colour) {
	s := w.s
	if n = w.columns(n); n <= 0 {
		return
	}
	w.start(false)
	w.redrawImages(s.X, s.Y, n, 1)
	w.clearPadding(s.X)
	w.clearPadding(s.X + n)
	s.Grid.View().Clear(s.X, s.Y, n, 1, bg)
	w.changedCells(OpClearCharacter, n, bg)
}

// changedCells sends the command for a change of n columns at the cursor.
func (w *Writer) changedCells(op Op, n int, bg colour.Colour) {
	w.flush(false)
	c := w.command(op, false, true)
	c.N, c.Background = n, bg
	w.drawLine(c)
}

// InsertLine inserts n empty lines at the cursor, when it is in the scroll
// region.
func (w *Writer) InsertLine(n int, bg colour.Colour) {
	w.changeLines(scrollInsert, n, bg)
}

// DeleteLine removes n lines at the cursor, when it is in the scroll region.
func (w *Writer) DeleteLine(n int, bg colour.Colour) {
	w.changeLines(scrollDelete, n, bg)
}

func (w *Writer) changeLines(kind scrollKind, n int, bg colour.Colour) {
	s := w.s
	if s.Y < s.Upper || s.Y > s.Lower {
		return
	}
	left := s.Lower + 1 - s.Y
	n = min(max(n, 1), left)

	op := OpInsertLine
	if kind == scrollDelete {
		op = OpDeleteLine
	}
	w.command(op, true, true)
	w.redrawImages(0, s.Y, s.SX(), left)
	if kind == scrollDelete {
		s.Grid.View().DeleteLinesRegion(s.Lower, s.Y, n, bg)
	} else {
		s.Grid.View().InsertLinesRegion(s.Lower, s.Y, n, bg)
	}

	if w.collectScrollLines(kind, n, bg) {
		return
	}
	w.flush(false)
	c := w.command(op, true, true)
	c.N, c.Background = n, bg
	w.drawLines(c, s.Y, left)
}

// ClearLine erases the line of the cursor. The marks of OSC 133 stay.
func (w *Writer) ClearLine(bg colour.Colour) {
	s := w.s
	l := w.line(s.Y)
	if l.Size() == 0 && bg.IsDefault() && !hasImages(l) {
		return
	}
	w.redrawImages(0, s.Y, s.SX(), 1)

	flags, marks := l.Flags&grid.LineOSC133, l.OSC133
	s.Grid.View().Clear(0, s.Y, s.SX(), 1, bg)
	l = w.line(s.Y)
	l.Flags |= flags
	l.OSC133 = marks

	s.clearItems(s.Y, 1)
	w.text = item{}
	s.collectInsert(item{used: s.SX(), kind: itemClear, bg: bg}, s.Y, w.keepPending())
}

// ClearEndOfLine erases the line from the cursor.
func (w *Writer) ClearEndOfLine(bg colour.Colour) {
	s := w.s
	if s.X == 0 {
		w.ClearLine(bg)
		return
	}
	n := s.SX() - s.X
	if n <= 0 {
		return
	}
	if l := w.line(s.Y); s.X >= l.Size() && bg.IsDefault() {
		l.Flags &^= grid.LineWrapped
		if images := s.images(); images == nil || !images.AreaHasImages(s.X, s.Grid.HSize+s.Y, n, 1) {
			return
		}
	}
	w.redrawImages(s.X, s.Y, n, 1)
	w.clearPadding(s.X)
	s.Grid.View().Clear(s.X, s.Y, n, 1, bg)
	w.text = item{}
	s.collectInsert(item{x: s.X, used: n, kind: itemClear, bg: bg}, s.Y, w.keepPending())
}

// ClearStartOfLine erases the line up to the cursor.
func (w *Writer) ClearStartOfLine(bg colour.Colour) {
	s := w.s
	if s.X >= s.SX()-1 {
		w.ClearLine(bg)
		return
	}
	n := s.X + 1
	w.redrawImages(0, s.Y, n, 1)
	w.clearPadding(n)
	s.Grid.View().Clear(0, s.Y, n, 1, bg)
	w.text = item{}
	s.collectInsert(item{used: n, kind: itemClear, bg: bg}, s.Y, w.keepPending())
}

// MoveCursor moves the cursor. A value of -1 keeps the column or the row. With
// origin, the row counts from the scroll region in the mode ModeOrigin.
func (w *Writer) MoveCursor(x, y int, origin bool) {
	s := w.s
	if origin && y != -1 && s.Mode&ModeOrigin != 0 {
		if y < 0 || y > s.Lower-s.Upper {
			y = s.Lower
		} else {
			y += s.Upper
		}
	}
	if x != -1 && (x < 0 || x > s.SX()-1) {
		x = s.SX() - 1
	}
	if y != -1 && (y < 0 || y > s.SY()-1) {
		y = s.SY() - 1
	}
	w.setCursor(x, y)
}

// ReverseIndex moves the cursor up. At the top of the scroll region, the lines
// move down.
func (w *Writer) ReverseIndex(bg colour.Colour) {
	s := w.s
	if s.Y != s.Upper {
		if s.Y > 0 {
			w.setCursor(-1, s.Y-1)
		}
		return
	}
	w.scrollImages()
	s.Grid.View().ScrollDown(s.Upper, s.Lower, bg)
	w.flush(false)
	c := w.command(OpReverseIndex, true, true)
	c.Background = bg
	w.drawLines(c, s.Upper, s.Lower+1-s.Upper)
}

// SetScrollRegion sets the scroll region and moves the cursor to the top left.
// A region of one line has no effect.
func (w *Writer) SetScrollRegion(upper, lower int) {
	last := w.s.SY() - 1
	// A negative number counts as a large one, as in C tmux.
	if upper < 0 || upper > last {
		upper = last
	}
	if lower < 0 || lower > last {
		lower = last
	}
	if upper >= lower {
		return
	}
	w.flush(false)
	w.setCursor(0, 0)
	w.s.Upper, w.s.Lower = upper, lower
}

// Linefeed moves the cursor down. At the end of the scroll region, the lines
// move up. wrapped says that the text goes on in the next line.
func (w *Writer) Linefeed(wrapped bool, bg colour.Colour) {
	s := w.s
	if wrapped {
		w.line(s.Y).Flags |= grid.LineWrapped
		if w.keepPending() {
			// A client can wrap the text only when it draws both lines. A
			// scroll adds the second one itself.
			w.flush(true)
			n := 2
			if s.Y == s.Lower {
				n = 1
			}
			w.shouldDrawLines(s.Y, n)
		}
	}
	w.flushScrollOf(bg)
	if s.Y != s.Lower {
		if s.Y < s.SY()-1 {
			w.setCursor(-1, s.Y+1)
		}
		return
	}
	w.scrollImages()
	s.Grid.View().ScrollUp(s.Upper, s.Lower, bg)
	w.collectScrollUp(bg)
}

// flushScrollOf sends the scroll that waits when it has another background.
func (w *Writer) flushScrollOf(bg colour.Colour) {
	if p := &w.s.pending; p.scrolled != 0 && p.bg != bg {
		w.flush(true)
	}
}

func (w *Writer) regionLines(n int) int {
	return min(max(n, 1), w.s.Lower+1-w.s.Upper)
}

// ScrollUp moves the lines of the scroll region up by n lines.
func (w *Writer) ScrollUp(n int, bg colour.Colour) {
	w.flushScrollOf(bg)
	w.scrollImages()
	for range w.regionLines(n) {
		w.s.Grid.View().ScrollUp(w.s.Upper, w.s.Lower, bg)
		w.collectScrollUp(bg)
	}
}

// ScrollDown moves the lines of the scroll region down by n lines.
func (w *Writer) ScrollDown(n int, bg colour.Colour) {
	s := w.s
	w.start(true)
	n = w.regionLines(n)
	w.scrollImages()
	for range n {
		s.Grid.View().ScrollDown(s.Upper, s.Lower, bg)
	}
	w.flush(false)
	c := w.command(OpScrollDown, true, true)
	c.N, c.Background = n, bg
	w.drawLines(c, s.Upper, s.Lower+1-s.Upper)
}

// CarriageReturn moves the cursor to the first column.
func (w *Writer) CarriageReturn() { w.setCursor(0, -1) }

// clearsIntoHistory reports whether the lines of an erased screen go into the
// history.
func (w *Writer) clearsIntoHistory() bool {
	return w.s.Grid.History && w.pane != nil && w.host.ScrollOnClear()
}

// ClearEndOfScreen erases the screen from the cursor.
func (w *Writer) ClearEndOfScreen(bg colour.Colour) {
	s, v := w.s, w.s.Grid.View()
	sx, sy := s.SX(), s.SY()
	below := sy - (s.Y + 1)
	w.start(true)
	if s.X < sx {
		w.redrawImages(s.X, s.Y, sx-s.X, 1)
	}
	w.redrawImages(0, s.Y+1, sx, below)

	if s.X == 0 && s.Y == 0 && w.clearsIntoHistory() {
		v.ClearHistory(bg)
	} else {
		if s.X < sx {
			w.clearPadding(s.X)
			v.Clear(s.X, s.Y, sx-s.X, 1, bg)
		}
		v.Clear(0, s.Y+1, sx, below, bg)
	}
	s.clearItems(s.Y+1, below)
	w.flush(false)

	c := w.command(OpClearEndOfScreen, true, true)
	c.Background = bg
	if !w.shouldDrawLines(s.Y, sy-s.Y) {
		return
	}
	if !c.Obscured {
		w.draw(c)
		return
	}
	if s.X < sx {
		w.collectClear(s.X, s.Y, sx-s.X, bg)
	}
	for y := s.Y + 1; y < sy; y++ {
		w.collectClear(0, y, sx, bg)
	}
}

// ClearStartOfScreen erases the screen up to the cursor.
func (w *Writer) ClearStartOfScreen(bg colour.Colour) {
	s, v := w.s, w.s.Grid.View()
	sx := s.SX()
	w.start(true)
	w.redrawImages(0, 0, sx, s.Y)
	w.redrawImages(0, s.Y, s.X+1, 1)

	if s.Y > 0 {
		v.Clear(0, 0, sx, s.Y, bg)
	}
	n := min(s.X+1, sx)
	if s.X < sx {
		w.clearPadding(s.X + 1)
	}
	v.Clear(0, s.Y, n, 1, bg)
	s.clearItems(0, s.Y)
	w.flush(false)

	c := w.command(OpClearStartOfScreen, true, true)
	c.Background = bg
	if !w.shouldDrawLines(0, s.Y+1) {
		return
	}
	if !c.Obscured {
		w.draw(c)
		return
	}
	for y := range s.Y {
		w.collectClear(0, y, sx, bg)
	}
	w.collectClear(0, s.Y, n, bg)
}

// ClearScreen erases the whole screen.
func (w *Writer) ClearScreen(bg colour.Colour) {
	s := w.s
	sx, sy := s.SX(), s.SY()
	c := w.command(OpClearScreen, true, true)
	c.Background = bg
	w.redrawImages(0, 0, sx, sy)

	if w.clearsIntoHistory() {
		s.Grid.View().ClearHistory(bg)
	} else {
		s.freeImages(s.Grid.HSize, s.Grid.Rows())
		s.Grid.View().Clear(0, 0, sx, sy, bg)
	}
	s.clearItems(0, sy)

	if !w.shouldDrawLines(0, sy) {
		return
	}
	if !c.Obscured {
		w.draw(c)
		return
	}
	for y := range sy {
		w.collectClear(0, y, sx, bg)
	}
}

// ClearHistory removes the history.
func (w *Writer) ClearHistory() { w.s.Grid.ClearHistory() }

// FullRedraw makes the clients draw the whole pane again.
func (w *Writer) FullRedraw() {
	w.flush(false)
	w.redrawAll()
}

func (w *Writer) redrawAll() {
	w.command(OpSyncStart, true, false).Redraw(0, w.s.SY())
}

// SetSelection sets a clipboard of the terminal. The clipboard is the first
// argument of OSC 52.
func (w *Writer) SetSelection(clipboard string, text []byte) {
	c := w.command(OpSetSelection, false, false)
	c.Clipboard, c.Text = clipboard, text
	w.draw(c)
}

// RawString sends a text to the terminal as it is. With invisible, a client
// that shows another window of the session gets it too.
func (w *Writer) RawString(text []byte, invisible bool) {
	w.Flush()
	c := w.command(OpRawString, false, false)
	c.InvisiblePanes, c.Text = invisible, text
	w.draw(c)
}

// AlternateOn changes to the alternate screen, as [Screen.AlternateOn] does,
// unless the option alternate-screen of the pane is off.
func (w *Writer) AlternateOn(c *grid.Cell, cursor bool) {
	if w.pane != nil && !w.host.AlternateScreen() {
		return
	}
	w.Flush()
	if !w.s.AlternateOn(c, cursor) {
		return
	}
	if w.pane != nil {
		w.pane.syncSeen = w.s.Mode&ModeSync != 0
		w.host.AlternateChanged(true)
	}
	w.redrawAll()
}

// AlternateOff changes back from the alternate screen, as
// [Screen.AlternateOff] does, unless the option alternate-screen of the pane is
// off.
func (w *Writer) AlternateOff(c *grid.Cell, cursor bool) {
	if w.pane != nil && !w.host.AlternateScreen() {
		return
	}
	w.Flush()
	if !w.s.AlternateOff(c, cursor) {
		return
	}
	if w.pane != nil {
		w.pane.syncSeen = false
		w.host.AlternateChanged(false)
	}
	w.redrawAll()
}

// images returns the images of the screen, or nil.
func (s *Screen) images() Images {
	images, _ := s.Grid.Images.(Images)
	return images
}

func hasImages(l *grid.Line) bool { return l.Images != nil && !l.Images.Empty() }

// redrawImages draws an area again later when an image is in it
// (image_redraw_area).
func (w *Writer) redrawImages(x, y, sx, sy int) {
	if images := w.s.images(); images != nil && w.pane != nil &&
		images.AreaHasImages(x, w.s.Grid.HSize+y, sx, sy) {
		w.host.Damage(x, y, sx, sy)
	}
}

// scrollImages draws the scroll region again later when an image is in it
// (image_redraw_scroll).
func (w *Writer) scrollImages() {
	s, images := w.s, w.s.images()
	if images == nil || w.pane == nil {
		return
	}
	upper, n := s.Grid.HSize+s.Upper, s.Lower-s.Upper+1
	if !images.AreaHasImages(0, upper, s.SX(), n) {
		return
	}
	if images.MarkScroll(upper, s.Grid.HSize+s.Lower) {
		w.host.Damage(0, s.Upper, s.SX(), n)
	} else {
		w.host.DamageScroll(0, s.Upper, s.SX(), n)
	}
}

// damageImages is redrawImages for cells that change. The output of a program
// also removes the images under them (image_damage_screen).
func (w *Writer) damageImages(x, y, sx, sy int) {
	if w.s.Grid.Images == nil {
		return
	}
	w.redrawImages(x, y, sx, sy)
	if w.Input {
		w.s.Grid.Images.Overwrite(x, w.s.Grid.HSize+y, sx, sy)
	}
}
