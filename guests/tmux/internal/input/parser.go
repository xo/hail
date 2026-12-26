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

// This file translates the states of input.c of tmux (D107).

// Package input reads the output of the programs in the panes.
//
// A [Parser] keeps the state of one pane between two reads. It writes text to
// the screen of the pane, runs the escape sequences, and answers the questions
// of the program. It reaches the server through a [Host]. A parser without a
// pane only writes to a screen, for the view mode.
//
// A question that only a terminal can answer goes to a client. The answers to
// later questions then wait, so that the program gets all of them in order. The
// client keeps its open questions in a [Requests].
//
// One goroutine owns the parsers and the requests of a server (D102).
package input

import (
	"fmt"
	"time"

	"github.com/xo/hail/guests/tmux/internal/char"
	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/screen"
)

const (
	// stringTime is how long a string can take.
	stringTime = 5 * time.Second
	// maxIntermediate, maxParameter and maxParameters are the limits of a
	// sequence: the bytes of each part, and the number of parameters.
	maxIntermediate = 3
	maxParameter    = 63
	maxParameters   = 23
	// firstSpace is the first size of the buffer of a string in C tmux. The
	// buffer doubles up to the option input-buffer-size, so the limit is a
	// power of two.
	firstSpace = 32
	// keepSpace is the largest buffer that the parser keeps.
	keepSpace = 4096
)

// state is a place in a sequence.
//
// The states follow https://vt100.net/emu/dec_ansi_parser with some changes:
// there are no controls of 8 bits, an OSC can also end with BEL, an APC sets the
// title, ESC k renames the window, and a DCS can hold every byte.
type state uint8

const (
	stateGround state = iota
	stateEscape
	stateEscapeIntermediate
	stateCSI
	stateCSIParameter
	stateCSIIntermediate
	stateCSIIgnore
	stateDCS
	stateDCSParameter
	stateDCSIntermediate
	stateDCSData
	stateDCSEscape
	stateDCSIgnore
	stateOSC
	stateAPC
	stateRename
	// stateString reads a string that has no use.
	stateString
)

// Config says what a parser works with.
type Config struct {
	// Server is the options of the server. Pane is the options of the pane, or
	// the global options of the windows for a parser without a pane.
	Server, Pane Options
	Timers       Timers

	// View and Host are the pane and the server. Both are nil for a parser
	// without a pane.
	View *screen.Pane
	Host Host
	// Palette is the palette of the pane, or nil.
	Palette *colour.Palette
	// Images draws the images. When it is nil, the parser works as a tmux
	// without images.
	Images Images

	// Version is the version of tmux that a program can ask for.
	Version string
}

// cell is the style of the text, with the character sets.
type cell struct {
	grid.Cell
	// shifted says that G1 is in use and not G0. lines says for each of them
	// that it holds the characters for lines.
	shifted bool
	lines   [2]bool
}

// hasLines reports whether the text is of the set of the lines.
func (c *cell) hasLines() bool {
	if c.shifted {
		return c.lines[1]
	}
	return c.lines[0]
}

// Parser reads the output of one program.
type Parser struct {
	cfg  Config
	host Host

	// w is the writer of the call that runs.
	w *screen.Writer

	cell cell
	// saved, savedX, savedY and savedMode are what DECSC keeps.
	saved          cell
	savedX, savedY int
	savedMode      screen.Mode

	state        state
	intermediate []byte
	parameter    []byte
	parameters   []parameter
	// data is the string, and space the size of its buffer in C tmux.
	data  []byte
	space int
	// bell says that BEL ended the string.
	bell bool
	// discard says that a part of the sequence was too long.
	discard bool
	// timing says that TimerString runs.
	timing bool
	// pending holds the bytes since the last ground state.
	pending []byte
	// limit is the option input-buffer-size.
	limit int

	// char is the character that is not complete, when started is true.
	char    char.Data
	started bool
	// last is the character that REP repeats, when hasLast is true.
	last    char.Data
	hasLast bool

	requests []*request
	// waiting says that TimerRequest runs.
	waiting bool
}

// New returns a parser (input_init).
func New(cfg Config) *Parser {
	p := &Parser{cfg: cfg, host: cfg.Host}
	p.Reset(false)
	return p
}

// Close stops the timers, removes the requests and ends a synchronized update.
// The parser is not in use after that (input_free).
func (p *Parser) Close() {
	for len(p.requests) > 0 {
		p.requests[0].remove()
	}
	p.stopTimer()
	if p.cfg.Images != nil {
		p.cfg.Images.Close()
	}
	if p.cfg.View != nil {
		p.cfg.View.StopSync()
	}
}

// Reset forgets the sequence that is not complete, and the style. With screen, it
// also resets the screen of the pane (input_reset).
//
// A character that is not complete stays, as in C tmux.
func (p *Parser) Reset(screen bool) {
	p.resetCell()
	if screen && p.cfg.View != nil {
		w := p.writer()
		w.Reset()
		w.Stop()
	}
	p.clear()
	p.state = stateGround
	p.ground()
	p.hasLast = false
}

// Pending returns the bytes of the sequence that is not complete, for
// capture-pane -P. They are good until the next call (input_pending).
func (p *Parser) Pending() []byte { return p.pending }

// Expire is what the server calls when a timer of the parser ends.
func (p *Parser) Expire(t Timer) {
	switch t {
	case TimerString:
		p.timing = false
		p.Reset(false)
	case TimerRequest:
		p.waiting = false
		p.dropRequests()
	}
}

// writer returns a writer to the base screen of the pane. While the pane shows a
// mode, no client sees the changes.
func (p *Parser) writer() *screen.Writer {
	v := p.cfg.View
	var w *screen.Writer
	if v.Shown == v.Base {
		w = v.Writer(v.Base)
	} else {
		w = screen.NewWriter(v.Base)
	}
	w.Input = true
	return w
}

// Parse reads output of the program in the pane (input_parse_buffer). The
// parser must have a pane.
func (p *Parser) Parse(b []byte) {
	if len(b) == 0 {
		return
	}
	p.host.Output()
	p.run(p.writer(), b)
}

// ParseScreen writes to a screen that no pane shows (input_parse_screen).
func (p *Parser) ParseScreen(s *screen.Screen, b []byte) {
	if len(b) == 0 {
		return
	}
	w := screen.NewWriter(s)
	w.Input = true
	p.run(w, b)
}

func (p *Parser) run(w *screen.Writer, b []byte) {
	p.w = w
	p.limit = int(p.cfg.Server.Number("input-buffer-size"))
	for len(b) > 0 {
		c := b[0]
		if p.state == stateGround {
			if c >= 0x20 && c < 0x7f {
				b = b[p.text(b):]
				continue
			}
			// Everything but a printable character can change the style.
			w.End()
		}
		p.step(c)
		if p.state != stateGround && len(p.pending) < p.limit {
			p.pending = append(p.pending, c)
		}
		b = b[1:]
	}
	w.Stop()
	p.w = nil
}

// text writes the printable characters at the start of b. It returns how many it
// wrote, which is at least one.
func (p *Parser) text(b []byte) int {
	if !p.started && !p.cell.hasLines() {
		if n := p.w.AddText(&p.cell.Cell, b); n > 0 {
			p.cell.Data = char.OneByte(b[n-1])
			p.last, p.hasLast = p.cell.Data, true
			return n
		}
	}
	p.stopChar()
	p.last, p.hasLast = char.OneByte(b[0]), true
	p.repeat(1)
	p.cell.Attr &^= grid.AttrCharset
	return 1
}

// repeat writes the last character n times. The style keeps the set after that,
// and the next character that is not ASCII uses it, as in C tmux.
func (p *Parser) repeat(n int) {
	p.cell.Attr &^= grid.AttrCharset
	if p.cell.hasLines() {
		p.cell.Attr |= grid.AttrCharset
	}
	p.cell.Data = p.last
	for range n {
		p.w.Add(&p.cell.Cell)
	}
}

// stopChar writes the replacement character for one that is not complete.
func (p *Parser) stopChar() {
	if p.started {
		p.cell.Data = char.Data{Have: 3, Size: 3, Width: 1}
		copy(p.cell.Data.Bytes[:], "\uFFFD")
		p.w.Add(&p.cell.Cell)
	}
	p.started = false
}

// highByte reads a byte of a character that is not ASCII.
func (p *Parser) highByte(c byte) {
	p.hasLast = false
	if !p.started {
		p.started = true
		if p.char.Open(c) != char.More {
			p.stopChar()
		}
		return
	}
	switch p.w.Screen().Grid.Pool().Chars.Append(&p.char, c) {
	case char.Invalid:
		p.stopChar()
	case char.Done:
		p.started = false
		p.cell.Data = p.char
		p.w.Add(&p.cell.Cell)
		p.last, p.hasLast = p.char, true
	}
}

// step reads one byte that is not printable text in the ground state.
func (p *Parser) step(c byte) {
	// A DCS can hold every byte.
	switch p.state {
	case stateDCSData:
		if c == 0x1b {
			p.state = stateDCSEscape
		} else {
			p.collect(c)
		}
		return
	case stateDCSEscape:
		if c == '\\' {
			p.device()
			p.enter(stateGround)
		} else {
			p.collect(c)
			p.state = stateDCSData
		}
		return
	}

	switch c {
	case 0x18, 0x1a:
		// This ends a string too, and does not stop it from having its effect.
		p.control(c)
		p.enter(stateGround)
		return
	case 0x1b:
		p.enter(stateEscape)
		return
	}

	switch p.state {
	case stateGround:
		switch {
		case c < 0x20:
			p.control(c)
		case c >= 0x80:
			p.highByte(c)
		}
	case stateEscape, stateEscapeIntermediate:
		p.stepEscape(c)
	case stateCSI, stateCSIParameter, stateCSIIntermediate, stateCSIIgnore:
		p.stepCSI(c)
	case stateDCS, stateDCSParameter, stateDCSIntermediate:
		p.stepDCS(c)
	case stateOSC:
		if c == 0x07 {
			p.bell = true
			p.enter(stateGround)
			return
		}
		fallthrough
	case stateAPC, stateRename:
		if c >= 0x20 {
			p.collect(c)
		}
	}
}

func (p *Parser) stepEscape(c byte) {
	switch {
	case c < 0x20:
		p.control(c)
		return
	case c < 0x30:
		p.addIntermediate(c)
		p.state = stateEscapeIntermediate
		return
	case c >= 0x7f:
		return
	}
	if p.state == stateEscape {
		switch c {
		case 'P':
			p.enter(stateDCS)
			return
		case 'X', '^':
			p.enter(stateString)
			return
		case '[':
			p.enter(stateCSI)
			return
		case ']':
			p.enter(stateOSC)
			return
		case '_':
			p.enter(stateAPC)
			return
		case 'k':
			p.enter(stateRename)
			return
		}
	}
	p.escape(c)
	p.enter(stateGround)
}

func (p *Parser) stepCSI(c byte) {
	switch {
	case c < 0x20:
		p.control(c)
	case c >= 0x7f:
	case p.state == stateCSIIgnore:
		if c >= 0x40 {
			p.enter(stateGround)
		}
	case c < 0x30:
		p.addIntermediate(c)
		p.state = stateCSIIntermediate
	case c >= 0x40:
		p.controlSequence(c)
		p.enter(stateGround)
	case p.state == stateCSIIntermediate:
		p.state = stateCSIIgnore
	case c < 0x3c:
		p.addParameter(c)
		p.state = stateCSIParameter
	case p.state == stateCSI:
		p.addIntermediate(c)
		p.state = stateCSIParameter
	default:
		p.state = stateCSIIgnore
	}
}

func (p *Parser) stepDCS(c byte) {
	switch {
	case c < 0x20, c >= 0x7f:
	case c < 0x30:
		p.addIntermediate(c)
		p.state = stateDCSIntermediate
	case c >= 0x40:
		p.collect(c)
		p.state = stateDCSData
	case p.state == stateDCSIntermediate, c == ':':
		p.state = stateDCSIgnore
	case c < 0x3c:
		p.addParameter(c)
		p.state = stateDCSParameter
	case p.state == stateDCS:
		p.addIntermediate(c)
		p.state = stateDCSParameter
	default:
		p.state = stateDCSIgnore
	}
}

// enter ends the state and starts another one.
func (p *Parser) enter(s state) {
	switch p.state {
	case stateOSC:
		p.command()
	case stateAPC:
		p.application()
	case stateRename:
		p.rename()
	}
	p.state = s
	switch s {
	case stateGround:
		p.ground()
	case stateEscape, stateCSI:
		p.clear()
	case stateDCS, stateOSC, stateAPC, stateRename, stateString:
		p.clear()
		p.timing = true
		p.cfg.Timers.StartTimer(TimerString, stringTime)
		p.hasLast = false
	}
}

func (p *Parser) stopTimer() {
	if p.timing {
		p.timing = false
		p.cfg.Timers.StopTimer(TimerString)
	}
}

// clear forgets the parts of the sequence.
func (p *Parser) clear() {
	p.stopTimer()
	p.intermediate = p.intermediate[:0]
	p.parameter = p.parameter[:0]
	p.data = p.data[:0]
	p.bell, p.discard = false, false
}

// ground ends a sequence.
func (p *Parser) ground() {
	p.stopTimer()
	p.space = firstSpace
	p.pending = p.pending[:0]
	if cap(p.pending) > keepSpace {
		p.pending = nil
	}
	if cap(p.data) > keepSpace {
		p.data = nil
	}
}

func (p *Parser) addIntermediate(c byte) {
	if len(p.intermediate) == maxIntermediate {
		p.discard = true
		return
	}
	p.intermediate = append(p.intermediate, c)
}

func (p *Parser) addParameter(c byte) {
	if len(p.parameter) == maxParameter {
		p.discard = true
		return
	}
	p.parameter = append(p.parameter, c)
}

// collect adds a byte to the string.
func (p *Parser) collect(c byte) {
	for len(p.data)+1 >= p.space {
		if p.space*2 > p.limit {
			p.discard = true
			return
		}
		p.space *= 2
	}
	p.data = append(p.data, c)
}

// resetCell sets the style back, and what DECSC kept. The origin mode that it
// kept stays, as in C tmux.
func (p *Parser) resetCell() {
	p.cell = cell{Cell: grid.DefaultCell()}
	p.saved, p.savedX, p.savedY = p.cell, 0, 0
}

// save keeps the style and the cursor (DECSC).
func (p *Parser) save() {
	s := p.w.Screen()
	p.saved, p.savedX, p.savedY, p.savedMode = p.cell, s.X, s.Y, s.Mode
}

// restore brings back what save kept (DECRC).
func (p *Parser) restore() {
	p.cell = p.saved
	if p.savedMode&screen.ModeOrigin != 0 {
		p.w.SetMode(screen.ModeOrigin)
	} else {
		p.w.ClearMode(screen.ModeOrigin)
	}
	p.w.MoveCursor(p.savedX, p.savedY, false)
}

// replyf answers a question of the program.
func (p *Parser) replyf(format string, args ...any) {
	p.reply(fmt.Sprintf(format, args...))
}
