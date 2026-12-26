/* $OpenBSD: window-copy.c,v 1.460 2026/12/21 09:31:36 nicm Exp $ */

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
	"github.com/xo/hail/guests/tmux/internal/char"
	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/tty"
)

// outputRange returns the place of the output of the command at the cursor, or
// with all of the whole text.
func (m *copyMode) outputRange(all bool) (grid.Range, bool) {
	if !all {
		return m.reader(0).OutputRange()
	}
	g := m.backing.Grid
	y := g.Rows() - 1
	return grid.Range{EndX: g.Line(y).Used(), EndY: y}, true
}

// output returns the text of outputRange. It is nil when there is none.
func (m *copyMode) output(all bool) []byte {
	r, ok := m.outputRange(all)
	if !ok {
		return nil
	}
	return m.rangeText(r)
}

// rangeText returns the text of a range without the last newline. It is nil
// when there is none.
func (m *copyMode) rangeText(r grid.Range) []byte {
	var out []byte
	for y := r.StartY; y <= r.EndY; y++ {
		first, last := 0, m.backing.SX()
		if y == r.StartY {
			first = r.StartX
		}
		if y == r.EndY {
			last = r.EndX
		}
		out = m.appendLine(out, y, first, last)
	}
	if n := len(out); n > 0 && out[n-1] == '\n' {
		out = out[:n-1]
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// selected returns the text of the selection, or of the match of the search at
// the cursor. ok is false when there is none.
func (m *copyMode) selected() (text []byte, ok bool) {
	s := &m.sel
	if !m.screen.HasSelection() && s.lines == linesNone {
		match := m.matchAtCursor()
		return []byte(match), match != ""
	}

	x, y, endX, endY := s.startX, s.startY, s.endX, s.endY
	if before(endX, endY, x, y) {
		x, y, endX, endY = endX, endY, x, y
	}
	length, wrapped := m.copyLength(endY)
	endX = min(endX, length)

	// The keys of emacs leave out the last character, and those of vi keep it.
	keep := 0
	if m.viKeys() {
		keep = 1
	}
	// The columns of the first line, of the last one and of the others.
	first, last := x, endX+keep
	otherFirst, otherLast := 0, m.screen.SX()
	if s.rectangle {
		// The column of the cursor is a part of it when the cursor is on the
		// left.
		side := s.endX
		if s.drag == dragEnd {
			side = s.startX
		}
		if side < m.cx {
			first, last = side, m.cx+keep
		} else {
			first, last = m.cx, side+1
		}
		otherFirst, otherLast = first, last
	}

	for row := y; row <= endY; row++ {
		from, to := otherFirst, otherLast
		if row == y {
			from = first
		}
		if row == endY {
			to = last
		}
		text = m.appendLine(text, row, from, to)
	}
	if len(text) == 0 {
		return nil, false
	}
	// The last newline goes away, but not when the keys of vi selected it.
	if (keep == 0 || last <= length) && (!wrapped || last != length) {
		text = text[:len(text)-1]
	}
	return text, true
}

// copyLength returns the length of a row for a copy. The spaces at the end of a
// wrapped line count.
func (m *copyMode) copyLength(y int) (length int, wrapped bool) {
	g := m.backing.Grid
	l := g.Line(y)
	if l != nil && l.Flags&grid.LineWrapped != 0 && l.Size() <= g.SX {
		return l.Size(), true
	}
	return m.lineLength(y), false
}

// appendLine adds the text of a row between two columns, and a newline unless
// the line goes on in the next row.
func (m *copyMode) appendLine(out []byte, y, first, last int) []byte {
	if first > last {
		return out
	}
	g := m.backing.Grid
	length, wrapped := m.copyLength(y)
	last = min(last, length)
	for x := min(first, length); x < last; x++ {
		c := g.Cell(x, y)
		if c.Flags&grid.FlagPadding != 0 {
			continue
		}
		d := c.Data
		if c.Flags&grid.FlagTab != 0 {
			d = char.OneByte('\t')
		}
		if d.Size == 1 && c.Attr&grid.AttrCharset != 0 {
			if s := (*tty.TTY)(nil).ACS(d.Bytes[0]); s != "" {
				out = append(out, s...)
				continue
			}
		}
		out = append(out, d.Bytes[:d.Size]...)
	}
	if !wrapped || last != length {
		out = append(out, '\n')
	}
	return out
}

// copyTarget says where a copy goes besides a pipe.
type copyTarget struct {
	// prefix is the start of the name of the buffer.
	prefix            string
	buffer, clipboard bool
}

// setClipboard sets the clipboard of the terminals when the option allows it.
func (m *copyMode) setClipboard(text []byte) {
	p := m.pane
	if p.srv().options.Number("set-clipboard") == 0 {
		return
	}
	w := p.view.Writer(nil)
	w.SetSelection("", text)
	w.Stop()
	p.srv().firePane("pane-set-clipboard", p)
}

func (m *copyMode) copyText(text []byte, to copyTarget) {
	p := m.pane
	if to.clipboard {
		// A pane that waits for a redraw sends nothing.
		waits := p.flags & paneRedraw
		if m.numbersActive() {
			p.flags &^= waits
		}
		m.setClipboard(text)
		p.flags |= waits
	}
	if to.buffer {
		p.srv().addBuffer(to.prefix, text)
	}
}

func (m *copyMode) copySelected(to copyTarget) {
	if text, ok := m.selected(); ok {
		m.copyText(text, to)
	}
}

// pipeSelected sends the selection to a command, and returns it.
func (m *copyMode) pipeSelected(ses *session, command string) (text []byte, ok bool) {
	text, ok = m.selected()
	if ok {
		m.pipe(ses, command, text)
	}
	return text, ok
}

// pipe runs a command that reads the text. An empty one is that of the option
// copy-command.
func (m *copyMode) pipe(ses *session, command string, text []byte) {
	s := m.pane.srv()
	if command == "" {
		command = s.options.Text("copy-command")
	}
	if command == "" {
		return
	}
	j, err := s.startJob(jobConfig{command: command, session: ses, flags: jobNoWait})
	if err != nil {
		s.log.Printf("copy mode: running %s: %v", command, err)
		return
	}
	if _, err := j.writer.Write(text); err != nil {
		s.log.Printf("copy mode: writing to %s: %v", command, err)
	}
}

// appendSelected adds the selection to the newest buffer.
func (m *copyMode) appendSelected() {
	text, ok := m.selected()
	if !ok {
		return
	}
	m.setClipboard(text)
	s := m.pane.srv()
	b := s.topBuffer()
	if b == nil {
		s.addBuffer("", text)
		return
	}
	joined := make([]byte, 0, len(b.data)+len(text))
	joined = append(append(joined, b.data...), text...)
	if err := s.setBuffer(b.name, joined); err != nil {
		s.log.Printf("copy mode: %v", err)
	}
}
