/*
 * Copyright (c) 2019 Nicholas Marriott <nicholas.marriott@gmail.com>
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

// This file translates the parts of format-draw.c of tmux that draw more than
// one line (D107).

package formatdraw

import (
	"strings"

	"github.com/xo/hail/guests/tmux/internal/format"
	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/screen"
	"github.com/xo/hail/guests/tmux/internal/style"
)

// Area is where DrawLines draws. X is a column of the screen, and the first
// line goes to the row of the cursor.
type Area struct {
	X, Width, Height int
}

// marker says whether a line shows that a list goes on.
type marker uint8

const (
	noMarker marker = iota
	upMarker
	downMarker
)

// textLine is one line of a text.
type textLine struct {
	text string
	// pen is the style at the start of the line.
	pen    pen
	inList bool
	focus  bool
	marker marker
}

// classify remembers the kind of the list that a character of the line is in.
func (l *textLine) classify(kind style.List) {
	switch kind {
	case style.ListOn:
		l.inList = true
	case style.ListFocus:
		l.inList, l.focus = true, true
	case style.ListLeftMarker:
		if l.marker == noMarker {
			l.marker = upMarker
		}
	case style.ListRightMarker:
		if l.marker == noMarker {
			l.marker = downMarker
		}
	case style.ListOff:
	}
}

// split splits a text into lines, at each newline and after each style with the
// word nl. The style at the end of a line goes on in the next one.
func split(text string, base *grid.Cell) []textLine {
	p := newPen(base)
	var lines []textLine
	current := textLine{pen: p}
	start, i := 0, 0
	// outside is the last kind of list that was not a marker. A marker is a
	// single line, so the next line goes back to that kind.
	outside := style.ListOff

	add := func(text string) {
		current.text = text
		lines = append(lines, current)
	}
	end := func(at int) {
		line := text[start:at]
		if p.style.Range != style.RangeNone {
			// The style of the next line starts the range again.
			line += "#[norange]"
		}
		add(line)
		if p.style.List == style.ListLeftMarker || p.style.List == style.ListRightMarker {
			p.style.List = outside
		}
		current = textLine{pen: p}
	}

	for i < len(text) {
		rest := text[i:]
		if rest[0] == '#' && len(rest) > 1 && rest[1] != '[' {
			current.classify(p.style.List)
			after := strings.TrimLeft(rest, "#")
			n := len(rest) - len(after)
			switch {
			case !strings.HasPrefix(after, "["):
				i += n
			case n%2 == 0:
				i += n + 1
			default:
				i += n - 1
			}
			continue
		}
		if !strings.HasPrefix(rest, "#[") || p.style.Ignore {
			if rest[0] == '\n' {
				end(i)
				start = i + 1
			} else {
				current.classify(p.style.List)
			}
			i++
			continue
		}

		size := format.Skip(rest[2:], "]")
		if size < 0 {
			break
		}
		i += 2 + size + 1
		if !p.parse(rest[2 : 2+size]) {
			continue
		}
		if p.style.List != style.ListLeftMarker && p.style.List != style.ListRightMarker {
			outside = p.style.List
		}
		if p.style.NewLine {
			p.style.NewLine = false
			end(i)
			start = i
		}
	}
	// C ends the last line at a style that has no end.
	if i != start || len(lines) == 0 {
		add(text[start:i])
	}
	return lines
}

// DrawLines draws a text on more than one line, in the style base. A newline and
// the style nl end a line. When there are more lines than rows, the lines of
// the list scroll so that the one with the focus stays visible, and the lines
// of the markers show that the list goes on. It returns the number of rows that
// it used and the ranges, each with its row.
func DrawLines(w *screen.Writer, base *grid.Cell, area Area, text string, flags Flags) (int, style.Ranges) {
	if area.Height <= 0 {
		return 0, nil
	}
	text, _, _ = strings.Cut(text, "\x00")
	lines := split(text, base)

	// Find the list and the markers.
	first, last := -1, -1
	var up, down *textLine
	for i := range lines {
		switch l := &lines[i]; {
		case l.marker == upMarker:
			if up == nil {
				up = l
			}
		case l.marker == downMarker:
			if down == nil {
				down = l
			}
		case l.inList:
			if first == -1 {
				first = i
			}
			last = i
		}
	}
	var top, middle, bottom []*textLine
	for i := range lines {
		switch l := &lines[i]; {
		case l.marker != noMarker:
		case first == -1 || i < first:
			top = append(top, l)
		case i <= last:
			middle = append(middle, l)
		default:
			bottom = append(bottom, l)
		}
	}

	// The list loses its rows first, then the lines below it, and then the ones
	// above it.
	top = top[:min(len(top), area.Height)]
	bottom = bottom[:min(len(bottom), area.Height-len(top))]
	rows := min(len(middle), area.Height-len(top)-len(bottom))

	focus := 0
	for i, l := range middle {
		if l.focus {
			focus = i
			break
		}
	}
	start := 0
	if rows > 0 {
		start = min(max(focus-rows/2, 0), len(middle)-rows)
	}

	visible := append([]*textLine{}, top...)
	for i := range rows {
		l := middle[start+i]
		if start+i != focus {
			if i == 0 && start > 0 && up != nil {
				l = up
			} else if i == rows-1 && start+rows < len(middle) && down != nil {
				l = down
			}
		}
		visible = append(visible, l)
	}
	visible = append(visible, bottom...)

	var ranges style.Ranges
	y := w.Screen().Y
	for i, l := range visible {
		w.MoveCursor(area.X, y+i, false)
		p := l.pen
		for _, r := range p.draw(w, area.Width, l.text, flags|noList) {
			r.Row = y + i
			ranges = append(ranges, r)
		}
	}
	return len(visible), ranges
}
