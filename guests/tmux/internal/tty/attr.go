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

// This file translates the attributes and the colours of tty.c of tmux (D107).

package tty

import (
	"strconv"

	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/feature"
	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/screen"
)

// Style is what changes the look of a cell besides the cell (struct
// tty_style_ctx). Links holds the hyperlinks, or is nil.
type Style struct {
	screen.Style
	Links *grid.Links
}

// DefaultStyle returns a style that changes nothing.
func DefaultStyle() Style {
	return Style{Style: screen.Style{FG: colour.Default, BG: colour.Default}}
}

// palette returns the colour that a pane puts in the place of c, or c.
func (s *Style) palette(c colour.Colour) colour.Colour {
	return orColour(s.Palette.Get(c), c)
}

// orColour returns c, or d when there is no c.
func orColour(c, d colour.Colour) colour.Colour {
	if c == colour.None {
		return d
	}
	return c
}

// themeColour returns the colour that stands for one of the theme.
func (t *TTY) themeColour(c colour.Colour) colour.Colour {
	if c&colour.FlagTheme == 0 {
		return c
	}
	n := c & 0xff
	if n >= colour.ThemeCount {
		return colour.Default
	}
	if m := t.ThemeColours[n]; m&colour.FlagTheme == 0 {
		return m
	}
	return colour.Default
}

// foreground returns the colour of the text after the palette. Most terminals
// show bold text in a bright colour, so the palette gives that one.
func (t *TTY) foreground(c *grid.Cell, style *Style) colour.Colour {
	n := c.FG
	if n < 8 && c.Attr&grid.AttrBright != 0 && !t.term.Has(CapNOBR) {
		n += 90
	}
	return orColour(style.Palette.Get(n), c.FG)
}

// dimmable returns a fixed colour for a default one, because only such a colour
// can lose light.
func (t *TTY) dimmable(c colour.Colour, known colour.Colour, dark, light colour.Colour) colour.Colour {
	switch {
	case !c.IsDefault():
		return c
	case known != colour.None:
		return known
	case t.Theme == colour.ThemeDark:
		return dark
	case t.Theme == colour.ThemeLight:
		return light
	}
	return c
}

// Attributes sets the style of the cell c. A nil style changes nothing.
func (t *TTY) Attributes(c *grid.Cell, style *Style) {
	if style == nil {
		s := DefaultStyle()
		style = &s
	}
	want := *c
	if c.Flags&grid.FlagNoPalette == 0 {
		if want.FG == colour.Default {
			want.FG = style.FG
		}
		if want.BG == colour.Default {
			want.BG = style.BG
		}
		want.FG = t.foreground(&want, style)
		want.BG = style.palette(want.BG)
		want.US = style.palette(want.US)
	}
	want.FG, want.BG, want.US = t.themeColour(want.FG), t.themeColour(want.BG), t.themeColour(want.US)
	if style.Dim != 0 {
		want.FG = t.dimmable(want.FG, t.FG, 7, 0)
		want.BG = t.dimmable(want.BG, t.BG, 0, 7)
		want.FG = orColour(want.FG.Dim(style.Dim), want.FG)
		want.BG = orColour(want.BG.Dim(style.Dim), want.BG)
	}
	if l := &t.last; want.Attr == l.Attr && want.FG == l.FG && want.BG == l.BG && want.US == l.US && want.Link == l.Link {
		return
	}

	// A terminal without colours for the background shows one in reverse.
	if !t.term.Has(CapSETAB) {
		switch {
		case want.Attr&grid.AttrReverse == 0:
			if want.BG != 0 && !want.BG.IsDefault() {
				want.Attr |= grid.AttrReverse
			}
		case want.FG != 7 && !want.FG.IsDefault():
			want.Attr &^= grid.AttrReverse
		}
	}
	t.fitColours(&want, style)

	// SGR 0 turns off what has no sequence of its own, and is shorter than two
	// others.
	has := &t.cell
	removed := has.Attr &^ want.Attr
	if removed&^t.term.separateReset != 0 || has.US != want.US && want.US == 0 ||
		removed&(grid.AttrBright|grid.AttrDim) != 0 && !has.FG.IsDefault() && want.FG.IsDefault() &&
			want.BG.IsDefault() && want.US.IsDefault() && want.Attr == 0 && has.Link == 0 {
		t.Reset()
	}
	t.setColours(&want)
	if removed &= has.Attr; removed != 0 {
		t.attributesOff(removed)
	}
	added := want.Attr &^ has.Attr
	has.Attr = want.Attr
	t.attributesOn(added)
	t.setLink(c.Link, style.Links)
	t.last = want
}

// attributesOff turns off attributes with SGR.
func (t *TTY) attributesOff(removed grid.Attr) {
	s := []byte("\x1b[")
	for _, e := range []struct {
		attr grid.Attr
		sgr  string
	}{
		{grid.AttrBright | grid.AttrDim, "22;"},
		{grid.AttrAllUnderscore, "24;"},
		{grid.AttrItalics, "23;"},
		{grid.AttrBlink, "25;"},
		{grid.AttrReverse, "27;"},
		{grid.AttrHidden, "28;"},
		{grid.AttrStrikethrough, "29;"},
	} {
		if removed&e.attr != 0 {
			s = append(s, e.sgr...)
			removed |= e.attr
		}
	}
	s[len(s)-1] = 'm'
	t.add(s)
	t.cell.Attr &^= removed
}

func (t *TTY) attributesOn(added grid.Attr) {
	reverse := CapREV
	if !t.term.Has(CapREV) {
		reverse = CapSMSO
	}
	put := func(a grid.Attr, c Cap) {
		if added&a != 0 {
			t.put(c)
		}
	}
	put(grid.AttrBright, CapBOLD)
	put(grid.AttrDim, CapDIM)
	put(grid.AttrItalics, t.term.italics)
	switch {
	case added&grid.AttrUnderscore != 0:
		t.put(CapSMUL)
	case added&grid.AttrUnderscore2 != 0:
		t.put1(CapSMULX, 2)
	case added&grid.AttrUnderscore3 != 0:
		t.put1(CapSMULX, 3)
	case added&grid.AttrUnderscore4 != 0:
		t.put1(CapSMULX, 4)
	case added&grid.AttrUnderscore5 != 0:
		t.put1(CapSMULX, 5)
	}
	put(grid.AttrBlink, CapBLINK)
	put(grid.AttrReverse, reverse)
	put(grid.AttrHidden, CapINVIS)
	put(grid.AttrStrikethrough, CapSMXX)
	put(grid.AttrOverline, CapSMOL)
	if t.needsACS() && t.term.Has(CapACSC) {
		put(grid.AttrCharset, CapSMACS)
	}
}

func (t *TTY) setLink(n uint32, links *grid.Links) {
	if n == t.cell.Link {
		return
	}
	t.cell.Link = n
	// C tmux also does nothing for text without a link that has no table, such
	// as a border. The border is then a part of the link before it.
	if links == nil && n != 0 {
		return
	}
	var l grid.Link
	if n != 0 {
		l, _ = links.Get(n)
	}
	t.putStrings(CapHLS, l.ExternalID, l.URI)
}

// fitColours changes the colours of c to those that the terminal has, and
// removes the attributes that it cannot show with a colour (ncv).
func (t *TTY) fitColours(c *grid.Cell, style *Style) {
	if c.Flags&grid.FlagNoPalette == 0 {
		c.FG = t.foreground(c, style)
	}
	c.FG = t.themeColour(c.FG)
	colours := t.term.Number(CapCOLORS)
	if t.term.flags&feature.Colours256 != 0 {
		colours = 256
	}
	reduced := false
	c.FG, reduced = t.fitColour(c.FG, colours)
	switch {
	case reduced && colours < 16 && c.FG == 0 && c.BG == 0:
		// Nobody can read black on black.
		c.FG = 7
	case reduced && colours < 16 && c.FG == 7 && c.BG == 7:
		c.FG = 0
	case !reduced && isBright(c.FG) && colours < 16:
		c.FG -= 90
		c.Attr |= grid.AttrBright
	}

	if c.Flags&grid.FlagNoPalette == 0 {
		c.BG = style.palette(c.BG)
	}
	c.BG, reduced = t.fitColour(t.themeColour(c.BG), colours)
	if !reduced && isBright(c.BG) && colours < 16 {
		c.BG -= 90
	}

	if c.Flags&grid.FlagNoPalette == 0 {
		c.US = style.palette(c.US)
	}
	if c.US = t.themeColour(c.US); !t.term.Has(CapSETULC1) {
		if c.US = c.US.ForceRGB(); c.US == colour.None {
			c.US = colour.Default
		}
	}

	if c.FG.IsDefault() && c.BG.IsDefault() {
		return
	}
	n := t.term.Number(CapNCV)
	for _, e := range []struct {
		bit  int
		attr grid.Attr
	}{
		{2, grid.AttrAllUnderscore},
		{4, grid.AttrReverse},
		{8, grid.AttrBlink},
		{16, grid.AttrDim},
		{32, grid.AttrBright},
		{64, grid.AttrHidden},
		{256, grid.AttrCharset},
		{32768, grid.AttrItalics},
	} {
		if n&e.bit != 0 {
			c.Attr &^= e.attr
		}
	}
}

func isBright(c colour.Colour) bool { return c >= 90 && c <= 97 }

// fitColour returns the nearest colour that the terminal has. reduced says that
// c was a bright one of the 256 colours in a terminal with fewer.
func (t *TTY) fitColour(c colour.Colour, colours int) (_ colour.Colour, reduced bool) {
	if c&colour.FlagRGB != 0 {
		if t.term.flags&feature.ColoursRGB != 0 {
			return c, false
		}
		c = colour.Nearest(c.Split())
	}
	if c&colour.Flag256 == 0 || colours >= 256 {
		return c, false
	}
	if c = c.To16(); c&8 == 0 {
		return c, false
	}
	if c &= 7; colours >= 16 {
		c += 90
	}
	return c, true
}

// setColours sets the colours of c.
func (t *TTY) setColours(c *grid.Cell) {
	has := &t.cell
	if c.FG == has.FG && c.BG == has.BG && c.US == has.US {
		return
	}
	if c.FG.IsDefault() || c.BG.IsDefault() {
		if !t.term.Flag(CapAX) {
			t.Reset()
		} else {
			if c.FG.IsDefault() && !has.FG.IsDefault() {
				t.Puts("\x1b[39m")
				has.FG = c.FG
			}
			if c.BG.IsDefault() && !has.BG.IsDefault() {
				t.Puts("\x1b[49m")
				has.BG = c.BG
			}
		}
	}
	if !c.FG.IsDefault() && c.FG != has.FG {
		// Some terminals do not turn off a bright colour in the right way.
		if isBright(has.FG) && !isBright(c.FG) {
			t.Reset()
		}
		t.putColour(c.FG, CapSETAF, CapSETRGBF, 0)
		has.FG = c.FG
	}
	// This comes after the foreground, which can reset the background.
	if !c.BG.IsDefault() && c.BG != has.BG {
		t.putColour(c.BG, CapSETAB, CapSETRGBB, 10)
		has.BG = c.BG
	}
	if c.US != has.US {
		t.putUnderscoreColour(c.US)
		has.US = c.US
	}
}

// putColour sets the colour of the text or the background. indexed and direct
// are the capabilities for it, and offset goes to a bright colour.
func (t *TTY) putColour(c colour.Colour, indexed, direct Cap, offset int) {
	switch {
	case c&colour.Flag256 != 0:
		// As in C, a terminal without the foreground gets the background.
		if !t.term.Has(indexed) {
			indexed = CapSETAB
		}
		t.put1(indexed, int(c&0xff))
	case c&colour.FlagRGB != 0:
		if !t.term.Has(direct) {
			direct = CapSETRGBB
		}
		if t.term.Has(direct) {
			t.Puts(t.term.rgb(direct, c))
		}
	case !isBright(c):
		t.put1(indexed, int(c))
	case t.term.flags&feature.Colours256 != 0:
		t.Puts("\x1b[" + strconv.Itoa(int(c)+offset) + "m")
	default:
		t.put1(indexed, int(c)-90+8)
	}
}

func (t *TTY) putUnderscoreColour(c colour.Colour) {
	switch {
	case c.IsDefault():
		t.put(CapOL)
	case c&colour.FlagRGB == 0:
		if isBright(c) {
			c -= 82
		}
		t.put1(CapSETULC1, int(c&^colour.Flag256))
	case t.term.Has(CapSETULC):
		t.put1(CapSETULC, int(c&0xffffff))
	case t.term.Has(CapSETAL) && t.term.Has(CapRGB):
		t.put1(CapSETAL, int(c&0xffffff))
	}
}
