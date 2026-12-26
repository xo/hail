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

// This file translates the parameters and the styles of input.c of tmux (D107).

package input

import (
	"bytes"
	"math"

	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/grid"
)

// parameterKind says what a parameter is.
type parameterKind uint8

const (
	parameterMissing parameterKind = iota
	parameterNumber
	// parameterText is a parameter with colons.
	parameterText
)

// parameter is a parameter of a sequence. text is good until the sequence ends.
type parameter struct {
	kind   parameterKind
	number int
	text   []byte
}

// number reads the digits at the start of b. It returns the rest, and false when
// there is no digit or the number is too large.
func number(b []byte) (n int, rest []byte, ok bool) {
	i := 0
	for ; i < len(b) && b[i] >= '0' && b[i] <= '9'; i++ {
		if n >= math.MaxInt32/10 {
			return 0, b, false
		}
		n = n*10 + int(b[i]-'0')
	}
	return n, b[i:], i > 0
}

// split reads the parameters. It reports false when the sequence has no effect.
func (p *Parser) split() bool {
	p.parameters = p.parameters[:0]
	if len(p.parameter) == 0 {
		return true
	}
	for rest, more := p.parameter, true; more; {
		var text []byte
		text, rest, more = bytes.Cut(rest, []byte{';'})
		var v parameter
		n, after, ok := number(text)
		switch {
		case len(text) == 0:
		case ok && len(after) == 0:
			v = parameter{kind: parameterNumber, number: n}
		case bytes.IndexByte(text, ':') >= 0:
			v = parameter{kind: parameterText, text: text}
		default:
			return false
		}
		if len(p.parameters) == maxParameters {
			return false
		}
		p.parameters = append(p.parameters, v)
	}
	return true
}

// get returns the parameter i, which is at least least, or missing when there is
// none. The result is -1 when the parameter has a colon.
func (p *Parser) get(i, least, missing int) int {
	if i >= len(p.parameters) || p.parameters[i].kind == parameterMissing {
		return missing
	}
	if p.parameters[i].kind == parameterText {
		return -1
	}
	return max(p.parameters[i].number, least)
}

// setStyle runs SGR.
func (p *Parser) setStyle() {
	c := &p.cell.Cell
	if len(p.parameters) == 0 {
		// This also ends a hyperlink, and a parameter of 0 does not.
		*c = defaultCell(0)
		return
	}
	for i := 0; i < len(p.parameters); i++ {
		if v := p.parameters[i]; v.kind == parameterText {
			setColonStyle(c, v.text)
			continue
		}
		n := p.get(i, 0, 0)
		if n != 38 && n != 48 && n != 58 {
			setPlainStyle(c, n)
			continue
		}
		i++
		switch p.get(i, 0, -1) {
		case 2:
			if setRGB(c, n, p.get(i+1, 0, -1), p.get(i+2, 0, -1), p.get(i+3, 0, -1)) {
				i += 3
			}
		case 5:
			set256(c, n, p.get(i+1, 0, -1))
			i++
		}
	}
}

// setPlainStyle runs a parameter of SGR that stands alone.
func setPlainStyle(c *grid.Cell, n int) {
	switch n {
	case 0:
		*c = defaultCell(c.Link)
	case 1:
		c.Attr |= grid.AttrBright
	case 2:
		c.Attr |= grid.AttrDim
	case 3:
		c.Attr |= grid.AttrItalics
	case 4:
		setUnderscore(c, grid.AttrUnderscore)
	case 5, 6:
		c.Attr |= grid.AttrBlink
	case 7:
		c.Attr |= grid.AttrReverse
	case 8:
		c.Attr |= grid.AttrHidden
	case 9:
		c.Attr |= grid.AttrStrikethrough
	case 21:
		setUnderscore(c, grid.AttrUnderscore2)
	case 22:
		c.Attr &^= grid.AttrBright | grid.AttrDim
	case 23:
		c.Attr &^= grid.AttrItalics
	case 24:
		setUnderscore(c, 0)
	case 25:
		c.Attr &^= grid.AttrBlink
	case 27:
		c.Attr &^= grid.AttrReverse
	case 28:
		c.Attr &^= grid.AttrHidden
	case 29:
		c.Attr &^= grid.AttrStrikethrough
	case 30, 31, 32, 33, 34, 35, 36, 37:
		c.FG = colour.Colour(n - 30)
	case 39:
		c.FG = colour.Default
	case 40, 41, 42, 43, 44, 45, 46, 47:
		c.BG = colour.Colour(n - 40)
	case 49:
		c.BG = colour.Default
	case 53:
		c.Attr |= grid.AttrOverline
	case 55:
		c.Attr &^= grid.AttrOverline
	case 59:
		c.US = colour.Default
	case 90, 91, 92, 93, 94, 95, 96, 97:
		c.FG = colour.Colour(n)
	case 100, 101, 102, 103, 104, 105, 106, 107:
		c.BG = colour.Colour(n - 10)
	}
}

// setUnderscore puts one kind of underscore in the place of another.
func setUnderscore(c *grid.Cell, a grid.Attr) {
	c.Attr = c.Attr&^grid.AttrAllUnderscore | a
}

// setColonStyle runs a parameter of SGR with colons, in the form of ISO 8613-6.
func setColonStyle(c *grid.Cell, text []byte) {
	// A number that is missing is -1. The last place is never in use.
	list := [8]int{-1, -1, -1, -1, -1, -1, -1, -1}
	n := 0
	for part := range bytes.SplitSeq(text, []byte{':'}) {
		if len(part) > 0 {
			v, rest, ok := number(part)
			if !ok || len(rest) > 0 {
				return
			}
			list[n] = v
		}
		if n++; n == len(list) {
			return
		}
	}

	switch list[0] {
	case 4:
		if n != 2 {
			return
		}
		switch list[1] {
		case 0:
			setUnderscore(c, 0)
		case 1:
			setUnderscore(c, grid.AttrUnderscore)
		case 2:
			setUnderscore(c, grid.AttrUnderscore2)
		case 3:
			setUnderscore(c, grid.AttrUnderscore3)
		case 4:
			setUnderscore(c, grid.AttrUnderscore4)
		case 5:
			setUnderscore(c, grid.AttrUnderscore5)
		}
	case 38, 48, 58:
		if n < 3 {
			return
		}
		switch list[1] {
		case 2:
			// The place after the 2 can hold a colour space.
			i := 3
			if n == 5 {
				i = 2
			}
			if n >= i+3 {
				setRGB(c, list[0], list[i], list[i+1], list[i+2])
			}
		case 5:
			set256(c, list[0], list[2])
		}
	}
}

// colourOf returns the colour of c that the parameter n changes: 38 is the text,
// 48 the background and 58 the underscore.
func colourOf(c *grid.Cell, n int) *colour.Colour {
	switch n {
	case 38:
		return &c.FG
	case 48:
		return &c.BG
	}
	return &c.US
}

// setRGB sets a colour, and reports false when a part of it is wrong.
func setRGB(c *grid.Cell, n, r, g, b int) bool {
	for _, v := range []int{r, g, b} {
		if v < 0 || v > 255 {
			return false
		}
	}
	*colourOf(c, n) = colour.RGB(uint8(r), uint8(g), uint8(b))
	return true
}

// set256 sets one of the 256 colours. A wrong number gives the default colour,
// but the underscore then keeps its own.
func set256(c *grid.Cell, n, v int) {
	switch {
	case v >= 0 && v <= 255:
		*colourOf(c, n) = colour.Colour(v) | colour.Flag256
	case n != 58:
		*colourOf(c, n) = colour.Default
	}
}
