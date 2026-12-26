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
	"bytes"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/xo/hail/regex"

	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/screen"
)

// The limits of a search.
const (
	// searchTimeout ends a search for good, and searchAllTimeout ends the count
	// of all matches, so that only those on the screen get a mark.
	searchTimeout    = 10 * time.Second
	searchAllTimeout = 200 * time.Millisecond
	// searchMaxLine is the number of columns of a wrapped line from which no
	// further row is added for an expression.
	searchMaxLine = 2000
)

// copySearch is the last search and its matches.
type copySearch struct {
	kind copySearchKind
	// down is the direction of the last search, and kind the one that the user
	// asked for.
	down  bool
	regex bool
	text  string

	// marks holds a number for each cell of the screen that is in a match. It is
	// nil without a search. Matches next to each other have different numbers.
	marks    []uint8
	nextMark uint8

	// count is the number of matches, or -1, and index the one at the cursor,
	// from 1, or -1. more says that there are more matches than count.
	count, index int
	more         bool
	// places holds the cells of all matches, from the start of the history. It
	// is nil when they were not counted.
	places []int
	// first says that no search ran yet.
	first bool

	// origin is where an incremental search started.
	origin   copyOrigin
	timedOut bool
}

// copyOrigin is a place of the cursor and the view.
type copyOrigin struct {
	set        bool
	cx, cy, oy int
}

type copySearchKind uint8

const (
	searchNone copySearchKind = iota
	searchUp
	searchDown
)

// newCopySearch returns the state for a new mode. It takes over the last search
// in the pane.
func newCopySearch(p *pane) copySearch {
	s := copySearch{count: -1, index: -1, first: true}
	if p.search.text != "" {
		s.kind, s.regex, s.text = searchUp, p.search.regex, p.search.text
	}
	return s
}

// clearMarks forgets the matches.
func (m *copyMode) clearMarks() {
	s := &m.search
	s.count, s.index, s.more, s.places, s.marks = -1, -1, false, nil, nil
}

// needle is what a search looks for.
type needle struct {
	fold bool
	// cells holds the text. Without an expression, they are compared.
	cells []grid.Cell
	re    *regex.Regexp
	// start says that the expression can have a ^.
	start bool
	// failed says that a search took too many steps. No later one matches.
	failed bool
}

// maxSearchSteps is the limit of a search in one line with an expression that
// has a back reference. It is about a third of a second. The server does nothing
// else in that time.
const maxSearchSteps = 50_000_000

// newNeedle returns what to look for. It returns nil when the text is empty or
// the expression is not valid.
func (m *copyMode) newNeedle(text string, isRegex bool) *needle {
	shared := m.pane.srv().screens
	width := shared.TextWidth(text)
	if width == 0 {
		return nil
	}
	n := &needle{fold: isLowercase(text)}
	s := shared.New(width, 1, 0)
	defer s.Free()
	w := screen.NewWriter(s)
	c := grid.DefaultCell()
	w.Puts(&c, text)
	w.Stop()
	n.cells = make([]grid.Cell, s.SX())
	for x := range n.cells {
		n.cells[x] = s.Grid.Cell(x, 0)
	}
	if !isRegex {
		return n
	}
	expr := string(appendCells(nil, s.Grid, 0, 0))
	flags := regex.Extended | regex.UTF8
	if n.fold {
		flags |= regex.ICase
	}
	var err error
	if n.re, err = regex.Compile(expr, flags); err != nil {
		return nil
	}
	n.re.Limit(maxSearchSteps)
	n.start = strings.Contains(expr, "^")
	return n
}

// isLowercase reports whether a search ignores the case. A text with a byte
// that is not ASCII does not, as in C with a signed char.
func isLowercase(s string) bool {
	for i := range len(s) {
		if s[i] >= 0x80 || s[i] >= 'A' && s[i] <= 'Z' {
			return false
		}
	}
	return true
}

func lower(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		c += 'a' - 'A'
	}
	return c
}

// isAt reports whether the cell at i of the needle matches a cell.
func (n *needle) isAt(c *grid.Cell, i int) bool {
	w := &n.cells[i]
	if c.Flags&grid.FlagTab != 0 && w.Data.Is("\t") {
		return true
	}
	if c.Data.Size != w.Data.Size || c.Data.Width != w.Data.Width {
		return false
	}
	if n.fold && c.Data.Size == 1 {
		return lower(c.Data.Bytes[0]) == w.Data.Bytes[0]
	}
	return bytes.Equal(c.Data.Bytes[:c.Data.Size], w.Data.Bytes[:w.Data.Size])
}

// canStart is a fast test of the first cell. It returns false only when the
// needle cannot match there.
func (n *needle) canStart(l *grid.Line, x int) bool {
	p, extended, ok := l.Peek(x)
	if extended {
		return true
	}
	b := byte(' ')
	if ok {
		b, _ = p.Char.Byte()
	}
	if n.fold {
		b = lower(b)
	}
	first := &n.cells[0].Data
	return first.Size == 1 && first.Bytes[0] == b
}

// matchesAt reports whether the needle, which is no expression, matches at a
// cell. The text goes on over the end of a wrapped line.
func (n *needle) matchesAt(g *grid.Grid, x, y int) bool {
	last := g.Rows() - 1
	padding := 0
	for i := range n.cells {
		cx, cy := x+i+padding, y
		for cx >= g.SX && cy < last && g.Line(cy).Flags&grid.LineWrapped != 0 {
			cx -= g.SX
			cy++
		}
		// The numbers have no sign in C, so a tab before the end of a wrapped
		// line stops the match.
		if at := cx - padding; at < 0 || at >= g.SX {
			return false
		}
		c := g.Cell(cx, cy)
		if c.Flags&grid.FlagTab != 0 {
			padding += int(c.Data.Width) - 1
		}
		if !n.isAt(&c, i) {
			return false
		}
	}
	return true
}

// next returns the first match in a row that starts from the column first on
// and before the column last. width is 0 for a needle that is no expression.
func (n *needle) next(g *grid.Grid, y, first, last int) (x, width int, ok bool) {
	if n.re != nil {
		return n.nextRegex(g, y, first, last)
	}
	l := g.Line(y)
	for x := first; x < last; x++ {
		if n.canStart(l, x) && n.matchesAt(g, x, y) {
			return x, 0, true
		}
	}
	return 0, 0, false
}

// previous returns the last match in a row that starts before the column last.
func (n *needle) previous(g *grid.Grid, y, last int) (x, width int, ok bool) {
	if n.re != nil {
		return n.previousRegex(g, y, last)
	}
	l := g.Line(y)
	for x := last - 1; x >= 0; x-- {
		if n.canStart(l, x) && n.matchesAt(g, x, y) {
			return x, 0, true
		}
	}
	return 0, 0, false
}

// find returns the first match of the expression. With inside, the text is not
// the start of a line, so that no ^ matches there.
func (n *needle) find(text string, inside bool) []int {
	if n.failed {
		return nil
	}
	if !inside || !n.start {
		at, err := n.re.Find(text)
		n.failed = err != nil
		return at
	}
	// A newline takes the place of the start of the line.
	in := n.re.Prepare("\n" + text)
	for i := range len(text) + 1 {
		at, err := n.re.MatchAt(in, i+1, len(text)+1)
		if err != nil {
			n.failed = true
			return nil
		}
		if at != nil {
			return []int{at[0] - 1, at[1] - 1}
		}
	}
	return nil
}

// cellText returns the text of a cell for an expression. It is empty for the
// columns after the first of a wide character. As in C, a cell with a long form
// counts as what it was when it got that form. A character that replaced a tab
// is still a tab, and a tab that replaced such a character has no text.
func cellText(g *grid.Grid, l *grid.Line, x, y int) string {
	p, extended, ok := l.Peek(x)
	if !ok {
		return " "
	}
	switch flags := l.EntryFlags(x); {
	case flags&grid.FlagPadding != 0:
		return ""
	case !extended:
		b, _ := p.Char.Byte()
		return string([]byte{b})
	case flags&grid.FlagTab != 0:
		return "\t"
	case p.Flags&grid.FlagTab != 0:
		return ""
	}
	c := g.Cell(x, y)
	return c.Data.String()
}

// appendCells adds the text of a row from a column on.
func appendCells(out []byte, g *grid.Grid, x, y int) []byte {
	if l := g.Line(y); l != nil {
		for ; x < g.SX; x++ {
			out = append(out, cellText(g, l, x, y)...)
		}
	}
	return out
}

// lineText returns the text of a wrapped line from a cell on, and the number of
// its cells.
func lineText(g *grid.Grid, x, y int) (text string, cells int) {
	out := appendCells(nil, g, x, y)
	cells = g.SX - x
	for last := g.Rows() - 1; y < last && cells < searchMaxLine && g.Line(y).Flags&grid.LineWrapped != 0; {
		y++
		out = appendCells(out, g, 0, y)
		cells += g.SX
	}
	return string(out), cells
}

// cellOf returns the cell, among n cells from x and y on, where the text after
// it is the end of a line. Without one, it returns the cell after them. A wide
// character starts in the last column of the one before it, and has no place at
// the end of the text, as in C.
func cellOf(g *grid.Grid, n, x, y int, text string) (cx, cy int) {
	cells := make([]string, 0, max(n, 0))
	for cx, cy = x, y; len(cells) < n; {
		l := g.Line(cy)
		if l == nil {
			if len(cells) == 0 {
				return x, y
			}
			break
		}
		cells = append(cells, cellText(g, l, cx, cy))
		if cx++; cx == g.SX {
			cx, cy = 0, cy+1
		}
	}
	at := 0
	for at < len(cells) && !startsWithCells(text, cells[at:]) {
		at++
	}
	cx, cy = x+at, y
	for cx >= g.SX {
		cx -= g.SX
		cy++
	}
	return cx, cy
}

func startsWithCells(text string, cells []string) bool {
	for _, c := range cells {
		if text == "" {
			return false
		}
		c = c[:min(len(c), max(len(text), 1))]
		if !strings.HasPrefix(text, c) {
			return false
		}
		text = text[len(c):]
	}
	return true
}

func (n *needle) nextRegex(g *grid.Grid, y, first, last int) (x, width int, ok bool) {
	// The last match can be at the end of the row.
	if first >= last {
		return 0, 0, false
	}
	text, cells := lineText(g, first, y)
	at := n.find(text, first != 0)
	if at == nil || at[0] == at[1] {
		return 0, 0, false
	}
	x, cy := cellOf(g, cells, first, y, text[at[0]:])
	if cy != y || x >= last {
		return 0, 0, false
	}
	endX, endY := cellOf(g, cells-(x-first), x, y, text[at[1]:])
	return x, endX + (endY-y)*g.SX - x, true
}

func (n *needle) previousRegex(g *grid.Grid, y, last int) (x, width int, ok bool) {
	text, cells := lineText(g, 0, y)
	cx := 0
	for {
		// The rest of the text is a new one, so that a ^ matches at each step,
		// as in C.
		at := n.find(text, false)
		if at == nil || at[0] == at[1] {
			break
		}
		startX, startY := cellOf(g, cells, cx, y, text[at[0]:])
		if startY > y || startX >= last {
			break
		}
		cells -= startX - cx
		endX, endY := cellOf(g, cells, startX, y, text[at[1]:])
		x, width = startX, endX+(endY-y)*g.SX-startX
		if endY > y || endX >= last {
			return x, width, true
		}
		cells -= width
		cx = endX
		text = text[at[1]:]
	}
	if width <= 0 || n.failed {
		return 0, 0, false
	}
	return x, width, true
}

// overlap goes back from a match at the start of a row to one in the rows
// before it, down to last, that ends at the same place. y and the result are one
// more than the row.
func (n *needle) overlap(g *grid.Grid, x, width, y, last int) (int, int) {
	end := func(x, width, y int) [2]int {
		for x += width; x > g.SX-1; x -= g.SX {
			y++
		}
		return [2]int{x, y}
	}
	old := end(x, width, y-1)
	for cx, cy := x, y; cx == 0 && cy-1 > last && g.Line(cy-2).Flags&grid.LineWrapped != 0; {
		cy--
		var w int
		var ok bool
		if cx, w, ok = n.previousRegex(g, cy-1, g.SX); !ok || end(cx, w, cy-1) != old {
			break
		}
		x, y = cx, cy
	}
	return x, y
}

// searchFrom looks for the needle from a place to the row end, and moves the
// cursor there. With wrap, it then goes on from the other end of the text.
func (m *copyMode) searchFrom(n *needle, x, y, end int, down, wrap bool) bool {
	g := m.backing.Grid
	from := y
	if down {
		for ; y <= end; y++ {
			if at, _, ok := n.next(g, y, x, g.SX); ok {
				m.scrollTo(at, y, true)
				return true
			}
			x = 0
		}
	} else {
		for i := y + 1; i > end; i-- {
			if at, width, ok := n.previous(g, i-1, x+1); ok {
				if n.re != nil {
					at, i = n.overlap(g, at, width, i, end)
				}
				m.scrollTo(at, i-1, true)
				return true
			}
			x = g.SX - 1
		}
	}
	switch {
	case !wrap:
		return false
	case down:
		return m.searchFrom(n, 0, 0, from, true, false)
	}
	return m.searchFrom(n, g.SX-1, g.Rows()-1, from, false, false)
}

// step moves a place to the next cell. At the end of the text it stays, or with
// wrap goes to the start.
func (m *copyMode) step(x, y int, wrap bool) (int, int) {
	g := m.backing.Grid
	switch {
	case x != g.SX-1:
		return x + 1, y
	case y != g.Rows()-1:
		return 0, y + 1
	case wrap:
		return 0, 0
	}
	return x, y
}

// stepBack is step in the other direction.
func (m *copyMode) stepBack(x, y int, wrap bool) (int, int) {
	g := m.backing.Grid
	switch {
	case x != 0:
		return x - 1, y
	case y != 0:
		return g.SX - 1, y - 1
	case wrap:
		return g.SX - 1, g.Rows() - 1
	}
	return x, y
}

// afterMatch returns the place after the match at a place.
func (m *copyMode) afterMatch(x, y int, wrap bool) (int, int) {
	g, marks := m.backing.Grid, m.search.marks
	start, ok := m.markIndex(x, y)
	if marks == nil || !ok || marks[start] == 0 {
		return x, y
	}
	for {
		at, ok := m.markIndex(x, y)
		if !ok || marks[at] != marks[start] {
			return x, y
		}
		end := x == g.SX-1 && y == g.Rows()-1
		x, y = m.step(x, y, wrap)
		if end {
			return x, y
		}
	}
}

// isExpression reports whether a text has a character with a meaning.
func isExpression(s string) bool { return strings.ContainsAny(s, `^$*+()?[].\`) }

// find searches for the text of the search and moves the cursor there. It
// returns false when there is no match.
func (m *copyMode) find(down, isRegex bool) bool {
	s, p, g := &m.search, m.pane, m.backing.Grid
	isRegex = isRegex && isExpression(s.text)
	s.down = down
	if s.timedOut {
		return false
	}

	// The same search only looks at the screen again.
	visibleOnly := false
	if s.first || p.search.text == "" || s.places == nil || p.search.regex != isRegex {
		s.first = false
	} else {
		visibleOnly = p.search.text == s.text
	}
	if !visibleOnly && s.marks != nil {
		m.clearMarks()
	}
	p.search = paneSearch{text: s.text, regex: isRegex}

	if p.srv().screens.TextWidth(s.text) == 0 {
		return false
	}
	n := m.newNeedle(s.text, isRegex)
	wrap, vi := p.window.options.Flag("wrap-search"), m.viKeys()

	x, y := m.cx, m.row()
	end := 0
	switch {
	case !down:
		x, y = m.stepBack(x, y, wrap)
	case vi && s.marks != nil:
		// The keys of vi leave the cursor at the start of a match, and those of
		// emacs after it.
		x, y = m.afterMatch(x, y, wrap)
	case vi:
		x, y = m.step(x, y, wrap)
	}
	if down {
		end = g.Rows() - 1
	}

	found := n != nil && m.searchFrom(n, x, y, end, down, wrap)
	switch {
	case !found:
		if !visibleOnly {
			m.markMatches(n, isRegex, false)
		}
	case down:
		m.markMatches(n, isRegex, visibleOnly)
		m.settleDown(n, end, wrap, vi)
	default:
		m.markMatches(n, isRegex, visibleOnly)
		m.settleUp()
	}
	if n != nil && n.failed {
		// The user sees that the search did not end, as for one that took too
		// long.
		s.timedOut = true
		m.clearMarks()
	}
	m.redraw()
	return found
}

// settleDown moves the cursor to its place in or after the match that a search
// down found.
func (m *copyMode) settleDown(n *needle, end int, wrap, vi bool) {
	x, y := m.cx, m.row()
	marks := m.search.marks
	// A match in the middle of another one does not count.
	if at, ok := m.markIndex(x, y); ok && at > 0 && marks != nil && marks[at] == marks[at-1] {
		x, y = m.afterMatch(x, y, wrap)
		m.searchFrom(n, x, y, end, true, wrap)
		x, y = m.cx, m.row()
	}
	m.setMatchIndex(x, y)
	if !vi {
		x, y = m.afterMatch(x, y, wrap)
		m.cx, m.cy = x, y-m.top()
	}
}

// settleUp moves the cursor to the start of the match that a search up found.
func (m *copyMode) settleUp() {
	x, y := m.cx, m.row()
	marks := m.search.marks
	if start, ok := m.markIndex(x, y); ok && marks != nil {
		for {
			at, ok := m.markIndex(x, y)
			if !ok || marks[at] != marks[start] {
				break
			}
			m.cx, m.cy = x, y-m.top()
			if at == 0 {
				break
			}
			x, y = m.stepBack(x, y, false)
		}
	}
	m.setMatchIndex(m.cx, m.row())
}

// visibleRows returns the rows on the screen, with those before them when the
// first one goes on from there.
func (m *copyMode) visibleRows() (start, end int) {
	g := m.backing.Grid
	for start = m.top(); start > 0; start-- {
		if l := g.Line(start - 1); l == nil || l.Flags&grid.LineWrapped == 0 {
			break
		}
	}
	return start, m.top() + g.SY
}

// markIndex returns the place of a cell in the marks. ok is false when it does
// not show.
func (m *copyMode) markIndex(x, y int) (at int, ok bool) {
	g := m.backing.Grid
	y -= m.top()
	if x < 0 || x >= g.SX || y < 0 || y >= g.SY {
		return 0, false
	}
	return y*g.SX + x, true
}

// markIndexAtCursor is markIndex for the cursor. When that is after the last
// column, after is true and the last cell counts.
func (m *copyMode) markIndexAtCursor() (at int, after, ok bool) {
	x, width := m.cx, m.backing.SX()
	if after = x >= width; after {
		x = width - 1
	}
	at, ok = m.markIndex(x, m.row())
	return at, after, ok
}

// addPlace keeps the place of a match. It returns false when the text has too
// many cells to count them.
func (m *copyMode) addPlace(x, y int) bool {
	width := int64(m.backing.SX())
	if int64(y) > (math.MaxUint32-int64(x))/width {
		m.search.places = nil
		return false
	}
	m.search.places = append(m.search.places, y*int(width)+x)
	return true
}

// setMatchIndex finds the number of the match that starts at a place.
func (m *copyMode) setMatchIndex(x, y int) {
	s := &m.search
	s.index = -1
	want := y*m.backing.SX() + x
	if i, ok := slices.BinarySearch(s.places, want); ok {
		s.index = i + 1
	}
}

// mark marks a match on the screen. It returns the number of columns after
// which the search goes on.
func (m *copyMode) mark(x, y, width int, isRegex bool) int {
	s, g := &m.search, m.backing.Grid
	start, ok := m.markIndex(x, y)
	if !ok {
		return width
	}
	rest := g.SX*g.SY - start
	width = min(width, rest)
	for i := 0; i < width; i++ {
		if !isRegex {
			if c := g.Cell(x+i, y); c.Flags&grid.FlagTab != 0 {
				width += int(c.Data.Width) - 1
			}
			width = min(width, rest)
		}
		if s.marks[start+i] == 0 {
			s.marks[start+i] = s.nextMark
		}
	}
	if s.nextMark == math.MaxUint8 {
		s.nextMark = 0
	}
	s.nextMark++
	return width
}

// markMatches marks the matches on the screen, and counts all of them unless
// visibleOnly is set. A nil needle stands for the text of the last search.
func (m *copyMode) markMatches(n *needle, isRegex, visibleOnly bool) {
	s, g := &m.search, m.backing.Grid
	if n == nil {
		if n = m.newNeedle(s.text, isRegex); n == nil {
			s.marks = nil
			return
		}
	}

	began := time.Now()
	oldIndex := s.index
	start, end := 0, g.Rows()
	if visibleOnly {
		start, end = m.visibleRows()
	} else {
		s.index, s.places = -1, make([]int, 0, 64)
	}
	found, stopped := 0, false
	track := !visibleOnly
	run := func(limited bool) {
		s.marks, s.nextMark = make([]uint8, g.SX*g.SY), 1
		for y := start; y < end; y++ {
			for x := 0; ; {
				at, width, ok := n.next(g, y, x, g.SX)
				if !ok {
					break
				}
				if isRegex {
					if c := g.Cell(at+width-1, y); c.Data.Width > 2 {
						width += int(c.Data.Width) - 1
					}
				} else {
					width = len(n.cells)
				}
				found++
				if track {
					track = m.addPlace(at, y)
				}
				x = at + max(m.mark(at, y, width, isRegex), 1)
			}
			took := time.Since(began)
			if took > searchTimeout {
				s.timedOut = true
				return
			}
			if limited && took > m.pane.srv().countLimit {
				stopped = true
				return
			}
		}
	}
	run(!visibleOnly)
	if stopped && !s.timedOut {
		// Mark only what shows.
		start, end = m.visibleRows()
		run(false)
	}
	if n.failed {
		s.timedOut = true
	}
	switch {
	case s.timedOut:
		m.clearMarks()
	case visibleOnly:
	case stopped:
		if track {
			s.places = []int{} // and not nil, which asks for another count
		}
		s.index, s.count, s.more = -1, roundCount(found), true
	default:
		s.count, s.more = found, false
		if oldIndex > 0 && oldIndex <= s.count {
			s.index = oldIndex
		}
	}
}

// roundCount returns what to show for a count that did not end.
func roundCount(n int) int {
	switch {
	case n > 1000:
		return 1000
	case n > 100:
		return 100
	case n > 10:
		return 10
	}
	return -1
}

// matchAround returns the first and the last cell with the mark of the cell at.
func (m *copyMode) matchAround(at int) (start, end int) {
	marks := m.search.marks
	for start = at; start > 0 && marks[start-1] == marks[at]; {
		start--
	}
	for end = at; end < len(marks)-1 && marks[end+1] == marks[at]; {
		end++
	}
	return start, end
}

// matchAtCursor returns the text of the match at the cursor or just before it.
func (m *copyMode) matchAtCursor() string {
	marks, g := m.search.marks, m.backing.Grid
	if marks == nil {
		return ""
	}
	at, after, ok := m.markIndexAtCursor()
	if !ok {
		return ""
	}
	if marks[at] == 0 {
		if after || at == 0 || marks[at-1] == 0 {
			return ""
		}
		at--
	}
	var out strings.Builder
	for i, end := m.matchAround(at); i <= end; i++ {
		c := g.Cell(i%g.SX, m.top()+i/g.SX)
		switch {
		case c.Flags&grid.FlagTab != 0:
			out.WriteByte('\t')
		case c.Flags&grid.FlagPadding == 0:
			out.WriteString(c.Data.String())
		}
	}
	return out.String()
}

// searchAs searches for a text that the user gave, as often as the prefix says.
func (m *copyMode) searchAs(text string, kind copySearchKind, isRegex bool) {
	s := &m.search
	s.text, s.kind, s.regex, s.timedOut = text, kind, isRegex, false
	m.searchAgain(kind)
}

func (m *copyMode) searchAgain(kind copySearchKind) {
	if kind == searchNone {
		return
	}
	for range m.prefix {
		m.find(kind == searchDown, m.search.regex)
	}
}

// searchIncremental searches while the user types. The first character of the
// text says what to do: = starts from the same place in the direction of kind,
// and + and - go to the match after or before.
func (m *copyMode) searchIncremental(text string, kind copySearchKind, isRegex bool) copyAction {
	s := &m.search
	s.timedOut = false
	old := copyOrigin{cx: m.cx, cy: m.cy, oy: m.oy}
	var what byte
	if text != "" {
		what, text = text[0], text[1:]
	}
	action := copyMoved
	switch {
	case !s.origin.set:
		s.origin = copyOrigin{set: true, cx: m.cx, cy: m.cy, oy: m.oy}
	case s.text != "" && text != s.text:
		m.cx, m.cy, m.oy = s.origin.cx, s.origin.cy, min(s.origin.oy, m.history())
		m.cx = min(m.cx, m.limit(m.row(), false))
		action = copyRedraw
	}
	if text == "" {
		m.clearMarks()
		return copyRedraw
	}
	switch what {
	case '=':
		s.kind = kind
	case '+':
		s.kind = searchDown
	case '-':
		s.kind = searchUp
	default:
		return action
	}
	s.regex, s.text = isRegex, text
	if m.find(s.kind == searchDown, isRegex) {
		return action
	}
	if !m.viKeys() {
		m.cx, m.cy = old.cx, old.cy
		if m.oy != old.oy {
			m.oy = old.oy
			m.markMatches(nil, isRegex, true)
		}
	}
	return copyRedraw
}
