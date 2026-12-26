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
	"fmt"
	"slices"

	"github.com/xo/hail/guests/tmux/internal/char"
	"github.com/xo/hail/guests/tmux/internal/cmdlang"
	"github.com/xo/hail/guests/tmux/internal/layout"
)

// checkedName cleans a name that the user gave.
func checkedName(text, what string) (string, error) {
	name, ok := cleanName(text, cleanFlags{noSlash: true})
	if !ok || !char.Valid(text) {
		return "", fmt.Errorf("invalid %s name: %s", what, text)
	}
	return name, nil
}

// matches reports whether the filter of the flag -f is true for an object. No
// filter matches all.
func (it *item) matches(args *cmdlang.Args, ses *session, l *link, p *pane) bool {
	filter, ok := args.Get('f')
	if !ok {
		return true
	}
	ft := it.srv.newFormats(it.client, it, 0)
	ft.defaults(nil, ses, l, p)
	return formatTrue(ft.expand(filter))
}

const filterWithoutAll = "-f only valid with -a"

func (it *item) cmdKillWindow(args *cmdlang.Args) result {
	s, ses, w := it.srv, it.target.session, it.target.link.window
	if args.Has('f') && !args.Has('a') {
		return it.fail(filterWithoutAll)
	}
	if !args.Has('a') {
		s.killWindow(w, true)
		return resultNormal
	}
	if len(ses.links) == 1 {
		return resultNormal
	}
	for {
		i := slices.IndexFunc(ses.links, func(l *link) bool { return l.window != w && it.matches(args, ses, l, nil) })
		if i < 0 {
			break
		}
		s.killWindow(ses.links[i].window, false)
	}
	// The window itself goes too when it is in the session more than once.
	found, kill := 0, false
	for _, l := range ses.links {
		if l.window == w {
			found++
			kill = it.matches(args, ses, l, nil) || kill
		}
	}
	if kill && found > 1 {
		s.killWindow(w, false)
	}
	s.renumberAll()
	return resultNormal
}

func (it *item) cmdUnlinkWindow(args *cmdlang.Args) result {
	ses, l := it.target.session, it.target.link
	if !args.Has('k') && !ses.isLinked(l.window) {
		return it.fail("window only linked to one session")
	}
	it.srv.unlinkWindow(l)
	it.srv.recalculateSizes()
	return resultNormal
}

func (it *item) cmdLinkWindow(args *cmdlang.Args) result { return it.moveWindow(args, false) }

func (it *item) cmdMoveWindow(args *cmdlang.Args) result { return it.moveWindow(args, true) }

func (it *item) moveWindow(args *cmdlang.Args, unlink bool) result {
	s, from := it.srv, it.source.link
	src := it.source.session
	text, _ := args.Get('t')
	if args.Has('r') {
		t, ok := it.findTarget(text, cmdlang.FindSession, cmdlang.FindQuiet)
		if !ok {
			return resultError
		}
		t.session.renumber()
		s.recalculateSizes()
		s.redrawStatusOfSession(t.session)
		return resultNormal
	}
	t, ok := it.findTarget(text, cmdlang.FindWindow, cmdlang.FindWindowIndex)
	if !ok {
		return resultError
	}
	index := t.index
	if args.Has('a') || args.Has('b') {
		if index, ok = t.session.makeSpace(t.link, args.Has('b')); !ok {
			return resultError
		}
	}
	if err := s.linkWindow(from, t.session, index, args.Has('k'), !args.Has('d')); err != nil {
		return it.fail("%v", err)
	}
	if unlink {
		s.unlinkWindow(from)
	}
	// Only the source gets new numbers. The other session has the number that
	// the user asked for.
	if !args.Has('s') && src.options.Flag("renumber-windows") {
		src.renumber()
	}
	s.recalculateSizes()
	return resultNormal
}

// makeSpace is shuffleUp beside l, or beside the current window when l is nil.
func (ses *session) makeSpace(l *link, before bool) (int, bool) {
	if l == nil {
		l = ses.current
	}
	return ses.shuffleUp(l, before)
}

func (it *item) cmdSwapWindow(args *cmdlang.Args) result {
	s := it.srv
	src, dst := it.source.session, it.target.session
	from, to := it.source.link, it.target.link
	if g := src.group(); src != dst && g != nil && g == dst.group() {
		return it.fail("can't move window, sessions are grouped")
	}
	v, w := from.window, to.window
	if v == w {
		return resultNormal
	}
	// Both windows keep a link all the time, so that none of them ends.
	drop := func(w *window, l *link) {
		w.links = slices.DeleteFunc(w.links, func(o *link) bool { return o == l })
	}
	drop(w, to)
	drop(v, from)
	to.window, from.window = v, w
	v.links = append(v.links, to)
	w.links = append(w.links, from)
	if s.marked.link == from {
		s.marked.link = to
	}
	if args.Has('d') {
		dst.selectLink(to)
		if src != dst {
			src.selectLink(from)
		}
	}
	src.synchronizeGroup()
	src.redrawGroup()
	if src != dst {
		dst.synchronizeGroup()
		dst.redrawGroup()
	}
	s.recalculateSizes()
	return resultNormal
}

func (it *item) cmdRenameWindow(args *cmdlang.Args) result {
	w := it.target.link.window
	text := it.nameArgument(args)
	if _, err := checkedName(text, "window"); err != nil {
		return it.fail("%v", err)
	}
	w.setName(text, false)
	w.options.SetNumber("automatic-rename", 0)
	w.redrawBorders()
	w.redrawStatus()
	return resultNormal
}

// nameArgument returns the new name of an object. With -n it is no format.
func (it *item) nameArgument(args *cmdlang.Args) string {
	text, _ := args.Text(0)
	if !args.Has('n') {
		text = it.expand(text)
	}
	return text
}

func (it *item) cmdRenameSession(args *cmdlang.Args) result {
	s, ses := it.srv, it.target.session
	name, err := checkedName(it.nameArgument(args), "session")
	if err != nil {
		return it.fail("%v", err)
	}
	if name == ses.name {
		return resultNormal
	}
	if s.findSession(name) != nil {
		return it.fail("duplicate session: %s", name)
	}
	e := &payload{}
	e.setTarget(targetOfSession(ses, 0))
	e.setSession("session", ses)
	e.setString("old_name", ses.name)
	e.setString("new_name", name)
	ses.rename(name)
	s.redrawStatusOfSession(ses)
	s.fire("session-renamed", e)
	return resultNormal
}

func (it *item) cmdKillSession(args *cmdlang.Args) result {
	s, ses := it.srv, it.target.session
	if args.Has('f') && (!args.Has('a') || args.Has('C')) {
		return it.fail(filterWithoutAll)
	}
	end := func(ses *session) {
		s.destroySession(ses)
		ses.destroy(true)
	}
	switch {
	case args.Has('C'):
		for _, l := range ses.links {
			l.window.flags &^= windowAlertFlags
			l.flags &^= alertFlags
		}
		s.redrawSession(ses)
	case args.Has('a'):
		for _, o := range slices.Clone(s.sessions) {
			if o != ses && it.matches(args, o, nil, nil) {
				end(o)
			}
		}
	case args.Has('g'):
		s.destroySessionGroup(ses)
	default:
		end(ses)
	}
	return resultNormal
}

func (it *item) cmdNextWindow(args *cmdlang.Args) result {
	return it.stepWindow(it.target.session.selectNext(args.Has('a')), "next")
}

func (it *item) cmdPreviousWindow(args *cmdlang.Args) result {
	return it.stepWindow(it.target.session.selectPrevious(args.Has('a')), "previous")
}

func (it *item) cmdLastWindow(*cmdlang.Args) result {
	return it.stepWindow(it.target.session.selectLast(), "last")
}

// stepWindow ends a command that went to another window.
func (it *item) stepWindow(r selected, what string) result {
	ses := it.target.session
	if !r.moved() {
		return it.fail("no %s window", what)
	}
	it.state.current = targetOfSession(ses, 0)
	it.srv.redrawSession(ses)
	return it.selectedWindow()
}

func (it *item) selectedWindow() result {
	it.fireHook(&it.state.current, "after-select-window")
	if c := it.client; c != nil && c.session != nil {
		it.target.session.current.window.latest = c
	}
	it.srv.recalculateSizes()
	return resultNormal
}

func (it *item) cmdSelectWindow(args *cmdlang.Args) result {
	ses, l := it.target.session, it.target.link
	switch {
	case args.Has('n'):
		return it.cmdNextWindow(args)
	case args.Has('p'):
		return it.cmdPreviousWindow(args)
	case args.Has('l'):
		return it.cmdLastWindow(args)
	case args.Has('T') && l == ses.current:
		if !ses.selectLast().moved() {
			return it.fail("no last window")
		}
		if it.state.current.session == ses {
			it.state.current = targetOfSession(ses, 0)
		}
		it.srv.redrawSession(ses)
	case ses.selectLink(l).moved():
		it.state.current = targetOfSession(ses, 0)
		it.srv.redrawSession(ses)
	}
	return it.selectedWindow()
}

func (it *item) cmdRotateWindow(args *cmdlang.Args) result {
	l := it.target.link
	w := l.window
	w.pushZoom(false, args.Has('Z'))
	r := w.layout.Rotate(args.Has('D'))
	w.panes, w.front = r.Panes, r.Stack
	w.layout.FixPanes()
	w.setActive(r.Active, true)
	it.state.current = targetOfLinkPane(l, w.active, 0)
	w.popZoom()
	w.invalidateScene()
	w.redrawAll()
	return resultNormal
}

func (it *item) cmdResizeWindow(args *cmdlang.Args) result {
	ses, w := it.target.session, it.target.link.window
	adjust := 1
	if text, ok := args.Text(0); ok {
		n, err := cmdlang.ParseNumber(text, 1, maxIndex)
		if err != nil {
			return it.fail("adjustment %v", err)
		}
		adjust = int(n)
	}
	width, height := w.width, w.height
	for _, f := range []struct {
		name byte
		what string
		size *int
	}{{'x', "width", &width}, {'y', "height", &height}} {
		if args.Has(f.name) {
			n, err := args.Number(f.name, layout.WindowMinimum, layout.WindowMaximum, nil)
			if err != nil {
				return it.fail("%s %v", f.what, err)
			}
			*f.size = int(n)
		}
	}
	switch {
	case args.Has('L'):
		if width >= adjust {
			width -= adjust
		}
	case args.Has('R'):
		width += adjust
	case args.Has('U'):
		if height >= adjust {
			height -= adjust
		}
	case args.Has('D'):
		height += adjust
	}
	switch {
	case args.Has('A'):
		size := it.srv.defaultWindowSize(nil, ses, w, windowSizeLargest)
		width, height = size.width, size.height
	case args.Has('a'):
		size := it.srv.defaultWindowSize(nil, ses, w, windowSizeSmallest)
		width, height = size.width, size.height
	}
	w.options.SetNumber("window-size", windowSizeManual)
	w.manualWidth, w.manualHeight = width, height
	w.recalculateSize(true)
	return resultNormal
}

// renumberAll numbers the windows again in each session that wants it.
func (s *server) renumberAll() {
	for _, ses := range s.sessions {
		ses.renumberGroup()
	}
}
