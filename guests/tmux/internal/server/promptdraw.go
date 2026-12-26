/*
 * Copyright (c) 2026 Nicholas Marriott <nicholas.marriott@gmail.com>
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

	"github.com/xo/hail/guests/tmux/internal/char"
	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/format"
	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/options"
	"github.com/xo/hail/guests/tmux/internal/screen"
	"github.com/xo/hail/guests/tmux/internal/style"
)

// promptLook is how a prompt looks in a mode.
type promptLook struct {
	base         grid.Cell
	style        string
	cursorStyle  int
	cursorColour colour.Colour
}

// promptLooks holds the options for the look of a prompt. command is for the
// command mode of vi.
type promptLooks struct {
	insert, command                 promptLook
	messageFormat, completionFormat string
}

func newPromptLooks(o *options.Set) promptLooks {
	look := func(style, cursor string) promptLook {
		return promptLook{
			base: o.StyleCell(style, nil), style: o.Text(style), cursorStyle: int(o.Number(cursor + "-style")),
			cursorColour: o.StyleCell(cursor+"-colour", nil).FG,
		}
	}
	return promptLooks{
		insert:        look("message-style", "prompt-cursor"),
		command:       look("message-command-style", "prompt-command-cursor"),
		messageFormat: o.Text("message-format"), completionFormat: o.Text("prompt-completion-format"),
	}
}

// inputFormats returns the formats of the prompt with its text.
func (q *prompt) inputFormats() *formats {
	ft := q.newFormats()
	ft.add("prompt_input", q.String())
	ft.add("prompt_flags", q.flags.String())
	ft.add("prompt_type", q.kind.String())
	mode := "0"
	if q.flags&promptCommandMode != 0 {
		mode = "1"
	}
	ft.add("command_prompt", mode)
	return ft
}

func (q *prompt) style(ft *formats) style.Style {
	l := &q.looks.insert
	if q.flags&promptCommandMode != 0 {
		l = &q.looks.command
	}
	sy := style.New(&l.base)
	base := grid.DefaultCell()
	if !sy.Parse(&base, ft.expandTime(l.style)) {
		return style.New(&l.base)
	}
	return sy
}

// shownText returns the text as the prompt shows it. After C-v there is a sign at
// the cursor.
func (q *prompt) shownText() []char.Data {
	if q.flags&promptQuoteNext == 0 {
		return q.text
	}
	return slices.Insert(slices.Clone(q.text), q.cursor, char.OneByte('^'))
}

// promptLayout says where the parts of a prompt are. The columns count from the
// left of the screen.
type promptLayout struct {
	style style.Style
	label string
	input []char.Data

	x, width              int
	labelWidth            int
	inputX, cursorX       int
	inputOffset, inputLen int
	// The matches start at the cursor. firstMatch is the first that shows.
	firstMatch, matchWidth int
	// onlyMatch is set when a match needs all of the columns.
	onlyMatch bool
}

// layout places the prompt in a number of columns from x.
func (q *prompt) layout(x, width int) promptLayout {
	chars := q.srv.chars
	l := promptLayout{input: q.shownText()}
	ft := q.inputFormats()
	l.style = q.style(ft)
	ft.add("message", ft.expandTime(q.label))
	l.label = ft.expandTime(q.looks.messageFormat)
	if width == 0 {
		return l
	}

	// The selected match, or the first, has a place.
	left := width
	l.labelWidth = format.Width(chars, l.label)
	for i := max(q.match-1, 0); i < len(q.matches); i++ {
		n := q.matchLabel(i).width
		if n == 0 {
			continue
		}
		if n >= width {
			l.onlyMatch, l.firstMatch = true, i
			l.width, l.matchWidth = width, width
			l.inputX, l.cursorX, l.x = x, x, x
			l.labelWidth = 0
			return l
		}
		left -= n
		if l.labelWidth >= left {
			l.labelWidth = left - 1
		}
		break
	}
	l.labelWidth = min(l.labelWidth, left)

	cursor := chars.StringWidth(l.input[:q.cursor])
	l.cursorX = l.labelWidth
	if left -= l.labelWidth; left != 0 {
		l.inputLen = min(chars.StringWidth(l.input), left)
		if cursor >= left {
			l.inputOffset, l.inputLen = cursor-left+1, left
		}
		l.cursorX += cursor - l.inputOffset
	}
	l.width = l.labelWidth + l.inputLen
	if q.cursor == len(l.input) && l.cursorX == l.width && l.width < width {
		l.width++
	}
	if len(q.matches) != 0 && l.cursorX < width {
		q.layoutMatches(&l, width-l.cursorX)
		l.width = max(l.width, l.cursorX+l.matchWidth)
	}
	l.width = min(l.width, width)

	l.x = x
	switch l.style.Align {
	case style.AlignCentre, style.AlignAbsoluteCentre:
		l.x += (width - l.width) / 2
	case style.AlignRight:
		l.x += width - l.width
	}
	l.inputX = l.x + l.labelWidth
	l.cursorX += l.x
	return l
}

// layoutMatches finds the matches that show in a number of columns.
func (q *prompt) layoutMatches(l *promptLayout, left int) {
	width := 0
	for i := range q.matches {
		n := q.matchLabel(i).width
		if n == 0 {
			continue
		}
		if i < q.match && width+1+n > left {
			// The selected match needs a group that starts later.
			l.firstMatch = i
			width = 0
		}
		width += 1 + n
		if width >= left && i+1 >= q.match {
			break
		}
	}
	l.matchWidth = min(width, left)
}

// putSpace writes a space that keeps its foreground, for a cursor that uses the
// color of its cell.
func putSpace(w *screen.Writer, base *grid.Cell) {
	c := *base
	c.Flags |= grid.FlagNoErase
	w.PutByte(&c, ' ')
}

// draw draws the prompt on a row, in a number of columns from x. It returns the
// column of the cursor.
func (q *prompt) draw(w *screen.Writer, x, width, row int) int {
	q.setCursor(w.Screen())
	l := q.layout(x, width)
	base := l.style.Cell
	w.MoveCursor(x, row, false)
	if l.style.Fill != colour.Default {
		w.ClearCharacter(width, l.style.Fill)
	}
	if q.cursor == len(l.input) && l.cursorX-x < width {
		w.MoveCursor(l.cursorX, row, false)
		putSpace(w, &base)
	}
	if l.width == 0 {
		return l.cursorX
	}
	w.MoveCursor(l.x, row, false)
	if l.labelWidth != 0 {
		drawFormat(w, &base, l.labelWidth, l.label)
	}
	w.MoveCursor(l.inputX, row, false)
	q.drawInput(w, &l, base)
	q.drawMatches(w, &l, row, &base)
	return l.cursorX
}

// drawInput draws the whole characters that show.
func (q *prompt) drawInput(w *screen.Writer, l *promptLayout, c grid.Cell) {
	base := c
	end := l.inputOffset + l.inputLen
	at := 0
	for rest := l.input; len(rest) > 0; {
		n, width := q.srv.chars.CellWidth(rest)
		cell := rest[:n]
		rest = rest[n:]
		if at < l.inputOffset {
			at += width
			continue
		}
		if at >= end || at+width > end {
			return
		}
		at += width
		for i := range cell {
			d := cell[i]
			if b := d.Bytes[0]; d.Size == 1 {
				if b == ' ' {
					putSpace(w, &base)
					continue
				}
				if b <= 0x1f || b == 0x7f {
					d = char.Data{Bytes: [char.Size]byte{'^', b ^ 0x40}, Have: 2, Size: 2, Width: 2}
				}
			}
			c.Data = d
			w.Cell(&c)
		}
	}
}

func (q *prompt) drawMatches(w *screen.Writer, l *promptLayout, row int, base *grid.Cell) {
	left, x := l.matchWidth, l.cursorX
	for i := l.firstMatch; i < len(q.matches) && left > 0; i++ {
		m := q.matchLabel(i)
		if m.width == 0 {
			continue
		}
		if !l.onlyMatch {
			w.MoveCursor(x, row, false)
			putSpace(w, base)
			x++
			if left--; left == 0 {
				return
			}
		}
		w.MoveCursor(x, row, false)
		if m.width > left {
			text := format.TrimLeft(q.srv.chars, m.text, left)
			if n := format.Width(q.srv.chars, text); n != 0 {
				drawFormat(w, base, n, text)
			}
			return
		}
		drawFormat(w, base, m.width, m.text)
		x += m.width
		left -= m.width
	}
}

// mouseMatch takes a click on a match. It returns false for a place without one.
func (q *prompt) mouseMatch(l *promptLayout, x int) (ok, redraw bool) {
	x -= l.cursorX
	if x < 0 || x >= l.matchWidth {
		return false, false
	}
	end := 0
	for i := l.firstMatch; i < len(q.matches); i++ {
		m := q.matchLabel(i)
		if m.width == 0 {
			continue
		}
		start := end
		if !l.onlyMatch {
			start++
		}
		end = start + m.width
		if x < start || x >= end {
			continue
		}
		if end > l.matchWidth {
			text := format.TrimLeft(q.srv.chars, m.text, l.matchWidth-start)
			if x-start >= format.Width(q.srv.chars, text) {
				break
			}
		}
		q.acceptMatch(i)
		return true, true
	}
	return true, false
}

// mouse takes a click at the column x on a prompt that draw drew in a number of
// columns from areaX.
func (q *prompt) mouse(x, areaX, width int) (r promptKeyResult, redraw bool) {
	if x < areaX || x >= areaX+width {
		return promptKeyNotHandled, false
	}
	l := q.layout(areaX, width)
	if ok, redraw := q.mouseMatch(&l, x); ok {
		return promptKeyHandled, redraw
	}
	if l.inputLen == 0 {
		return promptKeyHandled, false
	}
	chars := q.srv.chars
	target := min(l.inputOffset+max(x-l.inputX, 0), chars.StringWidth(l.input))
	at := 0
	for i := 0; at < len(l.input) && i < target; {
		n, w := chars.CellWidth(l.input[at:])
		at += n
		i += w
	}
	if q.flags&promptQuoteNext != 0 && at > q.cursor {
		at-- // the sign after C-v is not in the text
	}
	if q.flags&promptCommandMode != 0 && at != 0 && at == len(q.text) {
		at--
	}
	if at == q.cursor {
		return promptKeyHandled, false
	}
	q.cursor = at
	q.clearMatches()
	return promptKeyHandled, true
}
