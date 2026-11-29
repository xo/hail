//go:build linux

package main

// This file keeps a model of the screen of a terminal, for the tests on a
// pseudo-terminal. It reads the bytes that hail writes, as a terminal of
// the family of xterm does, and keeps the characters and the cursor. It
// drops the colors and the other attributes. It knows the sequences that
// rline writes, and skips any other.

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// The size of the screen of the tests.
const (
	screenRows = 24
	screenCols = 80
)

// screen is the model of a terminal screen.
type screen struct {
	cells    [screenRows][screenCols]rune
	row, col int
	// wrap is true when the last character went to the last column, so
	// that the next one starts a new line, as in xterm.
	wrap bool
	// savedRow and savedCol are where ESC 7 saved the cursor.
	savedRow, savedCol int
	// pending holds the bytes of a sequence or a character that is not
	// complete yet.
	pending []byte
}

// newScreen returns an empty screen.
func newScreen() *screen {
	s := &screen{}
	for r := range s.cells {
		s.clearRow(r, 0, screenCols)
	}
	return s
}

// clearRow blanks the columns from to of row r.
func (s *screen) clearRow(r, from, to int) {
	for c := max(from, 0); c < min(to, screenCols); c++ {
		s.cells[r][c] = ' '
	}
}

// Write reads the bytes p, and returns the answers that a terminal would
// write back, such as the position of the cursor.
func (s *screen) Write(p []byte) []string {
	data := append(s.pending, p...)
	s.pending = nil
	var replies []string
	for len(data) > 0 {
		n, reply, ok := s.step(data)
		if !ok {
			s.pending = append([]byte(nil), data...)
			break
		}
		if reply != "" {
			replies = append(replies, reply)
		}
		data = data[n:]
	}
	return replies
}

// step reads one character or one sequence from data. It returns how many
// bytes it read, an answer to send back, and false when data ends before
// the sequence does.
func (s *screen) step(data []byte) (int, string, bool) {
	c := data[0]
	switch {
	case c == 0x1b:
		return s.escape(data)
	case c == '\r':
		s.col, s.wrap = 0, false
	case c == '\n':
		s.lineFeed()
	case c == '\b':
		if s.col > 0 {
			s.col--
		}
		s.wrap = false
	case c == '\t':
		s.col = min((s.col/8+1)*8, screenCols-1)
	case c < 0x20 || c == 0x7f:
		// The bell and other controls draw nothing.
	default:
		r, n := utf8.DecodeRune(data)
		if r == utf8.RuneError && n == 1 && !utf8.FullRune(data) {
			return 0, "", false
		}
		s.put(r)
		return n, "", true
	}
	return 1, "", true
}

// put draws the character r at the cursor.
func (s *screen) put(r rune) {
	if s.wrap {
		s.col = 0
		s.lineFeed()
	}
	s.cells[s.row][s.col] = r
	if s.col == screenCols-1 {
		s.wrap = true
		return
	}
	s.col++
}

// lineFeed moves the cursor down a row, and scrolls at the bottom.
func (s *screen) lineFeed() {
	s.wrap = false
	if s.row < screenRows-1 {
		s.row++
		return
	}
	copy(s.cells[:], s.cells[1:])
	s.clearRow(screenRows-1, 0, screenCols)
}

// escape reads a sequence that starts with ESC.
func (s *screen) escape(data []byte) (int, string, bool) {
	if len(data) < 2 {
		return 0, "", false
	}
	switch data[1] {
	case '[':
		return s.csi(data)
	case ']', 'P', '_', '^':
		// OSC, DCS, APC and PM end with BEL or with ESC \.
		for i := 2; i < len(data); i++ {
			if data[i] == 0x07 {
				return i + 1, "", true
			}
			if data[i] == 0x1b && i+1 < len(data) && data[i+1] == '\\' {
				return i + 2, "", true
			}
		}
		return 0, "", false
	case '(', ')', '*', '+', '#', '%':
		if len(data) < 3 {
			return 0, "", false
		}
		return 3, "", true
	case '7':
		s.savedRow, s.savedCol = s.row, s.col
	case '8':
		s.row, s.col, s.wrap = s.savedRow, s.savedCol, false
	case 'M':
		if s.row > 0 {
			s.row--
		}
	}
	return 2, "", true
}

// csi reads a control sequence, ESC [ params final.
func (s *screen) csi(data []byte) (int, string, bool) {
	i := 2
	for i < len(data) && (data[i] < 0x40 || data[i] > 0x7e) {
		i++
	}
	if i >= len(data) {
		return 0, "", false
	}
	params, final := string(data[2:i]), data[i]
	n := i + 1
	if strings.HasPrefix(params, "?") || strings.HasPrefix(params, ">") || strings.HasPrefix(params, "=") {
		// Private modes, such as bracketed paste, change nothing here.
		return n, "", true
	}
	args := parseParams(params)
	arg := func(k, def int) int {
		if k < len(args) && args[k] > 0 {
			return args[k]
		}
		return def
	}
	reply := ""
	switch final {
	case 'A':
		s.row = max(s.row-arg(0, 1), 0)
	case 'B':
		s.row = min(s.row+arg(0, 1), screenRows-1)
	case 'C':
		s.col = min(s.col+arg(0, 1), screenCols-1)
	case 'D':
		s.col = max(s.col-arg(0, 1), 0)
	case 'E':
		s.row, s.col = min(s.row+arg(0, 1), screenRows-1), 0
	case 'F':
		s.row, s.col = max(s.row-arg(0, 1), 0), 0
	case 'G':
		s.col = min(arg(0, 1), screenCols) - 1
	case 'H', 'f':
		s.row, s.col = min(arg(0, 1), screenRows)-1, min(arg(1, 1), screenCols)-1
	case 'K':
		switch arg(0, 0) {
		case 0:
			s.clearRow(s.row, s.col, screenCols)
		case 1:
			s.clearRow(s.row, 0, s.col+1)
		default:
			s.clearRow(s.row, 0, screenCols)
		}
	case 'J':
		switch arg(0, 0) {
		case 0:
			s.clearRow(s.row, s.col, screenCols)
			for r := s.row + 1; r < screenRows; r++ {
				s.clearRow(r, 0, screenCols)
			}
		case 1:
			for r := 0; r < s.row; r++ {
				s.clearRow(r, 0, screenCols)
			}
			s.clearRow(s.row, 0, s.col+1)
		default:
			for r := range s.cells {
				s.clearRow(r, 0, screenCols)
			}
		}
	case 'P':
		k := min(arg(0, 1), screenCols-s.col)
		copy(s.cells[s.row][s.col:], s.cells[s.row][s.col+k:])
		s.clearRow(s.row, screenCols-k, screenCols)
	case '@':
		k := min(arg(0, 1), screenCols-s.col)
		copy(s.cells[s.row][s.col+k:], s.cells[s.row][s.col:screenCols-k])
		s.clearRow(s.row, s.col, s.col+k)
	case 'X':
		s.clearRow(s.row, s.col, s.col+arg(0, 1))
	case 'n':
		if arg(0, 0) == 6 {
			reply = fmt.Sprintf("\x1b[%d;%dR", s.row+1, s.col+1)
		}
	case 'c':
		reply = "\x1b[?1;2c"
	case 's':
		s.savedRow, s.savedCol = s.row, s.col
	case 'u':
		s.row, s.col = s.savedRow, s.savedCol
	}
	if final != 'm' && final != 'n' && final != 'c' {
		s.wrap = false
	}
	return n, reply, true
}

// parseParams reads the numbers of a control sequence, such as "1;5".
func parseParams(params string) []int {
	if params == "" {
		return nil
	}
	parts := strings.Split(params, ";")
	out := make([]int, len(parts))
	for i, p := range parts {
		out[i], _ = strconv.Atoi(p)
	}
	return out
}

// String gives the rows of the screen, without the spaces at their ends
// and without the empty rows at the bottom, and then the cursor.
func (s *screen) String() string {
	rows := make([]string, screenRows)
	last := 0
	for r := range s.cells {
		rows[r] = strings.TrimRight(string(s.cells[r][:]), " ")
		if rows[r] != "" || r == s.row {
			last = r
		}
	}
	return strings.Join(rows[:last+1], "\n") + fmt.Sprintf("\n(cursor at row %d, column %d)", s.row+1, s.col+1)
}
