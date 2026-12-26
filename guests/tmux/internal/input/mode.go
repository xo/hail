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

// This file translates the private modes of input.c of tmux (D107).

package input

import (
	"github.com/xo/hail/guests/tmux/internal/image"
	"github.com/xo/hail/guests/tmux/internal/screen"
)

// simpleMode returns the mode of the screen that a private mode turns on and
// off, or 0.
func simpleMode(n int) screen.Mode {
	switch n {
	case 1: // DECCKM
		return screen.ModeKeyCursor
	case 7: // DECAWM
		return screen.ModeWrap
	case 25: // DECTCEM
		return screen.ModeCursor
	case 1000:
		return screen.ModeMouseStandard
	case 1002:
		return screen.ModeMouseButton
	case 1003:
		return screen.ModeMouseAll
	case 1004:
		return screen.ModeFocus
	case 1005:
		return screen.ModeMouseUTF8
	case 1006:
		return screen.ModeMouseSGR
	case 2004:
		return screen.ModeBracketPaste
	}
	return 0
}

// privateSequence runs a sequence with the intermediate byte ?. It reports
// whether there is one that ends with c.
func (p *Parser) privateSequence(c byte) bool {
	switch c {
	case 'S':
		p.replyGraphics()
	case 'h', 'l':
		for i := range p.parameters {
			p.setPrivateMode(p.get(i, 0, -1), c == 'h')
		}
	case 'n':
		if p.get(0, 0, 0) == 996 {
			p.replyTheme()
		}
	default:
		return false
	}
	return true
}

// setPrivateMode runs DECSET or DECRST for one mode.
func (p *Parser) setPrivateMode(n int, on bool) {
	w := p.w
	switch n {
	case 3: // DECCOLM
		w.MoveCursor(0, 0, true)
		w.ClearScreen(p.cell.BG)
	case 6: // DECOM
		p.setMode(screen.ModeOrigin, on)
		w.MoveCursor(0, 0, true)
	case 12:
		p.setMode(screen.ModeCursorBlinking, on)
		w.SetMode(screen.ModeCursorBlinkingSet)
	case 1000, 1002, 1003:
		w.ClearMode(screen.ModesMouse)
		if on {
			w.SetMode(simpleMode(n))
		}
	case 1001:
		if !on {
			w.ClearMode(screen.ModesMouse)
		}
	case 47, 1047, 1049:
		if on {
			w.AlternateOn(&p.cell.Cell, n == 1049)
		} else {
			w.AlternateOff(&p.cell.Cell, n == 1049)
		}
	case 2026:
		switch {
		case !on:
			w.EndSync()
		case p.cfg.View != nil:
			p.cfg.View.StartSync()
		}
	case 2031:
		p.setMode(screen.ModeThemeUpdates, on)
		switch {
		case p.host == nil:
		case on:
			p.host.TellTheme()
		default:
			p.host.ForgetThemeChange()
		}
	default:
		p.setMode(simpleMode(n), on)
	}
}

// replyMode answers DECRQM for a mode of ANSI.
func (p *Parser) replyMode() {
	n, state := p.get(0, 0, 0), 0
	if n == 4 { // IRM
		state = onOff(p.w.Screen().Mode&screen.ModeInsert != 0)
	}
	if n > 0 {
		p.replyf("\x1b[%d;%d$y", n, state)
	}
}

// onOff returns the number of a mode in the answer to DECRQM.
func onOff(on bool) int {
	if on {
		return 1
	}
	return 2
}

// replyPrivateMode answers DECRQM for a private mode.
func (p *Parser) replyPrivateMode() {
	s := p.w.Screen()
	n, state := p.get(0, 0, 0), 0
	switch n {
	case 3: // DECCOLM is always off.
		state = 4
	case 6: // DECOM
		state = onOff(s.Mode&screen.ModeOrigin != 0)
	case 12:
		if s.CursorStyle != screen.CursorDefault || s.Mode&screen.ModeCursorBlinkingSet != 0 {
			state = onOff(s.Mode&screen.ModeCursorBlinking != 0)
		} else {
			state = onOff(blinks(p.cfg.Pane.Number("cursor-style")))
		}
	case 47, 1047, 1049:
		state = onOff(s.IsAlternate())
	case 2026:
		state = onOff(s.Mode&screen.ModeSync != 0)
	case 2031:
		state = onOff(s.Mode&screen.ModeThemeUpdates != 0)
	default:
		if m := simpleMode(n); m != 0 {
			state = onOff(s.Mode&m != 0)
		}
	}
	if n > 0 {
		p.replyf("\x1b[?%d;%d$y", n, state)
	}
}

// replyGraphics answers a question about the attributes of images. The number
// of colours is the only one that it knows.
func (p *Parser) replyGraphics() {
	if p.cfg.Images == nil || len(p.parameters) > 3 {
		return
	}
	n, m, o := p.get(0, 0, 0), p.get(1, 0, 0), p.get(2, 0, 0)
	if n == 1 && (m == 1 || m == 2 || m == 4) {
		p.replyf("\x1b[?%d;0;%dS", n, image.ColourRegisters)
	} else {
		p.replyf("\x1b[?%d;3;%dS", n, o)
	}
}
