/* $OpenBSD: cmd-copy-mode.c,v 1.57 2026/12/21 20:55:39 nicm Exp $ */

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

import "github.com/xo/hail/guests/tmux/internal/cmdlang"

// cmdCopyMode enters the copy mode.
func (it *item) cmdCopyMode(args *cmdlang.Args) result {
	c, p, ev := it.client, it.target.pane, &it.state.event
	if args.Has('q') {
		for len(p.modes) > 0 {
			p.resetMode()
		}
		return resultNormal
	}
	if args.Has('M') {
		var ses *session
		if ses, _, p = it.srv.mousePane(&ev.mouse); p == nil || c == nil || c.session != ses {
			return resultNormal
		}
	}
	source := p
	if args.Has('s') {
		source = it.source.pane
	}
	set := p.setMode(newCopyMode(), source, it, nil, args)
	if set == modePaneGone {
		return resultNormal
	}
	m := p.copyMode()
	if m == nil {
		return resultNormal
	}
	if !m.isView {
		m.setLineNumbers(!ev.key.IsMouse(), false)
	}
	if set == modeStarted && args.Has('M') {
		c.startCopyDrag(&ev.mouse)
	}
	if args.Has('u') {
		m.pageUp(false)
	}
	if args.Has('d') && m.pageDown(false, args.Has('e')) {
		p.resetMode()
	}
	if args.Has('S') && c != nil {
		p.dragSlider(c.mouse.slider, int(ev.mouse.Y)+c.windowOffset().y, args.Has('e'))
	}
	return resultNormal
}
