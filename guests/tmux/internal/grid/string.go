/*
 * Copyright (c) 2008 Nicholas Marriott <nicholas.marriott@gmail.com>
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

// This file translates the part of grid.c of tmux that writes cells as a text
// (D107).

package grid

import (
	"slices"
	"strconv"

	"github.com/xo/hail/guests/tmux/internal/colour"
)

// sgrCodes holds the code of SGR for each attribute. tmux writes a code of two
// digits with a colon between them, such as 4:2 and 5:3.
var sgrCodes = []struct {
	attr Attr
	code int
}{
	{AttrBright, 1},
	{AttrDim, 2},
	{AttrItalics, 3},
	{AttrUnderscore, 4},
	{AttrBlink, 5},
	{AttrReverse, 7},
	{AttrHidden, 8},
	{AttrStrikethrough, 9},
	{AttrUnderscore2, 42},
	{AttrUnderscore3, 43},
	{AttrUnderscore4, 44},
	{AttrUnderscore5, 45},
	{AttrOverline, 53},
}

// colourCodes adds the codes of SGR for c to dst. base is 30 for the text and 40
// for the background.
func colourCodes(dst []int, c colour.Colour, base int) []int {
	switch {
	case c&colour.FlagTheme != 0:
		n := colour.ThemeTerminal(int(c & 0xff))
		if n == colour.Default {
			return append(dst, base+9)
		}
		return append(dst, base+int(n))
	case c&(colour.Flag256|colour.FlagRGB) != 0:
		return longCodes(append(dst, base+8), c)
	case c >= 0 && c <= 7:
		return append(dst, base+int(c))
	case c == colour.Default:
		return append(dst, base+9)
	case c >= 90 && c <= 97:
		return append(dst, base-30+int(c))
	}
	return dst
}

// longCodes adds the codes for one of the 256 colours or an RGB value.
func longCodes(dst []int, c colour.Colour) []int {
	if c&colour.Flag256 != 0 {
		return append(dst, 5, int(c&0xff))
	}
	r, g, b := c.Split()
	return append(dst, 2, int(r), int(g), int(b))
}

func underscoreCodes(dst []int, c colour.Colour) []int {
	switch {
	case c&colour.FlagTheme != 0:
		n := colour.ThemeTerminal(int(c & 0xff))
		if n == colour.Default {
			return append(dst, 59)
		}
		return append(dst, 58, 5, int(n))
	case c&(colour.Flag256|colour.FlagRGB) != 0:
		return longCodes(append(dst, 58), c)
	}
	return dst
}

// writer writes cells as a text.
type writer struct {
	buf     []byte
	links   *Links
	escape  bool
	hasLink bool
}

// control writes the control character c, and rest after it.
func (w *writer) control(c byte, rest string) {
	if w.escape {
		w.buf = append(w.buf, '\\', '0', '0'+c>>3, '0'+c&7)
	} else {
		w.buf = append(w.buf, c)
	}
	w.buf = append(w.buf, rest...)
}

// colour writes the codes of a colour that changed.
func (w *writer) colour(now, last []int, reset bool) {
	if len(now) == 0 || !reset && slices.Equal(now, last) || reset && (now[0] == 49 || now[0] == 39) {
		return
	}
	w.control('\x1b', "[")
	for i, n := range now {
		if i > 0 {
			w.buf = append(w.buf, ';')
		}
		w.buf = strconv.AppendInt(w.buf, int64(n), 10)
	}
	w.buf = append(w.buf, 'm')
}

func (w *writer) link(id, uri string) {
	w.control('\x1b', "]8;")
	if id != "" {
		w.buf = append(w.buf, "id="+id...)
	}
	w.buf = append(w.buf, ";"+uri...)
	w.control('\x1b', `\`)
	if w.escape {
		// The \ of the terminator is escaped too.
		w.buf = append(w.buf, '\\')
	}
}

// style writes what changes the style from last to c.
func (w *writer) style(last, c *Cell) {
	old := last.Attr
	reset := last.US != colour.Default && c.US == colour.Default
	for _, s := range sgrCodes {
		reset = reset || old&^c.Attr&s.attr != 0
	}
	first := true
	code := func(n int) {
		if first {
			w.control('\x1b', "[")
			first = false
		} else {
			w.buf = append(w.buf, ';')
		}
		if n >= 10 {
			w.buf = append(w.buf, '0'+byte(n/10), ':')
		}
		w.buf = append(w.buf, '0'+byte(n%10))
	}
	if reset {
		code(0)
		old &= AttrCharset
	}
	for _, s := range sgrCodes {
		if c.Attr&^old&s.attr != 0 {
			code(s.code)
		}
	}
	if !first {
		w.buf = append(w.buf, 'm')
	}

	var a, b [5]int
	w.colour(colourCodes(a[:0], c.FG, 30), colourCodes(b[:0], last.FG, 30), reset)
	w.colour(colourCodes(a[:0], c.BG, 40), colourCodes(b[:0], last.BG, 40), reset)
	w.colour(underscoreCodes(a[:0], c.US), underscoreCodes(b[:0], last.US), reset)

	switch {
	case c.Attr&^old&AttrCharset != 0:
		w.control('\x0e', "")
	case old&^c.Attr&AttrCharset != 0:
		w.control('\x0f', "")
	}

	if w.links == nil || last.Link == c.Link {
		return
	}
	if link, ok := w.links.Get(c.Link); ok {
		w.link(link.ID, link.URI)
		w.hasLink = true
	} else if w.hasLink {
		w.link("", "")
		w.hasLink = false
	}
}

// StringCells returns the text of n cells from x in the line y. With
// StringWithSequences and a last cell, it writes the changes of the style too,
// from the one of last, and leaves the style of the last cell there. links
// holds the hyperlinks of the cells, or is nil.
func (g *Grid) StringCells(x, y, n int, last *Cell, flags StringFlags, links *Links) string {
	if !g.has(y) {
		return ""
	}
	l := &g.lines[y]
	end := l.Used()
	if flags&StringEmptyCells != 0 {
		end = l.Size()
	}
	styled := last != nil && flags&StringWithSequences != 0
	w := &writer{buf: make([]byte, 0, 128), links: links, escape: flags&StringEscapeSequences != 0}

	for i := x; i < min(x+n, end); i++ {
		c := l.cell(g.pool.Chars, i)
		if c.Flags&FlagPadding != 0 {
			continue
		}
		if styled {
			w.style(last, &c)
			*last = c
		}
		switch {
		case c.Flags&FlagTab != 0:
			w.buf = append(w.buf, '\t')
		case w.escape && c.Data.Is(`\`):
			w.buf = append(w.buf, `\\`...)
		default:
			w.buf = append(w.buf, c.Data.Bytes[:c.Data.Size]...)
		}
	}

	if flags&(StringEmptyCells|StringTrimSpaces) == StringEmptyCells && end < x+n {
		if styled {
			c := DefaultCell()
			w.style(last, &c)
			*last = c
		}
		for range x + n - max(end, x) {
			w.buf = append(w.buf, ' ')
		}
	}
	if w.hasLink {
		w.link("", "")
		last.Link = 0
	}
	if flags&StringTrimSpaces != 0 {
		for len(w.buf) > 0 && w.buf[len(w.buf)-1] == ' ' {
			w.buf = w.buf[:len(w.buf)-1]
		}
	}
	return string(w.buf)
}
