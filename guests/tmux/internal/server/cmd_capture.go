/*
 * Copyright (c) 2009 Jonathan Alvarado <radobobo@users.sourceforge.net>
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

// This file translates cmd-capture-pane.c of tmux (D107).

package server

import (
	"bytes"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/xo/hail/guests/tmux/internal/char"
	"github.com/xo/hail/guests/tmux/internal/cmdlang"
	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/screen"
)

func (it *item) cmdClearHistory(args *cmdlang.Args) result {
	p := it.target.pane
	lines := 1
	_, some := args.Get('l')
	if some {
		n, err := args.Number('l', 0, math.MaxInt32, it.expand)
		if err != nil {
			return it.fail("lines %v", err)
		}
		lines = int(n)
	}
	for len(p.modes) > 0 {
		p.resetMode()
	}
	base := p.base
	g, v := base.Grid, base.Grid.View()
	switch {
	case lines == 0:
		v.Clear(0, 0, g.SX, g.SY, colour.Default)
		base.X, base.Y = 0, 0
	case args.Has('l'):
		// Keep the lines that end at the cursor.
		lines = min(lines, base.Y+1)
		start, tail := base.Y+1-lines, g.SY-base.Y-1
		if tail != 0 {
			v.DeleteLines(g.SY-tail, tail, colour.Default)
		}
		if start != 0 {
			v.DeleteLines(0, start, colour.Default)
		}
		base.Y = lines - 1
	}
	g.ClearHistory()
	if args.Has('H') {
		p.view.Shown.ResetLinks()
	}
	p.window.redrawAll()
	return resultNormal
}

func (it *item) cmdCapturePane(args *cmdlang.Args) result {
	c, p := it.client, it.target.pane
	var text []byte
	switch {
	case args.Has('R'):
		text = appendGrid(nil, p.base)
	case args.Has('P') && !args.Has('H'):
		text = p.parser.Pending()
		if args.Has('C') {
			text = escapePending(text)
		}
	default:
		var ok bool
		if text, ok = it.captureLines(args, p); !ok {
			return it.fail("no alternate screen")
		}
	}
	if !args.Has('p') {
		name, named := args.Get('b')
		if err := it.srv.storeBuffer(name, named, slices.Clone(text)); err != nil {
			return it.fail("%v", err)
		}
		return resultNormal
	}
	text = bytes.TrimSuffix(text, []byte("\n"))
	switch {
	case c != nil && c.flags&clientControl != 0:
		text, _, _ = bytes.Cut(text, []byte{0})
		c.control.writeLine(string(text))
	case c == nil || !c.canPrint():
		return it.fail("can't write to client")
	default:
		c.writeOutput(text)
		c.writeOutput([]byte("\n"))
	}
	return resultNormal
}

// escapePending writes each byte that is not printable as a number.
func escapePending(b []byte) []byte {
	var text []byte
	for _, c := range b {
		if c >= ' ' && c <= '~' && c != '\\' {
			text = append(text, c)
		} else {
			text = fmt.Appendf(text, "\\%03o", c)
		}
	}
	return text
}

// appendGrid writes all that the grid holds, for the tests of tmux.
func appendGrid(b []byte, s *screen.Screen) []byte {
	g := s.Grid
	b = fmt.Appendf(b, "G %dx%d (%d/%d)\n", g.SX, g.SY, g.HSize, g.HLimit)
	for y := range g.Rows() {
		l := g.Line(y)
		place := "-"
		if y >= g.HSize {
			place = fmt.Sprint(y - g.HSize)
		}
		b = fmt.Appendf(b, "\tL %d (%s) flags=%s[%x] %d/%d", y, place, l.Flags, uint16(l.Flags), l.Used(), l.Size())
		if l.Flags&grid.LineOSC133 != 0 {
			o := l.OSC133
			b = fmt.Appendf(b, " osc133=%d,%d,%d,%d,%d", o.PromptCol, o.CommandCol, o.OutputStartCol, o.OutputEndCol, o.ExitStatus)
		}
		b = append(b, '\n')
		for x := range g.SX {
			b = appendCell(b, s, x, y)
		}
	}
	return b
}

func appendCell(b []byte, s *screen.Screen, x, y int) []byte {
	c := s.Grid.Cell(x, y)
	text, _, _ := strings.Cut(c.Data.String(), "\x00")
	text = char.Escape(text, char.VisOctal|char.VisCStyle|char.VisTab|char.VisNewline)
	uri, id := "NONE", "NONE"
	if l, ok := s.Links.Get(c.Link); ok && c.Link != 0 {
		if uri = l.URI; l.ID != "" {
			id = l.ID
		}
	}
	flags := c.Flags
	if c.FG&colour.Flag256 != 0 {
		flags |= grid.FlagFG256
	}
	if c.BG&colour.Flag256 != 0 {
		flags |= grid.FlagBG256
	}
	return fmt.Appendf(b, "\t\tC %d,%d data=(%d,%d,%s) flags=%s[%x] attr=%s[%x] fg=%s[%x] bg=%s[%x] us=%s[%x] link=%s linkid=%s\n",
		y, x, c.Data.Width, c.Data.Size, text, flags, uint16(flags), grid.AttrNames(c.Attr), uint16(c.Attr),
		c.FG, uint32(c.FG), c.BG, uint32(c.BG), c.US, uint32(c.US), uri, id)
}

// captureRow returns the row that the flag -S or -E names, from the start of
// the history.
func (it *item) captureRow(args *cmdlang.Args, g *grid.Grid, flag byte, whole, fallback int) int {
	if text, ok := args.Get(flag); ok && text == "-" {
		return whole
	}
	n, err := args.Number(flag, math.MinInt32, math.MaxInt16, it.expand)
	if err != nil {
		return fallback // C ignores a bad number
	}
	return min(max(g.HSize+int(n), 0), g.Rows()-1)
}

// captureLines returns lines of the pane. It returns false when there is no
// alternate screen and the user wants to know.
func (it *item) captureLines(args *cmdlang.Args, p *pane) ([]byte, bool) {
	s := p.base
	g := s.Grid
	if args.Has('a') {
		if g = s.SavedGrid(); g == nil {
			return nil, args.Has('q')
		}
	} else if args.Has('M') && len(p.modes) > 0 {
		if m, ok := p.modes[0].(screener); ok {
			s = m.otherScreen()
			g = s.Grid
		}
	}
	top := it.captureRow(args, g, 'S', 0, g.HSize)
	bottom := it.captureRow(args, g, 'E', g.Rows()-1, g.Rows()-1)
	if bottom < top {
		top, bottom = bottom, top
	}

	join, links := args.Has('J'), args.Has('H')
	var flags grid.StringFlags
	if args.Has('e') {
		flags |= grid.StringWithSequences
	}
	if args.Has('C') {
		flags |= grid.StringEscapeSequences
	}
	if !join && !args.Has('T') {
		flags |= grid.StringEmptyCells
	}
	if !join && !args.Has('N') {
		flags |= grid.StringTrimSpaces
	}
	last := grid.DefaultCell()
	var seen []uint32
	var b []byte
	for y := top; y <= bottom; y++ {
		l := g.Line(y)
		var text string
		if links {
			if text, seen = lineLinks(s, g, y, seen); text == "" {
				continue
			}
		} else {
			text = g.StringCells(0, y, p.base.SX(), &last, flags, s.Links)
		}
		if args.Has('L') {
			b = fmt.Appendf(b, "%d ", y-g.HSize)
		}
		if args.Has('I') {
			var at int64
			if t := g.LineTime(l); !t.IsZero() {
				at = t.Unix()
			}
			b = fmt.Appendf(b, "%d ", at)
		}
		if args.Has('F') {
			b = append(b, lineLetters(l.Flags)...)
			b = append(b, ' ')
		}
		b = append(b, text...)
		if !join || l.Flags&grid.LineWrapped == 0 {
			b = append(b, '\n')
		}
	}
	return b, true
}

// lineLetters returns the letters of capture-pane -F.
func lineLetters(flags grid.LineFlags) string {
	var b strings.Builder
	for _, f := range []struct {
		flag   grid.LineFlags
		letter byte
	}{
		{grid.LineDead, 'D'}, {grid.LineHyperlink, 'H'}, {grid.LineStartOutput, 'O'}, {grid.LineStartPrompt, 'P'},
		{grid.LineWrapped, 'W'}, {grid.LineExtended, 'X'},
	} {
		if flags&f.flag != 0 {
			b.WriteByte(f.letter)
		}
	}
	if b.Len() == 0 {
		return "-"
	}
	return b.String()
}

// lineLinks returns the hyperlinks of a line that are not in seen, and seen with
// them.
func lineLinks(s *screen.Screen, g *grid.Grid, y int, seen []uint32) (string, []uint32) {
	l := g.Line(y)
	if l.Flags&grid.LineHyperlink == 0 {
		return "", seen
	}
	var list []string
	for x := range l.Used() {
		n := g.Cell(x, y).Link
		if n == 0 || slices.Contains(seen, n) {
			continue
		}
		link, ok := s.Links.Get(n)
		if !ok {
			continue
		}
		if len(seen) == g.SX {
			break // the limit of C, for all lines together
		}
		seen = append(seen, n)
		list = append(list, link.URI)
	}
	return strings.Join(list, " "), seen
}
