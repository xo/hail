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

// This file translates the cursor, the regions and the modes of tty.c of tmux
// (D107).

package tty

import (
	"encoding/base64"
	"fmt"
	"strings"

	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/feature"
	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/screen"
)

// clearStatus removes the program status.
const clearStatus = "\x1b]7501;state=clear\x1b\\"

// Invalidate forgets the state of the terminal and sets it again. The server
// calls it when something else can have written to the terminal.
func (t *TTY) Invalidate() {
	t.cell, t.last = grid.DefaultCell(), grid.DefaultCell()
	t.ForgetCursor()
	t.rupper, t.rlower = unknown, unknown
	t.rleft, t.rright = unknown, unknown
	if t.Flags&FlagStarted == 0 {
		t.Mode = screen.ModeCursor
		return
	}
	if t.hasMargins() {
		t.put(CapENMG)
	}
	t.put(CapSGR0)
	t.Mode = screen.ModesAll
	t.UpdateMode(screen.ModeCursor, nil)
	t.Cursor(0, 0)
	t.RegionOff()
	t.MarginOff()
}

// Reset sets the default style.
func (t *TTY) Reset() {
	base := grid.DefaultCell()
	if !t.cell.Equal(&base) {
		if t.cell.Link != 0 {
			t.putStrings(CapHLS, "", "")
		}
		if t.cell.Attr&grid.AttrCharset != 0 && t.needsACS() {
			t.put(CapRMACS)
		}
		t.put(CapSGR0)
		t.cell = base
	}
	t.last = base
}

func (t *TTY) hasMargins() bool { return t.term.flags&feature.Margins != 0 }

// RegionOff makes the whole terminal the scroll region.
func (t *TTY) RegionOff() { t.region(0, uint32(t.SY)-1) }

// MarginOff makes the scroll region as wide as the terminal.
func (t *TTY) MarginOff() { t.margin(0, uint32(t.SX)-1) }

func (t *TTY) region(upper, lower uint32) {
	if t.rlower == lower && t.rupper == upper || !t.term.Has(CapCSR) {
		return
	}
	t.rupper, t.rlower = upper, lower

	// Some terminals keep the flag for a wrap when the region moves the cursor,
	// so it moves away from the last column first.
	if t.cx >= uint32(t.SX) {
		if t.cy == unknown {
			t.cursor(0, 0)
		} else {
			t.cursor(0, t.cy)
		}
	}
	t.putRegion()
	t.ForgetCursor()
}

func (t *TTY) putRegion() { t.put2(CapCSR, int(int32(t.rupper)), int(int32(t.rlower))) }

func (t *TTY) margin(left, right uint32) {
	if !t.hasMargins() || t.rleft == left && t.rright == right {
		return
	}
	t.putRegion()
	t.rleft, t.rright = left, right
	if left == 0 && right == uint32(t.SX)-1 {
		t.put(CapCLMG)
	} else {
		t.put2(CapCMG, int(int32(left)), int(int32(right)))
	}
	t.ForgetCursor()
}

// Cursor moves the cursor to the column x and the row y.
func (t *TTY) Cursor(x, y int) { t.cursor(uint32(x), uint32(y)) }

// cursor moves the cursor with the shortest sequence that the terminal has. The
// numbers can overflow, as in C.
func (t *TTY) cursor(x, y uint32) {
	if t.Flags&FlagBlock != 0 {
		return
	}
	sx := uint32(t.SX)
	// The place after the last column is good only when the cursor is there.
	if x == t.cx && y == t.cy && x == sx {
		return
	}
	x = min(x, sx-1)
	if x == t.cx && y == t.cy {
		return
	}
	if t.cx > sx-1 || !t.moveCursor(x, y) {
		t.put2(CapCUP, int(int32(y)), int(int32(x)))
	}
	t.cx, t.cy = x, y
}

// moveCursor moves the cursor from where it is. It reports false when that needs
// both numbers of the new place.
func (t *TTY) moveCursor(x, y uint32) bool {
	term := t.term
	fromX, fromY := t.cx, t.cy
	leftEdge := !t.hasMargins() || t.rleft == 0
	switch {
	case x == 0 && y == 0 && term.Has(CapHOME):
		t.put(CapHOME)
	case x == 0 && y == fromY+1 && fromY != t.rlower && leftEdge:
		t.putc('\r')
		t.putc('\n')
	case y == fromY:
		// change is positive to the left.
		change := int32(fromX - x)
		switch {
		case x == 0 && leftEdge:
			t.putc('\r')
		case x == fromX-1 && term.Has(CapCUB1):
			t.put(CapCUB1)
		case x == fromX+1 && term.Has(CapCUF1):
			t.put(CapCUF1)
		case magnitude(change) > x && term.Has(CapHPA):
			t.put1(CapHPA, int(x))
		case change > 0 && term.Has(CapCUB) && !t.hasMargins():
			if change == 2 && term.Has(CapCUB1) {
				t.put(CapCUB1)
				t.put(CapCUB1)
			} else {
				t.put1(CapCUB, int(change))
			}
		case change < 0 && term.Has(CapCUF) && !t.hasMargins():
			t.put1(CapCUF, -int(change))
		default:
			return false
		}
	case x == fromX:
		// change is positive upwards. The relative sequences stop at the scroll
		// region.
		change := int32(fromY - y)
		switch {
		case fromY != t.rupper && y == fromY-1 && term.Has(CapCUU1):
			t.put(CapCUU1)
		case fromY != t.rlower && y == fromY+1 && term.Has(CapCUD1):
			t.put(CapCUD1)
		case magnitude(change) > y, change < 0 && y-uint32(change) > t.rlower, change > 0 && y-uint32(change) < t.rupper:
			if !term.Has(CapVPA) {
				return false
			}
			t.put1(CapVPA, int(int32(y)))
		case change > 0 && term.Has(CapCUU):
			t.put1(CapCUU, int(change))
		case change < 0 && term.Has(CapCUD):
			t.put1(CapCUD, -int(change))
		default:
			return false
		}
	default:
		return false
	}
	return true
}

func magnitude(n int32) uint32 {
	if n < 0 {
		return -uint32(n)
	}
	return uint32(n)
}

// forceCursorColour sets the colour of the cursor, or with [colour.None] the one
// of the terminal.
func (t *TTY) forceCursorColour(c colour.Colour) {
	if c != colour.None {
		c = t.themeColour(c).ForceRGB()
	}
	if c == t.cursorColour {
		return
	}
	if c == colour.None {
		t.put(CapCR)
	} else {
		r, g, b := c.Split()
		t.Puts(t.term.Expand(CapCS, fmt.Sprintf("rgb:%02x/%02x/%02x", r, g, b)))
	}
	t.cursorColour = c
}

// updateCursor sets the colour, the shape and the visibility of the cursor. It
// returns the mode with the blinking that the options ask for.
func (t *TTY) updateCursor(mode screen.Mode, s *screen.Screen) screen.Mode {
	if s != nil {
		c := s.CursorColour
		if c == colour.None {
			c = s.DefaultCursorColour
		}
		t.forceCursorColour(c)
	}
	if mode&screen.ModeCursor == 0 {
		if t.Mode&screen.ModeCursor != 0 {
			t.put(CapCIVIS)
		}
		return mode
	}

	style := t.cursorStyle
	if s != nil {
		if style = s.CursorStyle; style == screen.CursorDefault {
			if mode&screen.ModeCursorBlinkingSet == 0 {
				mode = mode&^screen.ModeCursorBlinking | s.DefaultMode&screen.ModeCursorBlinking
			}
			style = s.DefaultCursorStyle
		}
	}
	if (mode^t.Mode)&screen.ModesCursor == 0 && style == t.cursorStyle {
		return mode
	}

	// Without a shape, or when the terminal cannot change it, a cursor that
	// blinks is the very visible one.
	t.put(CapCNORM)
	blinking := mode&screen.ModeCursorBlinking != 0
	switch {
	case style == screen.CursorDefault:
		if t.cursorStyle != screen.CursorDefault {
			if t.term.Has(CapSE) {
				t.put(CapSE)
			} else {
				t.put1(CapSS, 0)
			}
		}
		if mode&(screen.ModeCursorBlinking|screen.ModeCursorVeryVisible) != 0 {
			t.put(CapCVVIS)
		}
	case t.term.Has(CapSS):
		n := 2 * int(style)
		if blinking {
			n--
		}
		t.put1(CapSS, n)
	case blinking:
		t.put(CapCVVIS)
	}
	t.cursorStyle = style
	return mode
}

// UpdateMode sets the modes of the terminal: the cursor and the mouse. s has the
// cursor, and is nil when that does not change.
func (t *TTY) UpdateMode(mode screen.Mode, s *screen.Screen) {
	if t.Flags&FlagNoCursor != 0 {
		mode &^= screen.ModeCursor
	}
	mode = mode&^screen.ModeCursorBlinking | t.updateCursor(mode, s)&screen.ModeCursorBlinking

	if (mode^t.Mode)&screen.ModesMouse != 0 && t.term.Has(CapKMOUS) {
		// Terminals keep these modes in different ways, so all of them go off
		// first.
		t.Puts("\x1b[?1006l\x1b[?1000l\x1b[?1002l\x1b[?1003l")
		if mode&screen.ModesMouse != 0 {
			t.Puts("\x1b[?1006h")
		}
		switch {
		case mode&screen.ModeMouseAll != 0:
			t.Puts("\x1b[?1000h\x1b[?1002h\x1b[?1003h")
		case mode&screen.ModeMouseButton != 0:
			t.Puts("\x1b[?1000h\x1b[?1002h")
		case mode&screen.ModeMouseStandard != 0:
			t.Puts("\x1b[?1000h")
		}
		if mode&screen.ModesMouse != 0 && t.pointer != "" {
			t.Puts(t.term.Expand(CapSPT, t.pointer))
		}
	}
	t.Mode = mode
}

// SyncStart starts a synchronized update, and SyncEnd ends it.
func (t *TTY) SyncStart() {
	if t.Flags&(FlagBlock|FlagSyncing) != 0 {
		return
	}
	t.Flags |= FlagSyncing
	t.syncOffset = len(t.Output())
	t.put1(CapSYNC, 1)
}

// SyncEnd is described at [TTY.SyncStart].
func (t *TTY) SyncEnd() {
	if t.Flags&FlagBlock != 0 || t.Flags&FlagSyncing == 0 {
		return
	}
	t.Flags &^= FlagSyncing
	t.put1(CapSYNC, 2)
}

// SetTitle sets the title of the terminal.
func (t *TTY) SetTitle(title string) { t.setStatusLine(CapTSL, title) }

// SetPath tells the terminal the path of the active pane (OSC 7).
func (t *TTY) SetPath(path string) { t.setStatusLine(CapSWD, path) }

func (t *TTY) setStatusLine(start Cap, s string) {
	if t.term.Has(start) && t.term.Has(CapFSL) {
		t.put(start)
		t.Puts(s)
		t.put(CapFSL)
	}
}

// SetPointer sets the shape of the pointer of the mouse. A name with other
// characters than letters, digits, - and _ has no effect.
func (t *TTY) SetPointer(shape string) {
	if !t.term.Has(CapSPT) || shape == "" || shape == t.pointer {
		return
	}
	for _, c := range []byte(shape) {
		if (c|0x20 < 'a' || c|0x20 > 'z') && (c < '0' || c > '9') && c != '-' && c != '_' {
			return
		}
	}
	t.pointer = shape
	t.Puts(t.term.Expand(CapSPT, shape))
}

// ResetPointer sets the shape that the terminal had.
func (t *TTY) ResetPointer() {
	if t.pointer != "" {
		t.Puts(t.term.Expand(CapSPT, ""))
		t.pointer = ""
	}
}

// SetSelection sets the clipboard of the terminal. clip names it, or is empty.
func (t *TTY) SetSelection(clip string, data []byte) {
	if t.Flags&FlagStarted != 0 && t.term.Has(CapMS) {
		t.Flags |= FlagNoBlock
		t.putStrings(CapMS, clip, base64.StdEncoding.EncodeToString(data))
	}
}

// SetProgress shows a progress bar.
func (t *TTY) SetProgress(p screen.Progress) { t.put2(CapSPB, int(p.State), p.Percent) }

// ProgramStatus is what a program tells about itself (OSC 7501). A nil App or
// Message is one that the program did not give.
type ProgramStatus struct {
	State, Kind  string
	App, Message *string
}

// SetProgramStatus shows the status of a program. A nil one removes it.
func (t *TTY) SetProgramStatus(p *ProgramStatus) {
	if t.Flags&FlagStarted == 0 || t.Flags&FlagBlock != 0 || t.term.flags&feature.ProgramStatus == 0 {
		return
	}
	s := clearStatus
	if p != nil {
		var b strings.Builder
		b.WriteString("\x1b]7501;state=" + p.State)
		if p.Kind != "" {
			b.WriteString(":kind=" + p.Kind)
		}
		if p.App != nil {
			b.WriteString(":app=" + *p.App)
		}
		if p.Message != nil {
			b.WriteString(":msg=" + base64.StdEncoding.EncodeToString([]byte(*p.Message)))
		}
		b.WriteString("\x1b\\")
		s = b.String()
	}
	if s != t.status {
		t.Puts(s)
		t.status = s
	}
}
