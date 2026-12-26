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

// This file translates struct tty_ctx of tmux.h, and what screen-write.c of
// tmux asks of the pane and its window (D107).

package screen

import (
	"time"

	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/grid"
)

// Op says what a [Command] draws.
type Op uint8

// The commands, with the function of tty.c that draws each one. The text says
// which fields it uses besides those of every command.
const (
	// OpSyncStart is the first command of a [Writer]. With Sync, the terminal
	// starts a synchronized update (tty_cmd_syncstart).
	OpSyncStart Op = iota
	// OpCell draws Cell at the cursor. With Invalidate, the terminal moves
	// its cursor before and after the cell, because its idea of the width can
	// differ (tty_cmd_cell).
	OpCell
	// OpCells draws Text in the style of Cell. Wrapped says that the text
	// goes on from the line before (tty_cmd_cells).
	OpCells
	// OpRedrawLine draws N cells of the screen from the cursor
	// (tty_cmd_redrawline).
	OpRedrawLine
	// OpInsertCharacter inserts N columns at the cursor
	// (tty_cmd_insertcharacter).
	OpInsertCharacter
	// OpDeleteCharacter removes N columns at the cursor
	// (tty_cmd_deletecharacter).
	OpDeleteCharacter
	// OpClearCharacter erases N columns from the cursor
	// (tty_cmd_clearcharacter).
	OpClearCharacter
	// OpInsertLine inserts N lines at the cursor in the scroll region
	// (tty_cmd_insertline).
	OpInsertLine
	// OpDeleteLine removes N lines at the cursor in the scroll region
	// (tty_cmd_deleteline).
	OpDeleteLine
	// OpReverseIndex moves the scroll region down by one line
	// (tty_cmd_reverseindex).
	OpReverseIndex
	// OpScrollUp and OpScrollDown move the scroll region by N lines
	// (tty_cmd_scrollup and tty_cmd_scrolldown).
	OpScrollUp
	OpScrollDown
	// OpClearEndOfScreen, OpClearStartOfScreen and OpClearScreen erase the
	// screen from the cursor, up to the cursor, or all of it
	// (tty_cmd_clearendofscreen and the others).
	OpClearEndOfScreen
	OpClearStartOfScreen
	OpClearScreen
	// OpAlignmentTest fills the screen with the letter E
	// (tty_cmd_alignmenttest).
	OpAlignmentTest
	// OpSetSelection sets the clipboard Clipboard of the terminal to Text
	// (tty_cmd_setselection).
	OpSetSelection
	// OpRawString sends Text as it is (tty_cmd_rawstring).
	OpRawString
)

// Command is one change that a client draws. The Writer changes the screen
// first and then sends the command, so the cursor and the region here are not
// those of the screen. The Command, its Cell and its Text are good only until
// Draw returns.
type Command struct {
	Op Op
	// Sync asks for a synchronized update, because the cursor moves.
	Sync bool
	// Wrapped, Invalidate and Obscured are flags of the Op. Obscured says that
	// a menu or another pane covers a part of the pane.
	Wrapped, Invalidate, Obscured bool
	// InvisiblePanes says that a client gets the command when its session has
	// the window, even if it shows another one.
	InvisiblePanes bool

	// Screen is the screen after the change.
	Screen *Screen
	// SX and SY are the size of the screen.
	SX, SY int
	// X and Y are the place of the cursor, and Upper and Lower the scroll
	// region.
	X, Y, Upper, Lower int
	// N is a number of columns or lines.
	N int
	// Background is the colour of an erased cell.
	Background colour.Colour
	Cell       *grid.Cell
	Text       []byte
	Clipboard  string

	// Style is how the pane changes the colours of a cell. The hyperlinks are
	// in Screen.Links.
	Style Style

	host Host
	// collect makes Redraw collect the lines and not ask for a redraw.
	collect bool
}

// Redraw is for a client that cannot draw the command, such as a scroll in a
// terminal without a scroll region. The n lines from y are then drawn again
// later (redraw_cb).
func (c *Command) Redraw(y, n int) {
	switch {
	case c.collect:
		c.Screen.collectRedraw(0, y, c.SX, n)
	case c.host != nil:
		c.host.Damage(0, y, c.SX, n)
	}
}

// Style is how a pane changes the colours of its cells.
type Style struct {
	// FG and BG are the default colours.
	FG, BG  colour.Colour
	Palette *colour.Palette
	// Dim takes light from the colours, by a percentage.
	Dim int
}

// Span is N columns from X.
type Span struct{ X, N int }

// Timer is a timer of a pane.
type Timer uint8

// The timers of a pane.
const (
	// TimerBatch ends the time in which the output of a program is held back.
	TimerBatch Timer = iota
	// TimerSync ends a synchronized update that the program does not end.
	TimerSync
)

// Output draws on the clients.
type Output interface {
	// Draw sends the command to each client that shows the pane (tty_write
	// with screen_write_set_client_cb). The command reads the screen, so the
	// client draws it before Draw returns.
	Draw(c *Command)
	// Style returns the colours of the pane (tty_default_colours).
	Style() Style
	// Visible returns the parts of the n columns from x in the row y that no
	// other pane and no menu covers and that are in the window, from left to
	// right (window_visible_ranges). The columns and the row count from the
	// top left of the pane. The result is good until the next call.
	Visible(x, y, n int) []Span
}

// Redrawer keeps what must be drawn again later. The rows and the columns count
// from the top left of the pane. A part outside the window has no effect.
type Redrawer interface {
	// AwaitsRedraw reports whether the server draws the whole pane later, so
	// that a command has no use (PANE_REDRAW and PANE_DROP).
	AwaitsRedraw() bool
	// Redraw asks for a redraw of the whole pane (PANE_REDRAW).
	Redraw()
	// RedrawScrollbar draws the scrollbar later, if there is one
	// (window_pane_scrollbar_redraw).
	RedrawScrollbar()
	// Damage draws an area later (redraw_damage_window).
	Damage(x, y, sx, sy int)
	// DamageScroll is Damage for an area with images that scrolls
	// (redraw_damage_scroll).
	DamageScroll(x, y, sx, sy int)
	// IsDamaged reports whether the window has an area to draw later.
	IsDamaged() bool
}

// Place answers questions about the pane in its window.
type Place interface {
	// IsActive reports whether the pane is the active one of its window.
	IsActive() bool
	// IsObscured reports whether a menu or a floating pane covers a part of
	// the pane, or a part of it is outside the window
	// (screen_write_pane_is_obscured). A Writer asks once.
	IsObscured() bool
	// HasPrompt reports whether a prompt shows in the pane.
	HasPrompt() bool
	// HasScrollbarOverlay reports whether a scrollbar covers cells of the
	// pane (window_pane_scrollbar_overlay_visible).
	HasScrollbarOverlay() bool
	// ScrollOnClear and AlternateScreen return the options of the pane with
	// these names.
	ScrollOnClear() bool
	AlternateScreen() bool
}

// Host is the server, as a [Pane] and its writers see it.
type Host interface {
	Output
	Redrawer
	Place

	// CursorMoved says that the cursor of a screen of the pane moved. The
	// server moves the view of the clients (tty_update_window_offset) 10 ms
	// after the first call.
	CursorMoved()
	// AlternateChanged says that the alternate screen went on or off. The
	// server fixes the sizes of the panes (layout_fix_panes) and draws the
	// borders again. Before that, when it went on, it drops the resizes that
	// wait. After it, when there were some or there are new ones, it sends
	// the size to the program.
	AlternateChanged(on bool)

	// StartTimer calls [Pane.Expire] after d. When the timer runs already, it
	// starts again.
	StartTimer(t Timer, d time.Duration)
	StopTimer(t Timer)
}

// Images is what a [Writer] asks of the images of a grid, besides what the grid
// does. The value of Grid.Images has these methods too. All coordinates count
// from the start of the history.
type Images interface {
	grid.Images
	// HasImages reports whether the grid has an image
	// (image_grid_has_images).
	HasImages() bool
	// AreaHasImages reports whether an image is in an area
	// (image_grid_area_has_images).
	AreaHasImages(x, y, sx, sy int) bool
	// MarkScroll gets the images ready for a scroll of the lines from upper to
	// lower. It reports whether the area must be drawn again and cannot scroll
	// (image_grid_mark_scroll).
	MarkScroll(upper, lower int) bool
}
