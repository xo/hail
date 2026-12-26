/*
 * Copyright (c) 2009 Nicholas Marriott <nicholas.marriott@gmail.com>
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
	"strings"
	"time"

	"github.com/xo/hail/guests/tmux/internal/cmdlang"
	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/key"
	"github.com/xo/hail/guests/tmux/internal/screen"
	"github.com/xo/hail/guests/tmux/internal/strftime"
)

const clockModeName = "clock-mode"

// The size of a large digit, and the width with the space behind it.
const (
	digitSize = 5
	digitStep = digitSize + 1
)

// The rows of the large digits. The characters are in the order of digitOrder.
const (
	digitOrder = "0123456789:APM"

	digitRow0 = "#####" + "    #" + "#####" + "#####" + "#   #" + "#####" + "#####" +
		"#####" + "#####" + "#####" + "     " + "#####" + "#####" + "#   #"
	digitRow1 = "#   #" + "    #" + "    #" + "    #" + "#   #" + "#    " + "#    " +
		"    #" + "#   #" + "#   #" + "  #  " + "#   #" + "#   #" + "## ##"
	digitRow2 = "#   #" + "    #" + "#####" + "#####" + "#####" + "#####" + "#####" +
		"    #" + "#####" + "#####" + "     " + "#####" + "#####" + "# # #"
	digitRow3 = "#   #" + "    #" + "#    " + "    #" + "    #" + "    #" + "#   #" +
		"    #" + "#   #" + "    #" + "  #  " + "#   #" + "#    " + "#   #"
	digitRow4 = "#####" + "    #" + "#####" + "#####" + "    #" + "#####" + "#####" +
		"    #" + "#####" + "#####" + "     " + "#   #" + "#    " + "#   #"
)

// drawDigit draws a large character with the byte b in each of its places. A
// character that has no large form draws nothing.
func drawDigit(w *screen.Writer, x, y int, digit rune, c *grid.Cell, b byte) {
	at := strings.IndexRune(digitOrder, digit) * digitSize
	if at < 0 {
		return
	}
	for j, row := range [...]string{digitRow0, digitRow1, digitRow2, digitRow3, digitRow4} {
		for i := range digitSize {
			if row[at+i] != ' ' {
				w.MoveCursor(x+i, y+j, false)
				w.PutByte(c, b)
			}
		}
	}
}

// clockMode shows a large clock.
type clockMode struct {
	modeBase
	// shown is the second that the clock shows.
	shown int64
	timer *timer
}

func (it *item) cmdClockMode(*cmdlang.Args) result {
	it.target.pane.setMode(&clockMode{modeBase: modeBase{name: clockModeName}}, nil, it, nil, nil)
	return resultNormal
}

func (m *clockMode) start(*item, *target, *cmdlang.Args) *screen.Screen {
	p := m.pane
	m.shown = time.Now().Unix()
	m.startTimer()
	m.screen = p.srv().screens.New(p.base.SX(), p.base.SY(), 0)
	m.screen.Mode &^= screen.ModeCursor
	m.draw()
	return m.screen
}

func (m *clockMode) free() {
	m.timer.stop()
	m.screen.Free()
}

func (m *clockMode) resize(width, height int) {
	m.screen.Resize(width, height, false)
	m.draw()
}

// key ends the clock with any key.
func (m *clockMode) key(*client, *session, *link, key.Code, *key.MouseEvent) { m.pane.resetMode() }

// startTimer waits for the start of the next second.
func (m *clockMode) startTimer() {
	left := time.Second - time.Duration(time.Now().Nanosecond())
	m.timer = m.pane.srv().after(left, m.tick)
}

func (m *clockMode) tick() {
	if now := time.Now().Unix(); now != m.shown {
		m.shown = now
		m.draw()
		m.pane.flags |= paneRedraw
	}
	m.startTimer()
}

// clockText returns the time in one of the styles of the option
// clock-mode-style.
func clockText(style int64, t time.Time) string {
	half := "AM"
	if t.Hour() >= 12 {
		half = "PM"
	}
	switch style {
	case 0:
		return strftime.Format("%l:%M ", t) + half
	case 2:
		return strftime.Format("%l:%M:%S ", t) + half
	case 3:
		return strftime.Format("%H:%M:%S", t)
	}
	return strftime.Format("%H:%M", t)
}

func (m *clockMode) draw() {
	s, o := m.pane.srv(), m.pane.window.options
	ft := s.newFormats(nil, nil, 0)
	ft.defaults(nil, nil, nil, m.pane)
	look := o.StyleCell("clock-mode-colour", ft.expand)
	text := clockText(o.Number("clock-mode-style"), time.Now())

	w := screen.NewWriter(m.screen)
	defer w.Stop()
	w.ClearScreen(colour.Default)
	c := grid.DefaultCell()
	c.Flags |= grid.FlagNoPalette
	c.FG = look.FG
	width, height := m.screen.SX(), m.screen.SY()
	if width < digitStep*len(text) || height < digitStep {
		if width >= len(text) && height != 0 {
			w.MoveCursor(width/2-len(text)/2, height/2, false)
			w.Puts(&c, text)
		}
		return
	}
	c.BG = look.FG
	x, y := width/2-digitStep/2*len(text), height/2-digitStep/2
	for _, digit := range text {
		drawDigit(w, x, y, digit, &c, '#')
		x += digitStep
	}
}
