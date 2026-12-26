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

// This file translates the controls and the escape sequences of input.c of tmux (D107).

package input

import (
	"github.com/xo/hail/guests/tmux/internal/char"
	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/screen"
)

// The values of the option extended-keys that matter here.
const (
	extendedKeysOff    = 0
	extendedKeysAlways = 2
)

// clipboardOn is the value of the option set-clipboard that lets a program use
// the clipboard.
const clipboardOn = 2

// control runs a control character.
func (p *Parser) control(c byte) {
	p.stopChar()
	w, s := p.w, p.w.Screen()
	switch c {
	case '\a':
		if p.host != nil {
			p.host.Bell()
		}
	case '\b':
		w.Backspace()
	case '\t':
		p.tab()
	case '\n', '\v', '\f':
		w.Linefeed(false, p.cell.BG)
		if s.Mode&screen.ModeCRLF != 0 {
			w.CarriageReturn()
		}
	case '\r':
		w.CarriageReturn()
	case 0x0e: // SO
		p.cell.shifted = true
	case 0x0f: // SI
		p.cell.shifted = false
	}
	p.hasLast = false
}

// tab moves the cursor to the next tab stop. Over empty cells it writes a tab,
// so that a copy of the text has one.
func (p *Parser) tab() {
	s := p.w.Screen()
	x, y, last := s.X, s.Grid.HSize+s.Y, s.SX()-1
	if x >= last {
		return
	}
	first, empty := s.Grid.Cell(x, y), true
	for {
		if empty {
			c := s.Grid.Cell(x, y)
			empty = c.Data.Is(" ") && c.LooksEqual(&first)
		}
		if x++; x >= last || s.HasTab(x) {
			break
		}
	}
	width := x - s.X
	if !empty || width > char.Size {
		s.X = x
		return
	}
	first.SetTab(width)
	p.w.Add(&first)
}

// escape runs an escape sequence that ends with c.
func (p *Parser) escape(c byte) {
	if p.discard {
		return
	}
	w, s := p.w, p.w.Screen()
	switch string(p.intermediate) {
	case "":
		switch c {
		case '7':
			p.save()
		case '8':
			p.restore()
		case '=':
			w.SetMode(screen.ModeKeyKeypad)
		case '>':
			w.ClearMode(screen.ModeKeyKeypad)
		case 'D':
			w.Linefeed(false, p.cell.BG)
		case 'E':
			w.CarriageReturn()
			w.Linefeed(false, p.cell.BG)
		case 'H':
			s.SetTab(s.X, true)
		case 'M':
			w.ReverseIndex(p.cell.BG)
		case 'c':
			p.fullReset()
		case '\\':
			// This ends a string, and the change of the state did that.
		default:
			return
		}
	case "#":
		if c != '8' {
			return
		}
		w.AlignmentTest()
	case "(", ")":
		if c != '0' && c != 'B' {
			return
		}
		set := 0
		if p.intermediate[0] == ')' {
			set = 1
		}
		p.cell.lines[set] = c == '0'
	default:
		return
	}
	p.hasLast = false
}

// fullReset runs RIS.
func (p *Parser) fullReset() {
	if p.host != nil && p.host.ProgramStatus().State != "" {
		p.host.SetProgramStatus(ProgramStatus{})
		p.host.InfoChanged()
	}
	p.cfg.Palette.Clear()
	p.resetCell()
	p.w.Reset()
	p.w.FullRedraw()
}

// controlSequence runs a control sequence (CSI) that ends with c.
func (p *Parser) controlSequence(c byte) {
	if p.discard || !p.split() {
		return
	}
	known := false
	switch string(p.intermediate) {
	case "":
		known = p.moveSequence(c) || p.editSequence(c) || p.plainSequence(c)
	case "?":
		known = p.privateSequence(c)
	case ">":
		known = p.secondarySequence(c)
	case "$":
		if c == 'p' {
			p.replyMode()
			known = true
		}
	case "?$":
		if c == 'p' {
			p.replyPrivateMode()
			known = true
		}
	case " ":
		if c == 'q' {
			p.setCursorStyle()
			known = true
		}
	}
	if known {
		p.hasLast = false
	}
}

// count returns the first parameter as a number of at least 1. It reports false
// when the parameter is not a number.
func (p *Parser) count() (int, bool) {
	n := p.get(0, 1, 1)
	return n, n != -1
}

// moveSequence runs a sequence that moves the cursor. It reports whether there
// is one that ends with c.
func (p *Parser) moveSequence(c byte) bool {
	w, s := p.w, p.w.Screen()
	n, ok := p.count()
	switch c {
	case 'A', 'B', 'C', 'D', 'E', 'F', 'G', 'H', 'I', 'Z', '`', 'd', 'f':
		if !ok {
			return true
		}
	default:
		return false
	}
	switch c {
	case 'A':
		w.CursorUp(n)
	case 'B':
		w.CursorDown(n)
	case 'C':
		w.CursorRight(n)
	case 'D':
		w.CursorLeft(n)
	case 'E':
		w.CarriageReturn()
		w.CursorDown(n)
	case 'F':
		w.CarriageReturn()
		w.CursorUp(n)
	case 'G', '`':
		w.MoveCursor(n-1, -1, true)
	case 'H', 'f':
		if m := p.get(1, 1, 1); m != -1 {
			w.MoveCursor(m-1, n-1, true)
		}
	case 'd':
		w.MoveCursor(-1, n-1, true)
	case 'I':
		last := s.SX() - 1
		x := min(s.X, last)
		for ; x < last && n > 0; n-- {
			x++
			for x < last && !s.HasTab(x) {
				x++
			}
		}
		s.X = x
	case 'Z':
		x := min(s.X, s.SX()-1)
		for ; x > 0 && n > 0; n-- {
			x--
			for x > 0 && !s.HasTab(x) {
				x--
			}
		}
		s.X = x
	}
	return true
}

// editSequence runs a sequence that changes the text. It reports whether there
// is one that ends with c.
func (p *Parser) editSequence(c byte) bool {
	w, bg := p.w, p.cell.BG
	n, ok := p.count()
	var edit func(int, colour.Colour)
	switch c {
	case '@':
		edit = w.InsertCharacter
	case 'L':
		edit = w.InsertLine
	case 'M':
		edit = w.DeleteLine
	case 'P':
		edit = w.DeleteCharacter
	case 'S':
		edit = w.ScrollUp
	case 'T':
		edit = w.ScrollDown
	case 'X':
		edit = w.ClearCharacter
	case 'J':
		switch p.get(0, 0, 0) {
		case 0:
			w.ClearEndOfScreen(bg)
		case 1:
			w.ClearStartOfScreen(bg)
		case 2:
			w.ClearScreen(bg)
		case 3:
			// The console of Linux clears the history with this.
			if p.get(1, 0, 0) == 0 {
				w.ClearHistory()
			}
		}
		return true
	case 'K':
		switch p.get(0, 0, 0) {
		case 0:
			w.ClearEndOfLine(bg)
		case 1:
			w.ClearStartOfLine(bg)
		case 2:
			w.ClearLine(bg)
		}
		return true
	default:
		return false
	}
	if ok {
		edit(n, bg)
	}
	return true
}

// plainSequence runs each other sequence without an intermediate byte. It
// reports whether there is one that ends with c.
func (p *Parser) plainSequence(c byte) bool {
	w, s := p.w, p.w.Screen()
	switch c {
	case 'b':
		p.repeatLast()
	case 'c':
		p.replyAttributes()
	case 'g':
		switch p.get(0, 0, 0) {
		case 0:
			s.SetTab(s.X, false)
		case 3:
			s.ClearTabs()
		}
	case 'h', 'l':
		for i := range p.parameters {
			switch p.get(i, 0, -1) {
			case 4: // IRM
				p.setMode(screen.ModeInsert, c == 'h')
			case 34:
				p.setMode(screen.ModeCursorVeryVisible, c == 'l')
			}
		}
	case 'm':
		p.setStyle()
	case 'n':
		switch p.get(0, 0, 0) {
		case 5:
			p.replyf("\x1b[0n")
		case 6:
			p.replyf("\x1b[%d;%dR", s.Y+1, s.X+1)
		}
	case 'r':
		n, m := p.get(0, 1, 1), p.get(1, 1, s.SY())
		if n != -1 && m != -1 {
			w.SetScrollRegion(n-1, m-1)
		}
	case 's':
		p.save()
	case 't':
		p.windowOperation()
	case 'u':
		p.restore()
	default:
		return false
	}
	return true
}

// repeatLast runs REP. The text ends at the end of the next line at the latest.
func (p *Parser) repeatLast() {
	n, ok := p.count()
	if !ok || !p.hasLast {
		return
	}
	s := p.w.Screen()
	room := s.SX() - s.X
	if s.Mode&screen.ModeWrap != 0 {
		room += s.SX()
	}
	p.repeat(min(n, room))
}

// replyAttributes answers the question for the primary attributes (DA).
func (p *Parser) replyAttributes() {
	if p.get(0, 0, 0) != 0 {
		return
	}
	images, clipboard := "", ""
	if p.cfg.Images != nil {
		images = ";4"
	}
	if p.cfg.Server.Number("set-clipboard") == clipboardOn {
		clipboard = ";52"
	}
	p.replyf("\x1b[?1;2%s%sc", images, clipboard)
}

// setMode sets a mode or clears it.
func (p *Parser) setMode(m screen.Mode, on bool) {
	if on {
		p.w.SetMode(m)
	} else {
		p.w.ClearMode(m)
	}
}

// setCursorStyle runs DECSCUSR.
func (p *Parser) setCursorStyle() {
	n := p.get(0, 0, 0)
	if n == -1 {
		return
	}
	p.w.Screen().SetCursorStyle(n)
	if n == 0 {
		p.w.ClearMode(screen.ModeCursorBlinkingSet)
	}
}

// secondarySequence runs a sequence with the intermediate byte >. It reports
// whether there is one that ends with c.
func (p *Parser) secondarySequence(c byte) bool {
	switch c {
	case 'c':
		if p.get(0, 0, 0) == 0 {
			p.replyf("\x1b[>84;0;0c")
		}
	case 'm':
		always := p.cfg.Server.Number("extended-keys")
		if p.get(0, 0, 0) != 4 || always == extendedKeysOff {
			break
		}
		m := p.get(1, 0, 0)
		p.w.ClearMode(screen.ModesExtendedKeys)
		if m == 2 {
			p.w.SetMode(screen.ModeKeysExtended2)
		} else if m == 1 || always == extendedKeysAlways {
			p.w.SetMode(screen.ModeKeysExtended)
		}
	case 'n':
		if p.get(0, 0, 0) != 4 {
			break
		}
		p.w.ClearMode(screen.ModesExtendedKeys)
		if p.cfg.Server.Number("extended-keys") == extendedKeysAlways {
			p.w.SetMode(screen.ModeKeysExtended)
		}
	case 'q':
		if p.get(0, 0, 0) == 0 {
			p.replyf("\x1bP>|tmux %s\x1b\\", p.cfg.Version)
		}
	default:
		return false
	}
	return true
}

// windowOperation runs the sequences of xterm for windows.
func (p *Parser) windowOperation() {
	s := p.w.Screen()
	for i := 0; ; i++ {
		n := p.get(i, 0, -1)
		switch n {
		case -1:
			return
		case 3, 4, 8: // These have two parameters.
			if p.get(i+1, 0, -1) == -1 || p.get(i+2, 0, -1) == -1 {
				return
			}
			i += 2
		case 9, 10: // These have one.
			if i++; p.get(i, 0, -1) == -1 {
				return
			}
		case 14, 15:
			if p.host != nil {
				x, y := p.host.CellSize()
				p.replyf("\x1b[%d;%d;%dt", n-10, s.SY()*y, s.SX()*x)
			}
		case 16:
			if p.host != nil {
				x, y := p.host.CellSize()
				p.replyf("\x1b[6;%d;%dt", y, x)
			}
		case 18, 19:
			p.replyf("\x1b[%d;%d;%dt", n-10, s.SY(), s.SX())
		case 22:
			i++
			switch p.get(i, 0, -1) {
			case -1:
				return
			case 0, 2:
				s.PushTitle()
			}
		case 23:
			i++
			switch p.get(i, 0, -1) {
			case -1:
				return
			case 0, 2:
				s.PopTitle()
				if p.host != nil {
					p.host.TitleChanged(s.Title)
					p.host.InfoChanged()
				}
			}
		}
	}
}

// blinks reports whether a value of the option cursor-style is a cursor that
// blinks.
func blinks(style int64) bool { return style == 1 || style == 3 || style == 5 }

// defaultCell returns the default style with the hyperlink link.
func defaultCell(link uint32) grid.Cell {
	c := grid.DefaultCell()
	c.Link = link
	return c
}
