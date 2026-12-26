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
	"github.com/xo/hail/guests/tmux/internal/cmdlang"
	"github.com/xo/hail/guests/tmux/internal/environ"
	"github.com/xo/hail/guests/tmux/internal/key"
	"github.com/xo/hail/guests/tmux/internal/layout"
	"github.com/xo/hail/guests/tmux/internal/options"
)

// madeFormat is what the flag -P prints.
const madeFormat = "#{session_name}:#{window_index}.#{pane_index}"

// spawnFor returns what the arguments of a command say about the program.
func (it *item) spawnFor(args *cmdlang.Args) *spawn {
	t := &it.target
	sp := &spawn{item: it, session: t.session, args: args.Vector(), environ: &environ.Env{}, index: -1}
	for _, v := range args.FlagValues('e') {
		sp.environ.Put(v.Text, 0)
	}
	sp.cwd, sp.hasCwd = args.Get('c')
	return sp
}

// hasEmptyCommand reports whether the only argument is empty, which asks for a
// pane without a program.
func hasEmptyCommand(args *cmdlang.Args) bool {
	text, _ := args.Text(0)
	return args.Len() == 1 && text == ""
}

func (it *item) cmdNewWindow(args *cmdlang.Args) result {
	c, tc, t := it.client, it.targetClient, &it.target
	s, ses, index := it.srv, t.session, t.index
	if args.Has('E') && args.Len() != 0 && !hasEmptyCommand(args) {
		return it.fail("command cannot be given for empty pane")
	}
	text, hasName := args.Get('n')
	name := ""
	if hasName {
		text = it.expandFor(text, c, ses, nil, nil)
		var err error
		if name, err = checkedName(text, "window"); err != nil {
			return it.fail("%v", err)
		}
	}

	// With -S, a window that exists is as good as a new one.
	var l *link
	beside := t.link
	if args.Has('S') {
		if index != -1 {
			l = ses.links.find(index)
		} else if hasName {
			// As in C tmux, the search leaves no window for -a and -b.
			beside = nil
			for _, o := range ses.links {
				if o.window.name != name {
					continue
				}
				if l != nil {
					return it.fail("multiple windows named %s", name)
				}
				l = o
			}
		}
	}
	if l != nil {
		if args.Has('d') {
			return resultNormal
		}
		if ses.selectLink(l).moved() {
			s.redrawSession(ses)
		}
		if c != nil && c.session != nil {
			ses.current.window.latest = c
		}
		s.recalculateSizes()
		return resultNormal
	}

	if args.Has('a') || args.Has('b') {
		if at, ok := ses.shuffleUp(beside, args.Has('b')); ok {
			index = at
		}
	}
	sp := it.spawnFor(args)
	sp.client, sp.name, sp.hasName, sp.index = tc, name, hasName, index
	if args.Has('E') || hasEmptyCommand(args) {
		sp.flags |= spawnEmpty
	}
	if args.Has('d') {
		sp.flags |= spawnDetached
	}
	if args.Has('k') {
		sp.flags |= spawnKill
	}
	l, err := sp.window()
	if err != nil {
		return it.fail("create window failed: %v", err)
	}
	if !args.Has('d') || l == ses.current {
		it.state.current = targetOfLink(l, 0)
		ses.redrawGroup()
	} else {
		ses.redrawGroupStatus()
	}
	it.printPlace(args, ses, l, l.window.active)
	made := targetOfLink(l, 0)
	it.fireHook(&made, "after-new-window")
	return resultNormal
}

// printPlace is the flag -P, which prints what the command made.
func (it *item) printPlace(args *cmdlang.Args, ses *session, l *link, p *pane) {
	if !args.Has('P') {
		return
	}
	format, ok := args.Get('F')
	if !ok {
		format = madeFormat
	}
	it.printf("%s", it.expandFor(format, it.targetClient, ses, l, p))
}

func (it *item) cmdRespawnWindow(args *cmdlang.Args) result {
	sp := it.respawn(args)
	sp.client = it.targetClient
	if _, err := sp.window(); err != nil {
		return it.fail("respawn window failed: %v", err)
	}
	it.target.link.window.redrawAll()
	return resultNormal
}

func (it *item) cmdRespawnPane(args *cmdlang.Args) result {
	sp, p := it.respawn(args), it.target.pane
	sp.pane = p
	if _, err := sp.newPane(); err != nil {
		return it.fail("respawn pane failed: %v", err)
	}
	p.flags |= paneRedraw
	p.window.redrawBorders()
	p.window.redrawStatus()
	return resultNormal
}

func (it *item) respawn(args *cmdlang.Args) *spawn {
	sp := it.spawnFor(args)
	sp.link = it.target.link
	sp.flags = spawnRespawn
	if args.Has('E') {
		sp.flags |= spawnEmpty
	}
	if args.Has('k') {
		sp.flags |= spawnKill
	}
	return sp
}

func (it *item) cmdNewPane(args *cmdlang.Args) result { return it.splitWindow(args, true) }

func (it *item) cmdSplitWindow(args *cmdlang.Args) result { return it.splitWindow(args, false) }

// splitWindow is split-window, and new-pane with isNew. The second one makes a
// floating pane without -L.
func (it *item) splitWindow(args *cmdlang.Args, isNew bool) result {
	l, p, tc := it.target.link, it.target.pane, it.targetClient
	w := l.window
	event := &it.state.event
	restore := w.activeIsOverZoom()
	floating := !args.Has('L')
	if !isNew {
		restore = restore && p.isVisible()
		if !restore {
			w.unzoom(true)
		}
		floating = p.floatsUnzoomed()
	}
	if args.Has('O') {
		if !floating {
			return it.fail("modal pane must be floating")
		}
		if w.modal != nil {
			return it.fail("window already has a modal pane")
		}
	}
	drag := args.Has('M') && floating
	if drag && (!event.mouse.Valid || tc == nil) {
		return resultNormal
	}

	sp := it.spawnFor(args)
	sp.link, sp.pane = l, p
	sp.flags = splitFlags(args, floating)
	restore = restore || w.flags&windowZoomed != 0 && sp.has(spawnAlwaysOnTop)
	wantsInput := args.Has('I')
	if wantsInput || hasEmptyCommand(args) || args.Has('E') {
		if args.Len() != 0 && !hasEmptyCommand(args) {
			return it.fail("command cannot be given for empty pane")
		}
		sp.flags |= spawnEmpty
	}
	lines := w.options.Number("pane-border-lines")
	if text, ok := args.Get('B'); ok {
		var err error
		if lines, err = options.Lookup("pane-border-lines").Choice(text); err != nil {
			return it.fail("pane-border-lines %v", err)
		}
	}

	split := layout.Split{Horizontal: args.Has('h'), Before: args.Has('b'), Full: args.Has('f')}
	var err error
	if floating {
		sp.cell, err = it.floatingCell(args, split, sp.flags, lines != paneLinesNone, isNew)
	} else {
		sp.cell, err = it.tiledCell(args, w, p, split, sp.has(spawnZoom))
	}
	if err != nil {
		it.errorf("%v", err)
		if restore {
			w.popZoom()
		}
		return resultError
	}
	n, err := sp.newPane()
	if err != nil {
		it.errorf("create pane failed: %v", err)
		w.popZoom()
		return resultError
	}
	it.setUpPane(args, n, lines)

	waits := false
	if wantsInput {
		if waits, err = n.startInput(it); err != nil {
			it.errorf("%v", err)
			it.srv.forgetMousePane(n)
			if !floating {
				w.layout.Close(n)
			}
			w.removePane(n)
			w.popZoom()
			return resultError
		}
	}
	if !sp.has(spawnDetached) {
		it.state.current = targetOfLinkPane(l, n, 0)
	}
	w.popZoom()
	w.redrawAll()
	it.srv.redrawSession(it.target.session)
	if drag {
		tc.mouse.pane = int(n.id)
		tc.mouse.dragUpdate = (*client).dragNewPane
		tc.dragNewPane(&event.mouse)
	}
	it.printPlace(args, it.target.session, l, n)
	made := targetOfLinkPane(l, n, 0)
	it.fireHook(&made, "after-split-window")
	switch {
	case waits:
		return resultWait
	case args.Has('W'):
		// The end of the program lets the queue go on.
		n.waitItem = it
		return resultWaitBackground
	}
	return resultNormal
}

// floatsUnzoomed reports whether the pane floats, or does so without the zoom.
func (p *pane) floatsUnzoomed() bool {
	saved := p.window.layout.SavedCell(p)
	return p.isFloating() || saved != nil && saved.IsFloating()
}

func splitFlags(args *cmdlang.Args, floating bool) spawnFlags {
	var flags spawnFlags
	if floating {
		flags |= spawnFloating
		if args.Has('A') {
			flags |= spawnAlwaysOnTop
		}
	}
	for _, f := range []struct {
		name  byte
		flags spawnFlags
	}{
		{'b', spawnBefore}, {'f', spawnFullSize}, {'d', spawnDetached},
		{'Z', spawnZoom}, {'O', spawnModal | spawnAlwaysOnTop},
	} {
		if args.Has(f.name) {
			flags |= f.flags
		}
	}
	return flags
}

// tiledCell makes the place of a new tiled pane beside p, and ends a zoom.
func (it *item) tiledCell(args *cmdlang.Args, w *window, p *pane, split layout.Split, zoom bool) (*layout.Cell[*pane], error) {
	size, err := w.layout.SplitSize(p, split, args, it.expand)
	if err != nil {
		return nil, err //nolint:wrapcheck // the user reads its text
	}
	if w.activeIsOverZoom() {
		w.pushZoom(false, true)
	} else {
		w.pushZoom(true, zoom)
	}
	split.Size = size
	return w.layout.Split(p, split) //nolint:wrapcheck // the user reads its text
}

// floatingCell makes the place of a new floating pane, and ends a zoom.
func (it *item) floatingCell(args *cmdlang.Args, split layout.Split, flags spawnFlags, border, isNew bool) (*layout.Cell[*pane], error) {
	w, p := it.target.link.window, it.target.pane
	var g layout.Geometry
	var err error
	if isNew {
		g, err = w.layout.FloatingGeometry(nil, args, border, it.expand)
	} else {
		g, err = w.layout.SplitFloating(p, split, border)
	}
	if err != nil {
		return nil, err //nolint:wrapcheck // the user reads its text
	}
	if flags&spawnAlwaysOnTop != 0 || w.activeIsOverZoom() {
		w.pushZoom(false, true)
	} else {
		w.pushZoom(true, flags&spawnZoom != 0)
	}
	return w.layout.FloatingCell(p, g), nil
}

// setUpPane does what the flags say about a new pane. As in C tmux, a style that
// is not valid is no error.
func (it *item) setUpPane(args *cmdlang.Args, p *pane, lines int64) {
	if args.Has('O') {
		if args.Has('K') {
			p.flags |= paneCaptureKeys
		}
		if args.Has('C') {
			p.flags |= paneCloseOnClick
		}
		if args.Has('D') {
			p.flags |= paneCloseOnCancel
		}
	}
	if text, ok := args.Get('s'); ok {
		p.setWindowStyle(text)
	}
	if text, ok := args.Get('S'); ok {
		p.options.SetText("pane-active-border-style", text, false)
	}
	if text, ok := args.Get('R'); ok {
		p.options.SetText("pane-border-style", text, false)
	}
	if args.Has('B') {
		p.options.SetNumber("pane-border-lines", lines)
	}
	if args.Has('k') || args.Has('m') {
		p.options.SetNumber("remain-on-exit", remainKey)
		if text, ok := args.Get('m'); ok {
			p.options.SetText("remain-on-exit-format", text, false)
		}
	}
	if text, ok := args.Get('T'); ok {
		text = it.expand(text)
		p.base.SetTitle(text, false)
		p.fireTitle(text)
	}
}

// setWindowStyle gives the pane one style, active or not.
func (p *pane) setWindowStyle(text string) {
	p.options.SetText("window-style", text, false)
	p.options.SetText("window-active-style", text, false)
	p.flags |= paneRedraw | paneStyleChanged | paneThemeChanged
}

func (p *pane) fireTitle(title string) {
	e := &payload{}
	e.setTarget(targetOfPane(p, 0))
	e.setPane("pane", p)
	e.setWindow("window", p.window)
	e.setString("new_title", title)
	p.srv().fire("pane-title-changed", e)
}

// dragNewPane makes a new floating pane as large as the mouse says, from the
// place where the drag started.
func (c *client) dragNewPane(m *key.MouseEvent) {
	if c.mouse.pane == -1 {
		return
	}
	p := c.srv.findPane(uint32(c.mouse.pane))
	if p == nil || !p.isFloating() {
		c.mouse.dragUpdate = nil
		return
	}
	x, y := windowPoint(m, false)
	border := p.borderLines() != paneLinesNone
	left, width := dragSpan(c.mouse.dragX, x, border)
	top, height := dragSpan(c.mouse.dragY, y, border)
	old := area{p.x, p.y, p.width, p.height}
	p.window.layout.Place(p, layout.Geometry{X: left, Y: top, Width: width, Height: height})
	p.window.layout.FixPanes()
	p.redrawFloating(old)
	p.window.redrawBorders()
}

// dragSpan returns the place and the size of a pane from the start to the end of
// a drag in one direction. A border is a part of the drag.
func dragSpan(start, end int, border bool) (at, size int) {
	if end >= start {
		at, size = start, end-start+1
	} else {
		at, size = end, start-end+1
	}
	if border {
		at++
		size -= 2
	}
	return at, max(size, layout.PaneMinimum)
}

// windowPoint returns the place of an event in the window. With last, it is the
// place of the event before.
func windowPoint(m *key.MouseEvent, last bool) (x, y int) {
	x, y = int(m.X), int(m.Y)
	if last {
		x, y = int(m.LastX), int(m.LastY)
	}
	x += int(m.OffsetX)
	y += int(m.OffsetY)
	switch {
	case m.StatusAt == 0 && y >= int(m.StatusLines):
		y -= int(m.StatusLines)
	case m.StatusAt > 0 && y >= m.StatusAt:
		y = m.StatusAt - 1
	}
	switch {
	case m.SideAt == 0 && x >= int(m.SideWidth):
		x -= int(m.SideWidth)
	case m.SideAt > 0 && x >= m.SideAt:
		x = m.SideAt - 1
	}
	return x, y
}
