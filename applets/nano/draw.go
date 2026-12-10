package nano

import (
	"strings"

	"github.com/xo/hail/applet"
)

// This file draws a frame: the title bar, the lines of the text, the status
// line and the two lines of help keys, in the layout of GNU nano.

// version returns the version of hail that the title bar shows when it has
// room. A test gives a version of its own, so that the title bar does not
// depend on the build.
var version = applet.Version

// shortcut is one key of the lines of help: the key and what it does.
type shortcut struct {
	key, label string
}

// The keys of the lines of help of the text, in two rows.
var mainKeys = [2][]shortcut{
	{{"^G", "Help"}, {"^O", "Write Out"}, {"^W", "Where Is"}, {"^K", "Cut"}, {"^C", "Location"}, {"M-U", "Undo"}, {"M-A", "Set Mark"}, {"M-W", "Next"}},
	{{"^X", "Exit"}, {"^R", "Read File"}, {"^\\", "Replace"}, {"^U", "Paste"}, {"^_", "Go To Line"}, {"M-E", "Redo"}, {"M-6", "Copy"}, {"M-Q", "Previous"}},
}

// The keys of the lines of help of a prompt, of a question, and of the
// screen of help.
var (
	cancelKeys = [2][]shortcut{{{"^C", "Cancel"}}, nil}
	searchKeys = [2][]shortcut{
		{{"^C", "Cancel"}, {"M-C", "Case Sens"}},
		{{"M-B", "Backwards"}, {"M-R", "Reg.exp."}},
	}
	yesNoKeys = [2][]shortcut{{{" Y", "Yes"}}, {{" N", "No"}, {"^C", "Cancel"}}}
	allKeys   = [2][]shortcut{{{" Y", "Yes"}, {" A", "All"}}, {{" N", "No"}, {"^C", "Cancel"}}}
	helpKeys  = [2][]shortcut{{{"^X", "Close"}, {"^Y", "Prev Page"}}, {{"^V", "Next Page"}}}
)

// layoutRows returns the rows of the screen: whether it has a title bar
// and a status line, and the rows of help keys and of text.
func (e *editor) layoutRows() (title, status bool, help, text int) {
	title = e.rows >= 3
	status = e.rows >= 2
	if !e.o.noHelp && e.rows >= 6 {
		help = 2
	}
	text = e.rows - help
	if title {
		text--
	}
	if status {
		text--
	}
	return title, status, help, max(text, 0)
}

// textRows returns the count of rows of text on the screen.
func (e *editor) textRows() int {
	_, _, _, n := e.layoutRows()
	return n
}

// draw draws a frame and writes what changed to the terminal. A terminal
// that cannot be written ends the editor.
func (e *editor) draw() {
	if e.end != endNone || e.scr == nil {
		return
	}
	s := e.scr
	s.clear()
	title, status, help, rows := e.layoutRows()
	if e.help != nil {
		e.help.draw(e)
		return
	}
	first := 0
	if title {
		e.drawTitle()
		first = 1
	}
	e.scroll(rows)
	cursorRow, cursorCol := -1, -1
	for r := range rows {
		n := e.top + r
		if n >= e.t.Lines() {
			break
		}
		col := e.drawLine(first+r, n)
		if n == e.line {
			cursorRow, cursorCol = first+r, col
		}
	}
	keys := mainKeys
	if status {
		row := first + rows
		switch {
		case e.prompt != nil:
			cursorRow, cursorCol = row, e.prompt.draw(s, row)
			keys = e.prompt.keys
		case e.msg != "":
			e.drawMessage(row, e.msg)
		case e.o.constShow:
			s.put(row, 0, e.position(false), false)
		}
	}
	if help > 0 {
		e.drawKeys(e.rows-2, keys)
	}
	e.flush(cursorRow, cursorCol)
}

// flush writes the frame, and ends the editor when the terminal cannot be
// written.
func (e *editor) flush(row, col int) {
	if err := e.scr.flush(row, col, row >= 0); err != nil {
		e.end = endHangup
		if applet.IsPipe(err) || e.ctx.Err() != nil {
			e.end = endSignal
		}
	}
}

// scroll moves the first line of the screen so that the screen shows the
// line of the cursor.
func (e *editor) scroll(rows int) {
	if rows <= 0 {
		return
	}
	switch {
	case e.center && (e.line < e.top || e.line >= e.top+rows):
		e.top = max(e.line-rows/2, 0)
	case e.line < e.top:
		e.top = e.line
	case e.line >= e.top+rows:
		e.top = e.line - rows + 1
	}
	e.center = false
}

// drawTitle draws the title bar: the name of the editor, the name of the
// file, and whether the text changed. The name of the file comes first
// when the bar is narrow. The version goes first, then the name of the
// editor.
func (e *editor) drawTitle() {
	s := e.scr
	s.fill(0, 0, true)
	name := e.name
	if name == "" {
		name = "New Buffer"
	}
	right := ""
	switch {
	case e.o.view:
		right = "View  "
	case e.modified():
		right = "Modified  "
	}
	nw, rw := width(name), width(right)
	left := "  hail nano"
	if v := version(); v != "(devel)" && width(left)+len(v)+2+nw+rw <= e.cols {
		left += " " + v
	}
	if width(left)+1+nw+rw > e.cols {
		left = ""
	}
	lw := width(left)
	at := min((e.cols-nw)/2, e.cols-rw-nw)
	if lw > 0 {
		at = max(at, lw+1)
	}
	at = max(at, 0)
	s.put(0, 0, left, true)
	if right != "" && at+nw <= e.cols-rw {
		s.put(0, e.cols-rw, right, true)
	}
	s.put(0, at, name, true)
}

// hscroll returns the first column of a line whose cursor is at the
// column col. A line moves sideways when the cursor reaches the last
// column, by a page of the width of the screen less two columns.
func (e *editor) hscroll(col int) int {
	if e.cols < 3 {
		return col
	}
	if col < e.cols-1 {
		return 0
	}
	span := e.cols - 2
	return ((col-(e.cols-1))/span + 1) * span
}

// drawLine draws the line n on the row row, and returns the column of the
// cursor on the screen when the cursor is on the line.
func (e *editor) drawLine(row, n int) int {
	s := e.scr
	b, _ := e.t.Line(n)
	start, cursor := 0, -1
	if n == e.line {
		col := columnOf(b, e.o.tab, e.col)
		start = e.hscroll(col)
		cursor = col - start
	}
	lineOff := e.t.LineStart(n)
	lo, hi := -1, -1
	switch {
	case e.hl != nil:
		lo, hi = e.hl[0], e.hl[1]
	case e.mark >= 0:
		lo, hi = e.region()
	}
	more := false
	for _, g := range layout(b, e.o.tab, start+e.cols) {
		x := g.col - start
		if x+g.w <= 0 {
			continue
		}
		if x+g.w > e.cols {
			more = true
			break
		}
		rev := lineOff+g.off >= lo && lineOff+g.off < hi
		if x < 0 {
			// The start of a wide character or a tab is off the screen.
			for j := 0; j < x+g.w; j++ {
				s.putGlyph(row, j, glyph{s: " ", w: 1}, rev)
			}
			continue
		}
		s.putGlyph(row, x, g, rev)
	}
	if start > 0 {
		s.edge(row, 0, "<")
	}
	if more && e.cols > 0 {
		s.edge(row, e.cols-1, ">")
	}
	return cursor
}

// drawMessage draws the message msg on the status line, in reverse video
// between brackets, in the middle of the row.
func (e *editor) drawMessage(row int, msg string) {
	text := "[ " + msg + " ]"
	w := width(text)
	if w > e.cols {
		text = msg
		w = width(text)
	}
	e.scr.put(row, max((e.cols-w)/2, 0), text, true)
}

// drawKeys draws the two lines of help keys from the row row.
func (e *editor) drawKeys(row int, keys [2][]shortcut) {
	n := max(len(keys[0]), len(keys[1]))
	if n == 0 {
		return
	}
	per := min(n, max(e.cols/12, 1))
	w := e.cols / per
	for r := range 2 {
		for i, sc := range keys[r] {
			if i >= per {
				break
			}
			x := i * w
			end := e.scr.put(row+r, x, sc.key, true)
			label := sc.label
			room := x + w - end - 1
			if room <= 0 {
				continue
			}
			if width(label) > room {
				label = cutWidth(label, room)
			}
			e.scr.put(row+r, end+1, label, false)
		}
	}
}

// cutWidth returns the start of s that takes at most w columns.
func cutWidth(s string, w int) string {
	var b strings.Builder
	for _, g := range layout([]byte(s), 8, -1) {
		if g.col+g.w > w {
			break
		}
		b.WriteString(g.s)
	}
	return b.String()
}
