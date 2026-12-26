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
	"slices"

	"github.com/xo/hail/guests/tmux/internal/cmdlang"
	"github.com/xo/hail/guests/tmux/internal/key"
	"github.com/xo/hail/guests/tmux/internal/screen"
)

// mode is what a pane shows in place of its program, such as the copy mode.
type mode interface {
	// base returns what all modes have.
	base() *modeBase
	// start makes the screen. It returns nil when the mode cannot start.
	start(it *item, t *target, args *cmdlang.Args) *screen.Screen
	free()
	resize(width, height int)
	key(c *client, ses *session, l *link, k key.Code, m *key.MouseEvent)
}

// The parts that only some modes have.
type (
	// updater draws again when the status line does.
	updater interface{ update() }
	// styler reads its styles again.
	styler interface{ styleChanged() }
	// keyTabler looks up its keys in a table.
	keyTabler interface{ keyTable() string }
	// commander runs send-keys -X.
	commander interface {
		command(c *client, ses *session, l *link, args *cmdlang.Args, m *key.MouseEvent)
	}
	formatter interface{ addFormats(ft *formats) }
	// screener has another screen for capture-pane than the one it shows.
	screener interface{ otherScreen() *screen.Screen }
)

// modeBase is what all modes have.
type modeBase struct {
	name string
	// The mode hides the status line of its pane, or the scrollbars, or it
	// fills the window. One with noStack ends when another starts.
	hideStatus, hideScrollbars, fillWindow, noStack bool

	pane *pane
	// source is the pane whose content the copy mode shows.
	source *pane
	screen *screen.Screen
	// prefix is the number that the user typed before a command.
	prefix int
	// kill ends the pane with the mode.
	kill bool
}

func (m *modeBase) base() *modeBase { return m }

func (p *pane) modeName() string {
	if len(p.modes) == 0 {
		return ""
	}
	return p.modes[0].base().name
}

func (p *pane) inCopyMode() bool { return p.modeName() == copyModeName }
func (p *pane) inViewMode() bool { return p.modeName() == viewModeName }

const (
	copyModeName = "copy-mode"
	viewModeName = "view-mode"
)

// modeSet says what setMode did.
type modeSet int

const (
	modeStarted modeSet = 0
	// modeSame says that the pane is in the mode already, or that the mode
	// did not start.
	modeSame modeSet = 1
	// modePaneGone says that the end of the mode before ended the pane.
	modePaneGone modeSet = -1
)

// setMode starts a mode, or brings back one that another mode covers.
func (p *pane) setMode(m mode, source *pane, it *item, t *target, args *cmdlang.Args) modeSet {
	name := m.base().name
	if len(p.modes) > 0 {
		first := p.modes[0].base()
		if first.name == name {
			return modeSame
		}
		if first.noStack {
			kill := first.kill
			p.resetMode()
			if kill {
				return modePaneGone
			}
		}
	}
	old := p.modeName()
	if i := slices.IndexFunc(p.modes, func(o mode) bool { return o.base().name == name }); i >= 0 {
		m = p.modes[i]
		p.modes = slices.Insert(slices.Delete(p.modes, i, i+1), 0, m)
	} else {
		b := m.base()
		b.pane, b.source, b.prefix = p, source, 1
		p.modes = slices.Insert(p.modes, 0, m)
		if b.screen = m.start(it, t, args); b.screen == nil {
			p.modes = slices.DeleteFunc(p.modes, func(o mode) bool { return o == m })
			return modeSame
		}
	}
	m.base().kill = args != nil && args.Has('k')
	p.view.Shown = m.base().screen
	p.flags |= paneRedraw | paneRedrawScrollbar | paneChanged
	if name == copyModeName {
		m.resize(p.width, p.height)
	}
	p.modeChanged()
	p.fireMode("pane-mode-entered", old, name, true)
	p.fireMode("pane-mode-changed", old, name, true)
	return modeStarted
}

// resetMode ends the mode that the pane shows.
func (p *pane) resetMode() {
	if len(p.modes) == 0 {
		return
	}
	m := p.modes[0]
	p.modes = p.modes[1:]
	m.free()
	if len(p.modes) == 0 {
		p.flags &^= paneUnseenChanges
		p.view.Shown = p.base
	} else {
		p.view.Shown = p.modes[0].base().screen
		p.modes[0].resize(p.width, p.height)
	}
	p.flags |= paneRedraw | paneRedrawScrollbar | paneChanged
	p.modeChanged()
	old, name := m.base().name, p.modeName()
	p.fireMode("pane-mode-exited", old, name, false)
	p.fireMode("pane-mode-changed", old, name, false)
	if m.base().kill {
		p.srv().killPane(p)
	}
}

func (p *pane) modeChanged() {
	w := p.window
	w.layout.FixPanes()
	w.flags |= windowUpdatePointer
	w.redrawBorders()
	w.redrawStatus()
}

// modeTable returns the key table of the mode, or an empty name.
func (p *pane) modeTable() string {
	if len(p.modes) > 0 {
		if m, ok := p.modes[0].(keyTabler); ok {
			return m.keyTable()
		}
	}
	return ""
}

func (p *pane) stylesChanged() {
	if len(p.modes) > 0 {
		if m, ok := p.modes[0].(styler); ok {
			m.styleChanged()
		}
	}
}

func (p *pane) updateMode() {
	if len(p.modes) > 0 {
		if m, ok := p.modes[0].(updater); ok {
			m.update()
		}
	}
}
