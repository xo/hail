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

// This file translates the parts of tty.c and screen-write.c of tmux that send
// a change of a pane to the clients.

package server

import (
	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/screen"
	"github.com/xo/hail/guests/tmux/internal/tty"
)

// Draw sends a change of the pane to each client that shows it.
func (p *pane) Draw(cmd *screen.Command) {
	for _, c := range p.srv().clients {
		if c.session == nil || c.session.current == nil || !c.tty.isOpen() || c.flags&clientSuspended != 0 {
			continue
		}
		if cmd.InvisiblePanes {
			if c.session.has(p.window) {
				c.tty.drawCommand(p, cmd, tty.Place{})
			}
			continue
		}
		if c.flags&clientRedrawWindow != 0 || c.tty.tty.Flags&tty.FlagFreeze != 0 ||
			c.session.current.window != p.window || !p.hasCell() {
			continue
		}
		if p.flags&(paneRedraw|paneDrop) != 0 {
			return
		}
		at := tty.Place{X: p.x, Y: p.y}
		at.Left, at.Top = c.belowStatus(0, 0)
		c.tty.drawCommand(p, cmd, at)
	}
}

func (t *clientTTY) drawCommand(p *pane, cmd *screen.Command, at tty.Place) {
	t.drawing = p
	t.tty.Draw(cmd, at)
	t.drawing = nil
}

// Style returns the colors of the pane.
func (p *pane) Style() screen.Style { return p.defaultStyle() }

// defaultStyle returns the default colors of the pane, which depend on whether
// it is the active one.
func (p *pane) defaultStyle() screen.Style {
	if p.flags&paneStyleChanged != 0 {
		p.updateStyle()
	}
	st := screen.Style{FG: p.cachedCell.FG, BG: p.cachedCell.BG, Palette: p.palette, Dim: p.cachedDim}
	if p == p.window.active {
		st.Dim = p.cachedActiveDim
		if fg := p.cachedActiveCell.FG; fg != colour.Default {
			st.FG = fg
		}
		if bg := p.cachedActiveCell.BG; bg != colour.Default {
			st.BG = bg
		}
	}
	return st
}

// updateStyle reads the styles of the pane from the options.
func (p *pane) updateStyle() {
	p.flags &^= paneStyleChanged
	ft := p.srv().newFormats(nil, nil, formatNoJobs)
	ft.defaults(nil, nil, nil, p)
	base := grid.DefaultCell()
	base.FG, base.BG = p.palette.FG, p.palette.BG
	p.cachedCell, p.cachedActiveCell = base, base
	p.cachedActiveDim = p.options.AddStyle(&p.cachedActiveCell, "window-active-style", ft.expand).Dim
	p.cachedDim = p.options.AddStyle(&p.cachedCell, "window-style", ft.expand).Dim
}

// windowOffset returns the part of the window that the client shows.
func (c *client) windowOffset() area {
	v := &c.tty.tty.View
	return area{v.X, v.Y, v.SX, v.SY}
}

// hasBiggerWindow reports whether the client shows only a part of the window.
func (c *client) hasBiggerWindow() bool { return c.tty.tty.View.Bigger }

// updateOffset finds that part again, and draws the client when it changed.
func (c *client) updateOffset() {
	if c.flags&clientTerminal == 0 || c.session == nil || c.session.current == nil {
		return
	}
	w, d := c.session.current.window, c.tty.tty
	view := tty.Window{SX: w.width, SY: w.height}
	if p := w.active; p != nil && p.view.Shown.Mode&screen.ModeCursor != 0 {
		view.Cursor = &tty.Point{X: p.x + p.view.Shown.X, Y: p.y + p.view.Shown.Y}
	}
	if c.pan.window == w {
		view.Pan = &tty.Point{X: c.pan.x, Y: c.pan.y}
	}
	old := d.View
	changed := d.UpdateView(view, c.statusLines(), c.sideStatusWidth())
	if view.Pan != nil && d.View.Bigger {
		c.pan.x, c.pan.y = view.Pan.X, view.Pan.Y
	} else {
		c.pan.window = nil
	}
	if changed {
		c.logf("offset changed from %+v to %+v", old, d.View)
		c.flags |= clientRedrawWindow | clientRedrawStatus
	}
}

// updateWindowOffset does this for each client that shows the window.
func (s *server) updateWindowOffset(w *window) { w.eachClient((*client).updateOffset) }
