/*
 * Copyright (c) 2011 Nicholas Marriott <nicholas.marriott@gmail.com>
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

// This file translates the parts of format.c of tmux that read the text under
// the mouse (D107).

package format

import (
	"strings"

	"github.com/xo/hail/guests/tmux/internal/grid"
)

// Word returns the word at a cell of a grid. y counts from the start of the
// history. A word goes on over the end of a line that the terminal wrapped.
// separators is the option word-separators. A space and a tab always separate.
func Word(g *grid.Grid, x, y int, separators string) string {
	separates := func(c *grid.Cell) bool {
		return c.Data.Has(separators) || c.Flags&grid.FlagTab != 0 || c.Data.Is(" ")
	}
	wrapped := func(y int) bool { return g.Line(y).Flags&grid.LineWrapped != 0 }

	// Go back to the cell before the word. Without one, the word starts at the
	// place itself.
	before := false
	for {
		c := g.Cell(x, y)
		if c.Flags&grid.FlagPadding == 0 && separates(&c) {
			before = true
			break
		}
		if x == 0 {
			if y == 0 || !wrapped(y-1) {
				break
			}
			y--
			if x = g.LineLength(y); x == 0 {
				break
			}
		}
		x--
	}

	var out strings.Builder
	for {
		if before {
			if end := g.LineLength(y); end == 0 || x == end-1 {
				if y == g.HSize+g.SY-1 || !wrapped(y) {
					break
				}
				y++
				x = 0
			} else {
				x++
			}
		}
		before = true

		c := g.Cell(x, y)
		if c.Flags&grid.FlagPadding != 0 {
			continue
		}
		if separates(&c) {
			break
		}
		out.WriteString(c.Data.String())
	}
	return out.String()
}

// Line returns the text of a line of a grid. y counts from the start of the
// history.
func Line(g *grid.Grid, y int) string {
	var out strings.Builder
	for x := range g.LineLength(y) {
		c := g.Cell(x, y)
		switch {
		case c.Flags&grid.FlagPadding != 0:
		case c.Flags&grid.FlagTab != 0:
			out.WriteByte('\t')
		default:
			out.WriteString(c.Data.String())
		}
	}
	return out.String()
}

// Hyperlink returns the address of the hyperlink at a cell of a grid, or
// nothing. y counts from the start of the history. links can be nil.
func Hyperlink(g *grid.Grid, x, y int, links *grid.Links) string {
	c := g.Cell(x, y)
	for c.Flags&grid.FlagPadding != 0 {
		if x == 0 {
			return ""
		}
		x--
		c = g.Cell(x, y)
	}
	if links == nil || c.Link == 0 {
		return ""
	}
	link, _ := links.Get(c.Link)
	return link.URI
}
