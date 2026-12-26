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

// This file translates screen.c of tmux (D107).

// Package screen holds the screens of tmux and writes to them.
//
// A Screen is a grid with a cursor, modes, a title, a selection and the copy
// that the alternate screen hides. A Writer changes a Screen. When a Pane
// shows the screen, the Writer also sends each change as a Command to the Host
// of the pane, which is the server. It knows neither clients nor windows.
//
// The Writer collects the text and the erased areas of each line, and sends
// them together. A Pane can also hold the changes back for a short time, or
// while the program asks for that (MODE_SYNC in C tmux).
//
// One goroutine owns the screens, the panes and the writers of a server (D102).
package screen

import (
	"fmt"
	"strings"

	"github.com/xo/hail/guests/tmux/internal/char"
	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/grid"
)

// maxTitles is the largest number of titles on the stack.
const maxTitles = 10

// printLimit is the size of the buffer that [Screen.Print] has in C tmux.
const printLimit = 16384

// Shared is what the screens of one server share.
type Shared struct {
	Pool  *grid.Pool
	Links *grid.LinkPool

	// ExtendedKeysAlways says that the option extended-keys is always.
	ExtendedKeysAlways bool
	// VariationWide is the option variation-selector-always-wide.
	VariationWide bool

	// DrawText writes a text with styles at the cursor, in at most width
	// columns (format_draw). [Writer.Box] and [Writer.Menu] call it. Without
	// it, they write the text as it is.
	DrawText func(w *Writer, base *grid.Cell, width int, text string)
}

// CursorStyle is the shape of a cursor.
type CursorStyle uint8

// The shapes of a cursor.
const (
	CursorDefault CursorStyle = iota
	CursorBlock
	CursorUnderline
	CursorBar
)

// ProgressState is the state of a progress bar (OSC 9;4). Its values are the
// numbers of the escape sequence.
type ProgressState uint8

// The states of a progress bar.
const (
	ProgressHidden ProgressState = iota
	ProgressNormal
	ProgressError
	ProgressIndeterminate
	ProgressPaused
)

// Progress is a progress bar.
type Progress struct {
	State ProgressState
	// Percent is the last value that a program gave.
	Percent int
}

// Screen is a virtual screen.
type Screen struct {
	// Grid holds the lines. Its SX and SY are the size of the screen.
	Grid *grid.Grid
	// X and Y are the place of the cursor. X is one column after the last one
	// when the next character goes to the next line. After a resize without
	// reflow, it can be further out, as in C tmux.
	X, Y int

	Title string
	// Path is what the program gave with OSC 7, or empty.
	Path string

	CursorStyle, DefaultCursorStyle CursorStyle
	// CursorColour and DefaultCursorColour are [colour.None] when there is
	// none.
	CursorColour, DefaultCursorColour colour.Colour

	// Upper and Lower are the first and the last row of the scroll region.
	Upper, Lower int

	Mode, DefaultMode Mode

	// Links holds the hyperlinks of the cells.
	Links    *grid.Links
	Progress Progress

	shared *Shared

	// titles is the stack of titles with the newest one last.
	titles []string
	// tabs says for each column whether it has a tab stop.
	tabs      []bool
	selection *selection

	// saved is the grid that the alternate screen hides, or nil. savedX is -1
	// when no cursor was saved.
	saved          *grid.Grid
	savedX, savedY int
	savedCell      grid.Cell
	savedHistory   bool

	pending pending
}

// New returns a screen with a history of at most limit lines (screen_init).
func (sh *Shared) New(sx, sy, limit int) *Screen {
	s := &Screen{
		Grid:                sh.Pool.New(sx, sy, limit),
		CursorColour:        colour.None,
		DefaultCursorColour: colour.None,
		Mode:                ModeCursor,
		shared:              sh,
	}
	s.Reinit()
	return s
}

// Shared returns what s shares with the other screens.
func (s *Screen) Shared() *Shared { return s.shared }

// SX returns the number of columns.
func (s *Screen) SX() int { return s.Grid.SX }

// SY returns the number of rows.
func (s *Screen) SY() int { return s.Grid.SY }

// resetMode sets the modes of a new screen and those of keep.
func (s *Screen) resetMode(keep Mode) {
	s.Mode = ModeCursor | ModeWrap | keep
	if s.shared.ExtendedKeysAlways {
		s.Mode = s.Mode&^ModesExtendedKeys | ModeKeysExtended
	}
}

// Reinit makes the screen empty again. The history stays.
func (s *Screen) Reinit() {
	s.X, s.Y = 0, 0
	s.Upper, s.Lower = 0, s.SY()-1
	s.resetMode(s.Mode & ModeCRLF)

	if s.IsAlternate() {
		s.AlternateOff(nil, false)
	}
	s.savedX, s.savedY = -1, -1

	s.ResetTabs()
	s.Grid.FreeLines(s.Grid.HSize, s.SY())
	s.Grid.ClearLines(s.Grid.HSize, s.SY(), colour.Default)

	s.ClearSelection()
	s.titles = nil
	s.SetProgress(ProgressHidden, 0)
	s.ResetLinks()
}

// ResetLinks removes the hyperlinks.
func (s *Screen) ResetLinks() {
	if s.Links == nil {
		s.Links = s.shared.Links.NewLinks()
		return
	}
	s.Links.Reset()
}

// Free gives back what the screen has of the shared pools. The caller does not
// use the screen after that.
func (s *Screen) Free() {
	if s.saved != nil {
		s.saved.Free()
		s.saved = nil
	}
	s.Grid.Free()
	if s.Links != nil {
		s.Links.Free()
		s.Links = nil
	}
	s.pending = pending{}
	s.titles = nil
}

// ResetTabs puts a tab stop at each eighth column.
func (s *Screen) ResetTabs() {
	s.tabs = make([]bool, s.SX())
	for x := 8; x < len(s.tabs); x += 8 {
		s.tabs[x] = true
	}
}

// ClearTabs removes every tab stop.
func (s *Screen) ClearTabs() { clear(s.tabs) }

// SetTab adds a tab stop at the column x, or removes it.
func (s *Screen) SetTab(x int, on bool) {
	if x >= 0 && x < len(s.tabs) {
		s.tabs[x] = on
	}
}

// HasTab reports whether the column x has a tab stop.
func (s *Screen) HasTab(x int) bool {
	return x >= 0 && x < len(s.tabs) && s.tabs[x]
}

// SetDefaultCursor takes the options cursor-style and cursor-colour. The style
// is the number of the option.
func (s *Screen) SetDefaultCursor(style int, c colour.Colour) {
	s.DefaultCursorColour = c
	s.DefaultMode = 0
	setCursorStyle(style, &s.DefaultCursorStyle, &s.DefaultMode)
}

// SetCopyCursor takes the options copy-mode-cursor-style and
// copy-mode-cursor-colour. A nil colour means that the option is empty. The
// caller calls [Screen.SetDefaultCursor] first, with the global options of a
// window.
func (s *Screen) SetCopyCursor(style int, c *colour.Colour) {
	if c != nil {
		s.DefaultCursorColour = *c
	}
	if style == 0 {
		return
	}
	s.DefaultMode = 0
	setCursorStyle(style-1, &s.DefaultCursorStyle, &s.DefaultMode)
}

// SetCursorStyle takes the number of DECSCUSR. Another number has no effect.
func (s *Screen) SetCursorStyle(n int) {
	setCursorStyle(n, &s.CursorStyle, &s.Mode)
}

func setCursorStyle(n int, style *CursorStyle, mode *Mode) {
	if n < 0 || n > 6 {
		return
	}
	if n == 0 {
		*style = CursorDefault
		return
	}
	*style = CursorStyle((n + 1) / 2)
	if n%2 != 0 {
		*mode |= ModeCursorBlinking
	} else {
		*mode &^= ModeCursorBlinking
	}
}

// cleanName returns name in a form that a terminal can show. It reports false
// when name is not UTF-8.
func cleanName(name string, untrusted bool) (string, bool) {
	if !char.Valid(name) {
		return "", false
	}
	if untrusted {
		// A format would run this as a command.
		name = strings.ReplaceAll(name, "#(", "_(")
	}
	return char.Escape(name, char.VisOctal|char.VisCStyle|char.VisTab|char.VisNewline|char.VisNoSlash), true
}

// SetTitle sets the title. A title that is not from the user is untrusted, and
// cannot run a command. It reports false when the title is not UTF-8.
func (s *Screen) SetTitle(title string, untrusted bool) bool {
	title, ok := cleanName(title, untrusted)
	if ok {
		s.Title = title
	}
	return ok
}

// SetPath sets the path in the same way as [Screen.SetTitle].
func (s *Screen) SetPath(path string, untrusted bool) bool {
	path, ok := cleanName(path, untrusted)
	if ok {
		s.Path = path
	}
	return ok
}

// PushTitle puts the title on the stack. The oldest one goes away when the
// stack is full.
func (s *Screen) PushTitle() {
	if len(s.titles) >= maxTitles {
		s.titles = append(s.titles[:0], s.titles[len(s.titles)-maxTitles+1:]...)
	}
	s.titles = append(s.titles, s.Title)
}

// PopTitle takes the title from the stack. It does nothing when the stack is
// empty.
func (s *Screen) PopTitle() {
	if n := len(s.titles) - 1; n >= 0 {
		s.Title = s.titles[n]
		s.titles = s.titles[:n]
	}
}

// SetProgress sets the progress bar. A negative percent keeps the last value,
// and so does the state ProgressIndeterminate.
func (s *Screen) SetProgress(state ProgressState, percent int) {
	s.Progress.State = state
	if percent >= 0 && state != ProgressIndeterminate {
		s.Progress.Percent = percent
	}
}

// Resize changes the size. With reflow, wrapped lines get the new width.
func (s *Screen) Resize(sx, sy int, reflow bool) {
	s.ResizeCursor(sx, sy, reflow, true, true)
}

// ResizeCursor is [Screen.Resize] with two more choices. With eatEmpty, the
// lines below the cursor go away before lines go into the history. With
// cursor, the cursor stays at its text.
func (s *Screen) ResizeCursor(sx, sy int, reflow, eatEmpty, cursor bool) {
	g := s.Grid
	x, y := s.X, g.HSize+s.Y
	sx, sy = max(sx, 1), max(sy, 1)

	if sx != g.SX || sy != g.SY {
		g.ResizeGeneration++
	}
	if sx != g.SX {
		g.SX = sx
		s.ResetTabs()
	} else {
		reflow = false
	}
	if sy != g.SY {
		y -= s.resizeY(sy, eatEmpty)
	}
	if reflow {
		x, y = s.reflow(sx, x, y, cursor)
	}

	if y >= g.HSize {
		s.X, s.Y = x, y-g.HSize
	} else {
		s.X, s.Y = 0, 0
	}
	if s.pending.lines != nil {
		s.makePending()
	}
}

// freeImages removes the images of the lines from y up to end.
func (s *Screen) freeImages(y, end int) {
	images := s.Grid.Images
	if images == nil {
		return
	}
	for ; y < end; y++ {
		if l := s.Grid.Line(y); l != nil && l.Images != nil {
			images.FreeLine(l)
			l.Images = nil
		}
	}
}

// resizeY changes the height. It returns the number of lines that went away
// above the cursor.
//
// A smaller screen first loses the empty lines below the cursor, and then the
// lines at the top go into the history. A larger one takes lines back that
// scrolled into the history, and then gets empty ones at the bottom.
func (s *Screen) resizeY(sy int, eatEmpty bool) (removed int) {
	g := s.Grid
	old, oldRows := g.SY, g.Rows()

	if sy < old {
		needed := old - sy
		if eatEmpty {
			if n := min(old-1-s.Y, needed); n > 0 {
				s.freeImages(g.HSize+old-n, g.HSize+old)
				g.View().DeleteLines(old-n, n, colour.Default)
				needed -= n
			}
		}
		if g.History {
			g.HScrolled += needed
			g.HSize += needed
			g.CompactHistory(needed)
		} else if n := min(s.Y, needed); n > 0 {
			g.View().DeleteLines(0, n, colour.Default)
			removed = n
		}
	}

	s.freeImages(g.HSize+sy, oldRows)
	g.ResizeLines(g.HSize + sy)

	if sy > old {
		needed := sy - old
		if g.History {
			n := min(g.HScrolled, needed)
			g.HScrolled -= n
			g.HSize -= n
			needed -= n
		}
		for y := g.HSize + sy - needed; y < g.HSize+sy; y++ {
			g.EmptyLine(y, colour.Default)
		}
	}

	g.SY = sy
	s.Upper, s.Lower = 0, sy-1
	return removed
}

// reflow fits the lines to the width sx and returns the new place of the
// cursor.
func (s *Screen) reflow(sx, x, y int, cursor bool) (int, int) {
	if !cursor {
		s.Grid.Reflow(sx)
		return 0, s.Grid.HSize
	}
	wx, wy := s.Grid.WrapPosition(x, y)
	s.Grid.Reflow(sx)
	return s.Grid.UnwrapPosition(wx, wy)
}

// IsAlternate reports whether the alternate screen is on.
func (s *Screen) IsAlternate() bool { return s.saved != nil }

// SavedGrid returns the grid that the alternate screen hides, or nil.
func (s *Screen) SavedGrid() *grid.Grid { return s.saved }

// SavedCursor returns the place of the cursor that AlternateOn kept. It reports
// false when there is none.
func (s *Screen) SavedCursor() (x, y int, ok bool) {
	return s.savedX, s.savedY, s.savedX != -1
}

// AlternateOn changes to the alternate screen, which has no history. It keeps
// the cell c, and with cursor the place of the cursor. It reports false when
// the alternate screen is on already.
func (s *Screen) AlternateOn(c *grid.Cell, cursor bool) bool {
	if s.IsAlternate() {
		return false
	}
	g := s.Grid
	s.saved = s.shared.Pool.New(g.SX, g.SY, 0)
	s.saved.DuplicateLines(0, g, g.HSize, g.SY)
	if cursor {
		s.savedX, s.savedY = s.X, s.Y
	}
	s.savedCell = *c

	g.FreeLines(g.HSize, g.SY)
	g.View().Clear(0, 0, g.SX, g.SY, colour.Default)

	s.savedHistory = g.History
	g.History = false
	return true
}

// AlternateOff changes back from the alternate screen. With cursor, it moves the
// cursor to the place that AlternateOn kept and stores the cell in c, which can
// be nil. That also happens when the alternate screen is not on, and then the
// result is false.
func (s *Screen) AlternateOff(c *grid.Cell, cursor bool) bool {
	g := s.Grid
	sx, sy := g.SX, g.SY

	// The copy goes back at the size that it has.
	if s.IsAlternate() {
		s.Resize(s.saved.SX, s.saved.SY, false)
	}
	if cursor && s.savedX != -1 && s.savedY != -1 {
		s.X, s.Y = s.savedX, s.savedY
		if c != nil {
			*c = s.savedCell
		}
	}
	if !s.IsAlternate() {
		s.clampCursor()
		return false
	}
	s.Y = min(s.Y, g.SY-1)

	g.DuplicateLines(g.HSize, s.saved, 0, s.saved.SY)

	// The resize can use the history again.
	if s.savedHistory {
		g.History = true
	}
	s.Resize(sx, sy, true)

	s.saved.Free()
	s.saved = nil
	s.clampCursor()
	return true
}

func (s *Screen) clampCursor() {
	s.X, s.Y = min(s.X, s.SX()-1), min(s.Y, s.SY()-1)
}

// Print returns the text of the line y, or of every line when y is negative,
// with the number of the line before it. The result has a limit. C tmux can
// print a tab for a cell that was one before. It has no caller of this function.
func (s *Screen) Print(y int) string {
	var b strings.Builder
	first, end := 0, s.Grid.Rows()
	if y >= 0 {
		first, end = y, min(y+1, end)
	}
	for ; first < end; first++ {
		number := fmt.Sprintf("%.4d \"", first)
		if len(number) >= printLimit-b.Len() {
			break
		}
		b.WriteString(number)
		if !s.printLine(&b, first) || b.Len()+3 >= printLimit {
			break
		}
		b.WriteString("\"\n")
	}
	return b.String()
}

// printLine adds the text of a line to b. It reports false at the limit.
func (s *Screen) printLine(b *strings.Builder, y int) bool {
	l := s.Grid.Line(y)
	for x := range l.Used() {
		p, _, _ := l.Peek(x)
		if p.Flags&grid.FlagPadding != 0 {
			continue
		}
		text := "\t"
		if p.Flags&grid.FlagTab == 0 {
			d := s.Grid.Pool().Chars.Unpack(p.Char)
			text = d.String()
		}
		if b.Len()+len(text)+1 >= printLimit {
			return false
		}
		b.WriteString(text)
	}
	return true
}
