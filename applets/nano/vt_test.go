package nano

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// vt is a model of the terminal for the tests. It reads the output of the
// editor into a grid of cells, with the sequences that the editor writes
// on a terminal of the family of the VT100: the moves of the cursor, the
// erase to the end of a line, the clear of the screen, reverse video, the
// cursor on and off, and the alternate screen.
type vt struct {
	rows, cols int
	cells      [][]vtCell
	row, col   int
	rev        bool
	// alt is true on the alternate screen, and shown while the cursor
	// shows.
	alt, shown bool
	// paste and keypad are true while bracketed paste and the mode of
	// the keypad are on.
	paste, keypad bool
	// wrap is true after a write to the last column.
	wrap bool
	// fed counts the bytes of the output that the model read.
	fed int
}

// vtCell is one cell of the model. The second cell of a wide character
// holds "".
type vtCell struct {
	s   string
	rev bool
}

// newVT returns a model of rows rows and cols columns.
func newVT(rows, cols int) *vt {
	v := &vt{rows: rows, cols: cols, shown: true}
	v.reset()
	return v
}

// reset fills the screen with blank cells.
func (v *vt) reset() {
	v.cells = make([][]vtCell, v.rows)
	for i := range v.cells {
		v.cells[i] = make([]vtCell, v.cols)
		for j := range v.cells[i] {
			v.cells[i][j] = vtCell{s: " "}
		}
	}
}

// feed reads the part of the output out that the model did not read yet.
func (v *vt) feed(out string) {
	s := out[min(v.fed, len(out)):]
	v.fed = len(out)
	for len(s) > 0 {
		if s[0] == 0x1b {
			n := v.escape(s)
			if n == 0 {
				// a sequence that the model does not know
				n = 1
			}
			s = s[n:]
			continue
		}
		r, n := utf8.DecodeRuneInString(s)
		s = s[n:]
		switch r {
		case '\r':
			v.col = 0
		case '\n':
			v.row = min(v.row+1, v.rows-1)
		case '\b':
			v.col = max(v.col-1, 0)
		case '\a':
		default:
			v.print(r)
		}
	}
}

// print writes the character r at the cursor.
func (v *vt) print(r rune) {
	w := runeWidth(r)
	if w == 0 {
		// A combining mark joins the cell before, or the last cell after
		// a write there.
		col := v.col - 1
		if v.wrap {
			col = v.col
		}
		if col >= 0 && v.row < v.rows {
			c := &v.cells[v.row][col]
			if c.s == "" && col > 0 {
				c = &v.cells[v.row][col-1]
			}
			c.s += string(r)
		}
		return
	}
	v.wrap = false
	if v.row >= v.rows || v.col+w > v.cols {
		return
	}
	v.cells[v.row][v.col] = vtCell{s: string(r), rev: v.rev}
	if w == 2 {
		v.cells[v.row][v.col+1] = vtCell{s: "", rev: v.rev}
	}
	if v.col+w >= v.cols {
		// The cursor stays on the last column, and the terminal wraps
		// before the next character.
		v.col, v.wrap = v.cols-1, true
		return
	}
	v.col += w
}

// escape reads the escape sequence at the start of s, and returns its
// length, or 0 when the model does not know it.
func (v *vt) escape(s string) int {
	if len(s) < 2 {
		return 0
	}
	switch s[1] {
	case '=':
		return 2
	case '>':
		return 2
	case '[':
	default:
		return 0
	}
	i := 2
	for i < len(s) && (s[i] >= '0' && s[i] <= '9' || s[i] == ';' || s[i] == '?') {
		i++
	}
	if i >= len(s) {
		return 0
	}
	params, final := s[2:i], s[i]
	switch {
	case final == 'H':
		row, col := 1, 1
		if params != "" {
			a, b, _ := strings.Cut(params, ";")
			row, _ = strconv.Atoi(a)
			col, _ = strconv.Atoi(b)
		}
		v.row, v.col, v.wrap = max(row-1, 0), max(col-1, 0), false
	case final == 'K':
		for j := v.col; j < v.cols && v.row < v.rows; j++ {
			v.cells[v.row][j] = vtCell{s: " "}
		}
	case final == 'J' && params == "2":
		v.reset()
	case final == 'm':
		v.rev = params == "7"
	case final == 'h' || final == 'l':
		on := final == 'h'
		for p := range strings.SplitSeq(params, ";") {
			switch p {
			case "?1049":
				v.alt = on
				v.reset()
			case "?25":
				v.shown = on
			case "?2004":
				v.paste = on
			case "?1":
				v.keypad = on
			}
		}
	}
	return i + 1
}

// line returns the text of the row i, without the spaces at its end.
func (v *vt) line(i int) string {
	var b strings.Builder
	for _, c := range v.cells[i] {
		b.WriteString(c.s)
	}
	return strings.TrimRight(b.String(), " ")
}

// revAt reports whether the cell at the row i and the column j is in
// reverse video.
func (v *vt) revAt(i, j int) bool {
	return v.cells[i][j].rev
}

// String returns every row of the screen, one per line.
func (v *vt) String() string {
	var b strings.Builder
	for i := range v.rows {
		b.WriteString(v.line(i))
		b.WriteByte('\n')
	}
	return b.String()
}
