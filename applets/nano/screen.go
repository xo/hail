package nano

import (
	"bufio"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/tinfo"
	"github.com/xo/terminfo"
)

// This file draws the screen (EDITOR.md, "The screen"). The editor draws
// each frame into a grid of cells, compares it with the grid of the last
// frame, and writes only the cells that changed. A resize, a resume and
// Ctrl-L draw the whole screen again.

// caps holds the strings of the terminal that the editor writes.
type caps struct {
	ti, te   string // enter and leave the screen of full-screen programs
	ks, ke   string // enter and leave the mode of the keypad
	cup      string // move the cursor, with two parameters
	el       string // clear to the end of the line
	clear    string // clear the screen and go home
	rev, sgr string // reverse video, and no attribute
	hide     string // hide the cursor
	show     string // show the cursor
}

// vt100 holds the strings of a terminal of the family of the VT100, for a
// terminal whose terminfo entry the editor cannot read, such as the
// console of Windows.
var vt100 = caps{
	ti: "\x1b[?1049h", te: "\x1b[?1049l",
	ks: "\x1b[?1h\x1b=", ke: "\x1b[?1l\x1b>",
	cup: "\x1b[%i%p1%d;%p2%dH", el: "\x1b[K", clear: "\x1b[H\x1b[2J",
	rev: "\x1b[7m", sgr: "\x1b[m",
	hide: "\x1b[?25l", show: "\x1b[?12l\x1b[?25h",
}

// The sequences that turn bracketed paste on and off. A terminal that does
// not know them ignores them.
const (
	pasteOn  = "\x1b[?2004h"
	pasteOff = "\x1b[?2004l"
)

// loadCaps reads the terminfo entry of the terminal of TERM through the
// file system of the invocation, as clear does. An entry that does not
// move the cursor, and a terminal with no entry, take the strings of the
// VT100.
func loadCaps(inv *applet.Invocation) *caps {
	c := vt100
	ti, err := tinfo.Load(inv, inv.Env.Get("TERM"))
	if err != nil || len(ti.Strings) <= terminfo.CursorAddress || len(ti.Strings[terminfo.CursorAddress]) == 0 {
		return &c
	}
	set := func(f *string, i int) {
		if i < len(ti.Strings) && len(ti.Strings[i]) > 0 {
			s := string(ti.Strings[i])
			if strings.Contains(s, "$<") {
				var b strings.Builder
				_, _ = ti.Puts(&b, s, 1, 0)
				s = b.String()
			}
			*f = s
		}
	}
	set(&c.ti, terminfo.EnterCaMode)
	set(&c.te, terminfo.ExitCaMode)
	set(&c.ks, terminfo.KeypadXmit)
	set(&c.ke, terminfo.KeypadLocal)
	set(&c.cup, terminfo.CursorAddress)
	set(&c.el, terminfo.ClrEol)
	set(&c.clear, terminfo.ClearScreen)
	set(&c.rev, terminfo.EnterReverseMode)
	set(&c.sgr, terminfo.ExitAttributeMode)
	set(&c.hide, terminfo.CursorInvisible)
	set(&c.show, terminfo.CursorNormal)
	return &c
}

// goTo returns the string that moves the cursor to the row row and the
// column col, from 0.
func (c *caps) goTo(row, col int) string {
	return terminfo.Printf([]byte(c.cup), row, col)
}

// cell is one cell of the screen. A wide character takes its cell and the
// cell after it, whose s is "".
type cell struct {
	s   string
	rev bool
}

// blank is an empty cell.
var blank = cell{s: " "}

// screen is the grid of the terminal, and what the terminal shows now.
type screen struct {
	rows, cols int
	cur        [][]cell
	// prev is the grid that the terminal shows, or nil when the editor
	// must draw the whole screen.
	prev [][]cell
	tc   *caps
	w    *bufio.Writer
	rev  bool
}

// newScreen returns a screen of rows rows and cols columns that writes to
// w with the strings of tc.
func newScreen(tc *caps, w *bufio.Writer, rows, cols int) *screen {
	s := &screen{tc: tc, w: w}
	s.resize(rows, cols)
	return s
}

// resize gives the screen a new size, and draws it all at the next flush.
func (s *screen) resize(rows, cols int) {
	s.rows, s.cols = max(rows, 0), max(cols, 0)
	s.cur = newGrid(s.rows, s.cols)
	s.prev = nil
}

// newGrid returns a grid of blank cells.
func newGrid(rows, cols int) [][]cell {
	g := make([][]cell, rows)
	for i := range g {
		g[i] = make([]cell, cols)
		for j := range g[i] {
			g[i][j] = blank
		}
	}
	return g
}

// clear fills the grid with blank cells, for a new frame.
func (s *screen) clear() {
	for _, row := range s.cur {
		for j := range row {
			row[j] = blank
		}
	}
}

// fill makes the row row reverse video from the column from to its end.
func (s *screen) fill(row, from int, rev bool) {
	if row < 0 || row >= s.rows {
		return
	}
	for j := max(from, 0); j < s.cols; j++ {
		s.cur[row][j].rev = rev
	}
}

// put writes the text t at the row row and the column col, and returns the
// column after it. It cuts the text at the edge of the screen, and never
// fills the last cell of the last row, so that the terminal does not
// scroll.
func (s *screen) put(row, col int, t string, rev bool) int {
	for _, g := range layout([]byte(t), 8, -1) {
		col = s.putGlyph(row, col, g, rev)
	}
	return col
}

// putGlyph writes the glyph g at the row row and the column col, and
// returns the column after it. A glyph that does not fit takes spaces in
// its place.
func (s *screen) putGlyph(row, col int, g glyph, rev bool) int {
	if row < 0 || row >= s.rows || col < 0 {
		return col + g.w
	}
	limit := s.cols
	if row == s.rows-1 {
		limit--
	}
	cells := s.cur[row]
	switch {
	case col+g.w > limit:
		for j := col; j < limit; j++ {
			cells[j] = cell{s: " ", rev: rev}
		}
	case g.ctl:
		// The text of a tab, a control character or a bad byte has one
		// character for each column.
		j := col
		for _, r := range g.s {
			cells[j] = cell{s: string(r), rev: rev}
			j++
		}
	default:
		cells[col] = cell{s: g.s, rev: rev}
		for j := 1; j < g.w; j++ {
			cells[col+j] = cell{s: "", rev: rev}
		}
	}
	return col + g.w
}

// flush writes the cells that changed since the last frame, puts the
// cursor at the row row and the column col, and shows it when show is
// true.
func (s *screen) flush(row, col int, show bool) error {
	s.w.WriteString(s.tc.hide)
	full := s.prev == nil
	if full {
		s.attr(false)
		s.w.WriteString(s.tc.clear)
		s.prev = newGrid(s.rows, s.cols)
	}
	for i := range s.rows {
		s.flushRow(i)
	}
	s.attr(false)
	if row >= 0 && row < s.rows && col >= 0 && col < s.cols {
		s.w.WriteString(s.tc.goTo(row, col))
	}
	if show {
		s.w.WriteString(s.tc.show)
	}
	return s.w.Flush()
}

// flushRow writes the cells of the row i that changed.
func (s *screen) flushRow(i int) {
	cur, prev := s.cur[i], s.prev[i]
	first, last := -1, -1
	for j := range cur {
		if cur[j] != prev[j] {
			if first < 0 {
				first = j
			}
			last = j
		}
	}
	if first < 0 {
		return
	}
	// A span starts and ends on whole characters, of the new frame and
	// of the old one.
	for first > 0 && (cur[first].s == "" || prev[first].s == "") {
		first--
	}
	for last+1 < len(cur) && (cur[last+1].s == "" || prev[last+1].s == "") {
		last++
	}
	// When the rest of the row is blank, clear it with one string.
	end := len(cur)
	for end > first && cur[end-1] == blank {
		end--
	}
	clearRest := end <= last && s.tc.el != ""
	if !clearRest {
		end = last + 1
	}
	s.w.WriteString(s.tc.goTo(i, first))
	for j := first; j < end; j++ {
		c := cur[j]
		if c.s == "" {
			continue
		}
		s.attr(c.rev)
		s.w.WriteString(c.s)
	}
	if clearRest {
		s.attr(false)
		s.w.WriteString(s.tc.el)
	}
	copy(prev, cur)
}

// attr sets reverse video on or off.
func (s *screen) attr(rev bool) {
	if rev == s.rev {
		return
	}
	if rev {
		s.w.WriteString(s.tc.rev)
	} else {
		s.w.WriteString(s.tc.sgr)
	}
	s.rev = rev
}

// enter takes the screen of full-screen programs, the mode of the keypad
// and bracketed paste, and draws it all at the next flush.
func (s *screen) enter() {
	s.w.WriteString(s.tc.ti)
	s.w.WriteString(s.tc.ks)
	s.w.WriteString(pasteOn)
	s.prev = nil
	s.rev = false
}

// leave gives the terminal back the screen of the shell, and shows the
// cursor.
func (s *screen) leave() error {
	s.attr(false)
	s.w.WriteString(pasteOff)
	s.w.WriteString(s.tc.ke)
	s.w.WriteString(s.tc.show)
	s.w.WriteString(s.tc.te)
	s.prev = nil
	return s.w.Flush()
}

// edge writes the one-column text t at the column col of the row row, as
// the marks < and > of a line that goes past the edge of the screen. A
// wide character that the mark cuts becomes a space.
func (s *screen) edge(row, col int, t string) {
	if row < 0 || row >= s.rows || col < 0 || col >= s.cols {
		return
	}
	cells := s.cur[row]
	if cells[col].s == "" && col > 0 {
		cells[col-1] = blank
	}
	if col+1 < s.cols && cells[col+1].s == "" {
		cells[col+1] = blank
	}
	cells[col] = cell{s: t}
}
