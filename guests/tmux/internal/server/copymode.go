/* $OpenBSD: window-copy.c,v 1.460 2026/12/21 09:31:36 nicm Exp $ */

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
	"time"

	"github.com/xo/hail/guests/tmux/internal/char"
	"github.com/xo/hail/guests/tmux/internal/cmdlang"
	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/input"
	"github.com/xo/hail/guests/tmux/internal/key"
	"github.com/xo/hail/guests/tmux/internal/screen"
)

// copyMode is the copy mode, which shows the content of a pane, and the view
// mode, which shows the output of commands.
//
// The screen of the mode shows a part of another screen, the backing one. For
// the copy mode that is a copy of the screen of the pane, and for the view mode
// it is a screen to which the server writes the output.
type copyMode struct {
	modeBase

	backing *screen.Screen
	synced  copySync

	// isView says that this is the view mode. written says that its first line
	// is there, and parser reads the output with escape sequences.
	isView  bool
	written bool
	parser  *input.Parser

	// ox is the first column of the text that shows, and oy the number of lines
	// that the view is above the end. gutter is the width of the line numbers.
	ox, oy, gutter int
	images         copyImages

	// cx and cy are the place of the cursor. cx counts in the text, and cy on
	// the screen.
	cx, cy int
	// lastX is the column to which a move up or down goes back, and lastLimit
	// the end of the line that the cursor had there.
	lastX, lastLimit int

	sel copySelection

	// vi says that the mode started with the keys of vi.
	vi           bool
	keepColumn   bool
	scrollExit   bool
	hidePosition bool
	lineNumbers  copyNumbers

	// recentre is the next place for the line of the cursor, and recentreRow
	// the line that the last one was for.
	recentre    copyRecentre
	recentreRow int

	// The mark counts its row from the start of the history.
	markX, markY int
	showMark     bool

	search copySearch
	jump   copyJump

	dragTimer, refreshTimer *timer
	refreshing              bool
}

// copySync holds the counters of the grid of the pane at the last copy.
type copySync struct{ added, collected, scroll, resize uint32 }

// copyImages says whether the images must be drawn again. base is the first row
// for which they were.
type copyImages struct {
	base    int
	known   bool
	refresh bool
}

// The keys of the option mode-keys.
const (
	modeKeysEmacs = 0
	modeKeysVi    = 1
)

// copyWhitespace is what lies between words. It has no other blanks, as in C.
const copyWhitespace = "\t "

func newCopyMode() *copyMode { return &copyMode{modeBase: modeBase{name: copyModeName}} }

func newViewMode() *copyMode {
	return &copyMode{modeBase: modeBase{name: viewModeName}, isView: true}
}

// copyMode returns the copy mode or the view mode that the pane shows, or nil.
func (p *pane) copyMode() *copyMode {
	if len(p.modes) == 0 {
		return nil
	}
	m, _ := p.modes[0].(*copyMode)
	return m
}

func (m *copyMode) start(_ *item, _ *target, args *cmdlang.Args) *screen.Screen {
	p, s := m.pane, m.pane.srv()
	o := p.window.options
	m.keepColumn = o.Flag("copy-mode-keep-column")
	m.vi = o.Number("mode-keys") == modeKeysVi
	m.search = newCopySearch(p)
	m.screen = s.screens.New(p.base.SX(), p.base.SY(), 0)
	m.setCursorStyle()

	if m.isView {
		m.backing = s.screens.New(p.base.SX(), p.base.SY(), math.MaxInt32)
		m.parser = s.newViewParser()
		m.markY = m.row()
		return m.screen
	}

	m.lineNumbers = numbersFromOption
	from := m.source.base
	var x, y int
	m.backing, x, y = cloneScreen(s.screens, from, m.screen, m.source != p)
	m.snapshot(from.Grid)
	m.setPlace(x, y)
	if args != nil {
		m.scrollExit, m.hidePosition = args.Has('e'), args.Has('H')
	}
	m.screen.Links.Free()
	m.screen.Links = from.Links.Share()
	m.updateView()
	m.screen.X, m.screen.Y = m.shownX(m.cx), m.cy
	m.markX, m.markY = m.cx, m.row()

	m.updateImages()
	w := screen.NewWriter(m.screen)
	m.writeLines(w, 0, m.screen.SY())
	m.moveCursor(w)
	w.Stop()
	m.recentre = recentreMiddle
	return m.screen
}

// setCursorStyle takes the cursor of the options.
func (m *copyMode) setCursorStyle() {
	global, o := m.pane.srv().windowOptions, m.pane.window.options
	c := global.StyleCell("cursor-colour", nil)
	m.screen.SetDefaultCursor(int(global.Number("cursor-style")), c.FG)
	var use *colour.Colour
	if o.Text("copy-mode-cursor-colour") != "" {
		c = o.StyleCell("copy-mode-cursor-colour", nil)
		use = &c.FG
	}
	m.screen.SetCopyCursor(int(o.Number("copy-mode-cursor-style")), use)
}

func (m *copyMode) free() {
	m.dragTimer.stop()
	m.refreshTimer.stop()
	if m.parser != nil {
		m.parser.Close()
	}
	m.backing.Free()
	m.screen.Free()
}

// key does nothing. The keys of the mode run commands.
func (m *copyMode) key(*client, *session, *link, key.Code, *key.MouseEvent) {}

func (m *copyMode) keyTable() string {
	if m.viKeys() {
		return "copy-mode-vi"
	}
	return "copy-mode"
}

// viKeys reports whether the option says vi now.
func (m *copyMode) viKeys() bool { return m.pane.window.options.Number("mode-keys") == modeKeysVi }

// otherScreen returns the screen for capture-pane.
func (m *copyMode) otherScreen() *screen.Screen { return m.backing }

func (m *copyMode) styleChanged() {
	if m.screen.HasSelection() {
		m.setSelection(false, true)
	}
	m.redraw()
}

// history returns the number of lines above the end of the text.
func (m *copyMode) history() int { return m.backing.Grid.HSize }

// top returns the first row that shows. Such a row counts from the start of the
// history.
func (m *copyMode) top() int { return m.history() - m.oy }

// row returns the row of the cursor.
func (m *copyMode) row() int { return m.top() + m.cy }

// setPlace moves the cursor to a row, which is the first one on the screen when
// it is in the history.
func (m *copyMode) setPlace(x, y int) {
	m.cx = x
	if h := m.history(); y < h {
		m.cy, m.oy = 0, h-y
	} else {
		m.cy, m.oy = y-h, 0
	}
}

// cloneScreen returns a copy of a screen with the size of another one, and the
// place of the cursor in it. With trim, it leaves out the empty lines at the
// end.
func cloneScreen(shared *screen.Shared, src, size *screen.Screen, trim bool) (s *screen.Screen, x, y int) {
	from := src.Grid
	rows := from.Rows()
	for trim && rows > from.HSize+1 {
		if l := from.Line(rows - 1); l == nil || l.Used() != 0 {
			break
		}
		rows--
	}
	s = shared.New(src.SX(), rows, from.HLimit)
	g := s.Grid
	g.History = true // so that a resize removes no line
	g.DuplicateLines(0, from, 0, rows)
	g.SY, g.HSize, g.HScrolled = rows-from.HSize, from.HSize, from.HScrolled
	placeCursor(s, src)

	x, y = s.X, g.HSize+s.Y
	reflow := size.SX() != s.SX()
	var wx, wy int
	if reflow {
		wx, wy = g.WrapPosition(x, y)
	}
	s.ResizeCursor(size.SX(), size.SY(), true, false, false)
	if reflow {
		x, y = g.UnwrapPosition(wx, wy)
	}
	return s, x, y
}

// placeCursor gives a copy of a screen the cursor of it.
func placeCursor(dst, src *screen.Screen) {
	if src.Y > dst.Grid.SY-1 {
		dst.X, dst.Y = 0, dst.Grid.SY-1
	} else {
		dst.X, dst.Y = src.X, src.Y
	}
}

func (m *copyMode) snapshot(g *grid.Grid) {
	m.synced = copySync{g.ScrollAdded, g.ScrollCollected, g.ScrollGeneration, g.ResizeGeneration}
}

// syncBacking copies only what changed in the pane since the last copy. It
// returns false when that is not possible, and then a new copy is necessary.
// The result is the same.
func (m *copyMode) syncBacking() bool {
	// cloneScreen trims the lines of another pane, and this function does not.
	if m.isView || m.source != m.pane {
		return false
	}
	src, dst := m.source.base, m.backing
	from, to := src.Grid, dst.Grid
	if from.SX != to.SX || from.SY != to.SY || from.ScrollGeneration != m.synced.scroll ||
		from.ResizeGeneration != m.synced.resize {
		return false
	}
	added, collected := int64(from.ScrollAdded-m.synced.added), int64(from.ScrollCollected-m.synced.collected)
	old := int64(to.HSize)
	if added > math.MaxInt32 || collected > math.MaxInt32 || collected > old || old+added-collected != int64(from.HSize) {
		return false
	}

	// When the program clears the first row, the line before it is not wrapped
	// any more.
	kept := int(old - collected)
	if kept != 0 && from.Line(kept-1).Flags&grid.LineWrapped == 0 {
		to.Line(int(old) - 1).Flags &^= grid.LineWrapped
	}
	if collected > 0 {
		to.TrimHistory(int(collected))
	}
	if added != 0 || collected != 0 {
		to.ResizeLines(from.HSize + from.SY)
		to.HSize = from.HSize
		to.DuplicateLines(kept, from, kept, int(added))
	}
	to.DuplicateLines(to.HSize, from, from.HSize, from.SY)
	to.HScrolled = from.HScrolled
	placeCursor(dst, src)
	return true
}

// resize fits the mode to a new size of the pane.
func (m *copyMode) resize(width, height int) {
	if m.screen.SX() == width && m.screen.SY() == height {
		return
	}
	m.screen.Resize(width, height, false)
	g := m.backing.Grid
	m.oy = min(m.oy, g.HSize+m.cy)
	x, y := m.cx, m.row()
	reflow := g.SX != width
	var wx, wy, markX, markY int
	if reflow {
		m.markY = min(m.markY, g.Rows()-1) // a refresh can make the history shorter
		wx, wy = g.WrapPosition(x, y)
		markX, markY = g.WrapPosition(m.markX, m.markY)
	}
	m.backing.ResizeCursor(width, height, true, false, false)
	if reflow {
		x, y = g.UnwrapPosition(wx, wy)
		m.markX, m.markY = g.UnwrapPosition(markX, markY)
	}
	m.setPlace(x, y)
	m.backingChanged()
	m.redraw()
}

// backingChanged finds the marks of the search again after the text changed.
// The caller draws the screen.
func (m *copyMode) backingChanged() {
	searched, index := m.search.marks != nil, m.search.index
	m.clearMarks()
	m.search.index = index
	m.clearSelection()
	m.updateView()
	if searched && !m.search.timedOut {
		m.markMatches(nil, m.search.regex, false)
	}
	m.search.origin = copyOrigin{set: true, cx: m.cx, cy: m.cy, oy: m.oy}
}

// openView shows the view mode in the pane. It returns nil when the pane is
// gone.
func (p *pane) openView() *copyMode {
	if p.setMode(newViewMode(), nil, nil, nil, nil) == modePaneGone {
		return nil
	}
	return p.copyMode()
}

// add writes a line of output at the end of the view. With parse, the escape
// sequences in it have their effect.
func (m *copyMode) add(text string, parse bool) {
	b := m.backing
	before := m.history()
	w := screen.NewWriter(b)
	if m.written {
		w.CarriageReturn()
		w.Linefeed(false, colour.Default)
	}
	m.written = true
	y := b.Y
	if parse {
		w.Stop()
		m.parser.ParseScreen(b, []byte(text))
	} else {
		c := grid.DefaultCell()
		w.Puts(&c, text)
		w.Stop()
	}
	m.oy += m.history() - before
	if m.history() != 0 {
		m.redrawLines(0, 1) // for the position
	}
	m.redrawLines(y, b.Y-y+1)
}

// viewTimers is the clock of the parser of a view.
type viewTimers struct {
	srv    *server
	parser *input.Parser
	timers [2]*timer // by input.Timer
}

func (s *server) newViewParser() *input.Parser {
	t := &viewTimers{srv: s}
	t.parser = input.New(input.Config{Server: s.options, Pane: s.windowOptions, Timers: t, Version: Version})
	return t.parser
}

// Now returns the time.
func (t *viewTimers) Now() time.Time { return time.Now() }

// StartTimer starts a timer of the parser.
func (t *viewTimers) StartTimer(n input.Timer, d time.Duration) {
	t.StopTimer(n)
	t.timers[n] = t.srv.after(d, func() { t.parser.Expire(n) })
}

// StopTimer stops a timer of the parser.
func (t *viewTimers) StopTimer(n input.Timer) { t.timers[n].stop() }

// copyJump is the last jump to a character in a line.
type copyJump struct {
	kind copyJumpKind
	char char.Data
}

type copyJumpKind uint8

const (
	jumpNone copyJumpKind = iota
	jumpForward
	jumpBackward
	// The next two stop beside the character.
	jumpToForward
	jumpToBackward
)

// reverse returns the same jump in the other direction.
func (k copyJumpKind) reverse() copyJumpKind {
	switch k {
	case jumpForward:
		return jumpBackward
	case jumpBackward:
		return jumpForward
	case jumpToForward:
		return jumpToBackward
	case jumpToBackward:
		return jumpToForward
	}
	return jumpNone
}
