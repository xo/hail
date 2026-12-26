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

// This file translates the parts of format-draw.c of tmux that draw one line
// (D107).

// Package formatdraw draws a text with styles, which a format gives, on a
// screen.
//
// A style such as #[align=right] says where the text after it goes: to the
// left, the centre, the right, or the absolute centre of the line. One part of
// the text can be a list, which scrolls when it is too long, so that the item
// with the style #[list=focus] stays visible. A style such as #[range=window|1]
// marks a range that the mouse can click.
package formatdraw

import (
	"strings"

	"github.com/xo/hail/guests/tmux/internal/char"
	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/format"
	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/screen"
	"github.com/xo/hail/guests/tmux/internal/style"
)

// Flags change how a text is drawn.
type Flags uint8

// The flags.
const (
	// DefaultColours keeps the colours of the base style for all of the text.
	DefaultColours Flags = 1 << iota
	// noList ignores the styles of a list.
	noList
)

// Draw draws a text at the cursor in a number of columns, in the style base. It
// returns the ranges of the line, counted from the cursor, and puts the cursor
// back. A text with a style that has no end draws nothing.
func Draw(w *screen.Writer, base *grid.Cell, width int, text string, flags Flags) style.Ranges {
	text, _, _ = strings.Cut(text, "\x00")
	p := newPen(base)
	return p.draw(w, width, text, flags)
}

// pen is the style at a place in a text.
type pen struct {
	style style.Style
	// current is what the word default means, and base what it means after
	// pop-default.
	current, base grid.Cell
	// fill is the last colour that a style gave for the empty part of the line,
	// or colour.None.
	fill colour.Colour
}

func newPen(base *grid.Cell) pen {
	return pen{style: style.New(base), current: *base, base: *base, fill: colour.None}
}

// parse applies a style. It reports false for one that is not valid, which
// changes nothing.
func (p *pen) parse(text string) bool {
	before := p.style.Cell
	if !p.style.Parse(&p.current, text) {
		return false
	}
	if p.style.Fill != colour.Default {
		p.fill = p.style.Fill
	}
	switch p.style.Default {
	case style.DefaultPush:
		p.current = before
	case style.DefaultPop:
		p.current = p.base
	case style.DefaultSet:
		p.base, p.current = before, before
	default:
	}
	p.style.Default = style.DefaultBase
	return true
}

// restrict applies the flags to the style.
func (p *pen) restrict(flags Flags) {
	if flags&DefaultColours != 0 {
		p.style.Cell.BG, p.style.Cell.FG = p.base.BG, p.base.FG
	}
	if flags&noList != 0 {
		p.style.List = style.ListOff
	}
}

// part is a part of the line that is drawn on a screen of its own first.
type part uint8

const (
	left part = iota
	centre
	right
	absoluteCentre
	list
	leftMarker
	rightMarker
	// after is the text behind the list with the same alignment.
	after

	partCount
	noPart = partCount
)

// span is a range of a part, or of the line when it is placed.
type span struct {
	part part
	style.Range
}

func (s *span) matches(st *style.Style) bool {
	if s.Type != st.Range {
		return false
	}
	switch s.Type {
	case style.RangePane, style.RangeWindow, style.RangeSession:
		return s.Argument == st.RangeArgument
	case style.RangeUser:
		return s.String == st.RangeString
	default:
		return true
	}
}

// line is a line while it is drawn.
type line struct {
	shared *screen.Shared
	out    *screen.Writer
	// x and y are the place of the line on the screen, and width its columns.
	x, y, width int

	// parts holds the writer of each part that is not empty.
	parts [partCount]*screen.Writer
	// size is the number of columns that a part can have.
	size       int
	background colour.Colour

	spans []span

	// focusStart and focusEnd are the columns of the focus in the list, or -1.
	focusStart, focusEnd int
}

func (p *pen) draw(w *screen.Writer, width int, text string, flags Flags) style.Ranges {
	s := w.Screen()
	l := line{
		shared: s.Shared(), out: w, x: s.X, y: s.Y, width: width,
		size: max(len(text), 1), background: p.current.BG,
		focusStart: -1, focusEnd: -1,
	}
	defer l.close()

	align, ok := l.write(p, text, flags)
	for _, w := range l.parts {
		if w != nil {
			w.Stop()
		}
	}
	if ok {
		if p.fill != colour.None {
			c := grid.DefaultCell()
			c.BG = p.fill
			for range width {
				w.PutByte(&c, ' ')
			}
		}
		l.place(align)
	}
	w.MoveCursor(l.x, l.y, false)

	ranges := make(style.Ranges, 0, len(l.spans))
	for i := range l.spans {
		r := l.spans[i].Range
		// C has no negative column here. Such a range starts so far to the right
		// that no click reaches it.
		r.Start, r.End = int(uint32(r.Start)), int(uint32(r.End))
		ranges = append(ranges, r)
	}
	return ranges
}

func (l *line) close() {
	for _, w := range l.parts {
		if w != nil {
			w.Screen().Free()
		}
	}
}

// cursor returns the number of columns of a part.
func (l *line) cursor(p part) int {
	if l.parts[p] == nil {
		return 0
	}
	return l.parts[p].Screen().X
}

func (l *line) writer(p part) *screen.Writer {
	if l.parts[p] == nil {
		w := screen.NewWriter(l.shared.New(l.size, 1, 0))
		w.ClearEndOfLine(l.background)
		l.parts[p] = w
	}
	return l.parts[p]
}

// write writes the text to the parts. It returns the alignment of the list, and
// false when a style has no end.
func (l *line) write(p *pen, text string, flags Flags) (style.Align, bool) {
	chars := l.shared.Pool.Chars
	places := [...]part{
		style.AlignDefault: left, style.AlignLeft: left, style.AlignCentre: centre, style.AlignRight: right,
		style.AlignAbsoluteCentre: absoluteCentre,
	}
	const (
		beforeList = iota
		inList
		afterList
	)
	state := beforeList
	listAlign := style.AlignDefault

	st := &p.style
	p.restrict(flags)
	current := places[st.Align]
	l.link(st)
	var open *span
	start := func() {
		if st.Range != style.RangeNone {
			open = &span{part: current, Range: style.Range{
				Type: st.Range, Argument: st.RangeArgument, String: st.RangeString, Start: l.cursor(current),
			}}
		}
	}
	start()

	put := func(d char.Data) {
		st.Cell.Data = d
		l.writer(current).Cell(&st.Cell)
	}
	hashes := func(n int) {
		for range n {
			put(char.OneByte('#'))
		}
	}

	for text != "" {
		if text[0] == '#' && len(text) > 1 && text[1] != '[' {
			rest := strings.TrimLeft(text, "#")
			n := len(text) - len(rest)
			switch {
			case !strings.HasPrefix(rest, "["):
				// Two of them stand for one.
				hashes((n + 1) / 2)
				text = rest
			case n%2 == 0:
				text = rest[1:]
				if !st.Ignore {
					hashes(n / 2)
					put(char.OneByte('['))
				}
			default:
				text = text[n-1:]
				if !st.Ignore {
					hashes(n / 2)
				}
			}
			continue
		}

		if !strings.HasPrefix(text, "#[") || st.Ignore {
			d, n := chars.Read(text)
			switch {
			case n > 0:
				text = chars.JoinCluster(&d, text[n:])
				put(d)
			case text[0] >= ' ' && text[0] <= '~':
				put(char.OneByte(text[0]))
				text = text[1:]
			default:
				text = text[1:]
			}
			continue
		}

		end := format.Skip(text[2:], "]")
		if end < 0 {
			l.spans = nil
			return listAlign, false
		}
		ok := p.parse(text[2 : 2+end])
		text = text[2+end+1:]
		if !ok {
			continue
		}
		p.restrict(flags)
		l.link(st)

		switch st.List {
		case style.ListOn:
			if state != inList {
				open = nil
				state = inList
				listAlign = st.Align
			}
			l.endFocus()
			current = list
		case style.ListFocus:
			if state == inList && l.focusStart == -1 {
				l.focusStart = l.cursor(list)
			}
		case style.ListOff:
			if state == inList {
				open = nil
				l.endFocus()
				places[listAlign] = after
				if listAlign == style.AlignLeft {
					places[style.AlignDefault] = after
				}
				state = afterList
			}
			current = places[st.Align]
		case style.ListLeftMarker, style.ListRightMarker:
			marker := leftMarker
			if st.List == style.ListRightMarker {
				marker = rightMarker
			}
			if state != inList || l.cursor(marker) != 0 {
				break
			}
			open = nil
			if l.focusStart != -1 && l.focusEnd == -1 {
				l.focusStart = -1
			}
			current = marker
		}

		// A range ends where the style of the range changes. C takes the column
		// of the part that comes now, also when the range is in another one.
		if open != nil && !open.matches(st) {
			if open.End = l.cursor(current); open.End != open.Start {
				l.spans = append(l.spans, *open)
			}
			open = nil
		}
		if open == nil {
			start()
		}
	}
	return listAlign, true
}

// link gives the cell of a style the number of its hyperlink. The address is
// the ID too, so that the same link gets the same number each time.
func (l *line) link(st *style.Style) {
	st.Cell.Link = 0
	if links := l.out.Screen().Links; st.Link != "" && links != nil {
		st.Cell.Link = links.Put(st.Link, st.Link)
	}
}

func (l *line) endFocus() {
	if l.focusStart != -1 && l.focusEnd == -1 {
		l.focusEnd = l.cursor(list)
	}
}

// moveSpans moves the ranges of a part to their place in the line, for the width
// columns from start that show at offset. A range outside these goes away.
func (l *line) moveSpans(p part, offset, start, width int) {
	kept := l.spans[:0]
	for _, s := range l.spans {
		if s.part == p {
			if s.End <= start || s.Start >= start+width {
				continue
			}
			s.Start = max(s.Start, start) - start + offset
			s.End = min(s.End, start+width) - start + offset
			if s.Start == s.End {
				continue
			}
		}
		kept = append(kept, s)
	}
	l.spans = kept
}

// copy draws width columns of a part, from start on, at an offset in the line.
func (l *line) copy(p part, offset, start, width int) {
	// A part that does not fit can be at the column -1, which leaves the cursor
	// where it is. So it matters where an empty part is.
	l.out.MoveCursor(l.x+offset, l.y, false)
	if l.parts[p] != nil {
		l.out.Copy(l.parts[p].Screen(), start, 0, width, 1)
	}
}

// put draws a part and moves its ranges.
func (l *line) put(p part, offset, start, width int) {
	l.copy(p, offset, start, width)
	l.moveSpans(p, offset, start, width)
}

// putList draws the list in width columns. When it is longer, the focus stays
// in the middle, and the markers show that the list goes on.
func (l *line) putList(offset, width int) {
	size := l.cursor(list)
	if width >= size {
		l.put(list, offset, 0, width)
		return
	}
	middle := l.focusStart + (l.focusEnd-l.focusStart)/2
	start := max(middle-width/2, 0)
	if start+width > size {
		start = size - width
	}

	if marker := l.cursor(leftMarker); start != 0 && width > marker {
		l.copy(leftMarker, offset, 0, marker)
		offset += marker
		start += marker
		width -= marker
	}
	if marker := l.cursor(rightMarker); start+width < size && width > marker {
		l.copy(rightMarker, offset+width-marker, 0, marker)
		width -= marker
	}
	l.put(list, offset, start, width)
}

// widths holds the columns that each part gets.
type widths [partCount]int

// shorten takes columns from the parts until they fit. The first of them loses
// all of its columns before the next one loses any.
func (w *widths) shorten(available int, order ...part) {
	excess := -available
	for _, p := range order {
		excess += w[p]
	}
	for _, p := range order {
		n := min(max(excess, 0), w[p])
		w[p] -= n
		excess -= n
	}
}

func (l *line) widths() widths {
	var w widths
	for p := range partCount {
		w[p] = l.cursor(p)
	}
	return w
}

// place draws the parts on the line. align is the alignment of the list, which
// says how much each part gets and where the text after the list goes.
func (l *line) place(align style.Align) {
	w := l.widths()
	switch align {
	case style.AlignDefault:
		if w[list] == 0 && w[after] == 0 {
			l.placeParts()
			return
		}
		l.placeLeft(w)
	case style.AlignLeft:
		l.placeLeft(w)
	case style.AlignCentre:
		l.placeCentre(w)
	case style.AlignRight:
		l.placeRight(w)
	case style.AlignAbsoluteCentre:
		l.placeAbsoluteCentre(w)
	}
}

// placeParts draws a line without a list. The left and the right stay before
// the centre does.
func (l *line) placeParts() {
	w := l.widths()
	w.shorten(l.width, centre, right, left)
	l.put(left, 0, 0, w[left])
	l.put(right, l.width-w[right], l.cursor(right)-w[right], w[right])
	l.putCentre(w, w[left], l.width-w[right])
	l.putAbsoluteCentre(w)
}

// putCentre draws the centre halfway between two columns.
func (l *line) putCentre(w widths, from, to int) {
	l.put(centre, from+(to-from)/2-w[centre]/2, l.cursor(centre)/2-w[centre]/2, w[centre])
}

// putAbsoluteCentre draws the absolute centre over the other parts.
func (l *line) putAbsoluteCentre(w widths) {
	n := min(w[absoluteCentre], l.width)
	l.put(absoluteCentre, (l.width-n)/2, 0, n)
}

// withoutList draws the line when there is no place for the list. The text after
// the list then goes to the end of the part p.
func (l *line) withoutList(w widths, p part) {
	l.moveSpans(list, 0, 0, 0)
	l.moveSpans(p, 0, 0, w[p])
	l.moveSpans(after, w[p], 0, w[after])
	for i := range l.spans {
		if l.spans[i].part == after {
			l.spans[i].part = p
		}
	}
	if l.parts[p] != nil || w[after] > 0 {
		to := l.writer(p)
		to.MoveCursor(w[p], 0, false)
		if l.parts[after] != nil {
			to.Copy(l.parts[after].Screen(), 0, 0, w[after], 1)
		}
		to.MoveCursor(w[p]+w[after], 0, false)
		to.Stop()
	}
	l.placeParts()
}

// focus sets the focus when the text gave none.
func (l *line) focus(column int) {
	if l.focusStart == -1 || l.focusEnd == -1 {
		l.focusStart, l.focusEnd = column, column
	}
}

func (l *line) placeLeft(w widths) {
	w.shorten(l.width, centre, list, right, after, left)
	if w[list] == 0 {
		l.withoutList(w, left)
		return
	}
	l.put(left, 0, 0, w[left])
	l.put(right, l.width-w[right], l.cursor(right)-w[right], w[right])
	l.put(after, w[left]+w[list], 0, w[after])
	l.putCentre(w, w[left]+w[list]+w[after], l.width-w[right])
	l.focus(0)
	l.putList(w[left], w[list])
	l.putAbsoluteCentre(w)
}

func (l *line) placeCentre(w widths) {
	w.shorten(l.width, list, after, centre, right, left)
	if w[list] == 0 {
		l.withoutList(w, centre)
		return
	}
	l.put(left, 0, 0, w[left])
	l.put(right, l.width-w[right], l.cursor(right)-w[right], w[right])
	// The list is in the middle, and the other two parts are at its sides. C
	// does not make sure that the centre fits there.
	start := w[left] + (l.width-w[right]-w[left])/2 - w[list]/2
	l.put(centre, start-w[centre], 0, w[centre])
	l.put(after, start+w[list], 0, w[after])
	l.focus(l.cursor(list) / 2)
	l.putList(start, w[list])
	l.putAbsoluteCentre(w)
}

func (l *line) placeRight(w widths) {
	w.shorten(l.width, centre, list, right, after, left)
	if w[list] == 0 {
		l.withoutList(w, right)
		return
	}
	l.put(left, 0, 0, w[left])
	l.put(after, l.width-w[after], l.cursor(after)-w[after], w[after])
	start := l.width - w[right] - w[list] - w[after]
	l.put(right, start, 0, w[right])
	l.putCentre(w, w[left], start)
	l.focus(0)
	l.putList(l.width-w[list]-w[after], w[list])
	l.putAbsoluteCentre(w)
}

// placeAbsoluteCentre draws the list over the other parts, between the absolute
// centre and the text after the list.
func (l *line) placeAbsoluteCentre(w widths) {
	w.shorten(l.width, centre, right, left)
	w.shorten(l.width, list, after, absoluteCentre)
	l.put(left, 0, 0, w[left])
	l.put(right, l.width-w[right], l.cursor(right)-w[right], w[right])
	l.put(centre, w[left]+(l.width-w[right]-w[left])/2-w[centre], 0, w[centre])
	l.focus(l.cursor(list) / 2)

	// C leaves the text after the list out of the sum here.
	offset := (l.width - w[list] - w[absoluteCentre]) / 2
	l.put(absoluteCentre, offset, 0, w[absoluteCentre])
	offset += w[absoluteCentre]
	l.putList(offset, w[list])
	offset += w[list]
	l.put(after, offset, 0, w[after])
}
