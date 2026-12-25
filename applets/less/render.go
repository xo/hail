package less

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/xo/hail/applets/internal/width"
)

// attr is a set of the attributes of a piece of a line on the screen.
type attr uint8

// The attributes.
const (
	attrBold attr = 1 << iota
	attrUnder
	// attrStand marks a character that less shows in its own way, such as
	// ^A for the byte 1, and the mark of a cut line.
	attrStand
	// attrHilite marks a match of the search.
	attrHilite
)

// piece is one character of a line as less shows it.
type piece struct {
	// off is the offset of the character in the line.
	off int
	// text is what the terminal gets, and width the count of columns that
	// it takes. A tab has the text "\t", and takes the columns up to the
	// next tab stop.
	text  string
	width int
	attr  attr
}

// lineMode holds the options that change how a line looks.
type lineMode struct {
	// raw is 0, 'r' for -r or 'R' for -R.
	raw  byte
	utf8 bool
	tabs []int
}

// pieces splits the line line, without its newline, into the characters
// that less shows.
func (m *lineMode) pieces(line []byte) []piece {
	var ps []piece
	for i := 0; i < len(line); {
		c := line[i]
		switch {
		case c == '\t' && m.raw != 'r':
			ps = append(ps, piece{off: i, text: "\t"})
			i++
		case c == '\r' && i == len(line)-1 && m.raw != 'r':
			// The carriage return of a line that ends in CR LF does not
			// show.
			i++
		case c == 0x1b && m.raw == 'R':
			if n := sgrLen(line[i:]); n > 0 {
				ps = append(ps, piece{off: i, text: string(line[i : i+n])})
				i += n
				continue
			}
			ps = append(ps, piece{off: i, text: "ESC", width: 3, attr: attrStand})
			i++
		case m.raw == 'r' && (c < 0x20 || c == 0x7f):
			ps = append(ps, piece{off: i, text: string(line[i : i+1])})
			i++
		default:
			r, n := m.char(line[i:])
			if n == 0 {
				// A byte that is not a character.
				t := fmt.Sprintf("<%02X>", c)
				if m.raw == 'r' {
					ps = append(ps, piece{off: i, text: string(line[i : i+1]), width: 1})
				} else {
					ps = append(ps, piece{off: i, text: t, width: len(t), attr: attrStand})
				}
				i++
				continue
			}
			p := m.show(i, r, line[i:i+n])
			// An overstrike: a character, a backspace and a character.
			if i+n < len(line) && line[i+n] == '\b' && i+n+1 < len(line) {
				r2, n2 := m.char(line[i+n+1:])
				if n2 > 0 && r2 >= ' ' {
					switch {
					case r == r2:
						p.attr |= attrBold
					case r == '_':
						p = m.show(i, r2, line[i+n+1:i+n+1+n2])
						p.attr |= attrUnder
					case r2 == '_':
						p.attr |= attrUnder
					default:
						ps = append(ps, p)
						i += n
						continue
					}
					ps = append(ps, p)
					i += n + 1 + n2
					continue
				}
			}
			ps = append(ps, p)
			i += n
		}
	}
	return ps
}

// char returns the character at the start of b and its length, or a length
// of 0 for a byte that is not a character: a byte of 0x80 or above in the
// C locale, or a byte that does not start a valid sequence of UTF-8.
func (m *lineMode) char(b []byte) (rune, int) {
	if b[0] < 0x80 {
		return rune(b[0]), 1
	}
	if !m.utf8 {
		return 0, 0
	}
	r, n := utf8.DecodeRune(b)
	if r == utf8.RuneError && n <= 1 {
		return 0, 0
	}
	return r, n
}

// show returns the piece of the character r at the offset off, whose bytes
// are b.
func (m *lineMode) show(off int, r rune, b []byte) piece {
	switch {
	case r == 0x1b:
		return piece{off: off, text: "ESC", width: 3, attr: attrStand}
	case r < 0x20:
		return piece{off: off, text: "^" + string(rune(r+'@')), width: 2, attr: attrStand}
	case r == 0x7f:
		return piece{off: off, text: "^?", width: 2, attr: attrStand}
	}
	w := 1
	if r >= 0x80 {
		w = width.Rune(r)
	}
	if w < 0 {
		t := fmt.Sprintf("<U+%04X>", r)
		return piece{off: off, text: t, width: len(t), attr: attrStand}
	}
	return piece{off: off, text: string(b), width: w}
}

// printable returns the text s, such as the name of a file in the prompt, with
// each control character as a line shows it, so that a name cannot send a
// sequence to the terminal.
func (m *lineMode) printable(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		r, n := m.char([]byte(s[i:]))
		if n == 0 {
			fmt.Fprintf(&b, "<%02X>", s[i])
			i++
			continue
		}
		b.WriteString(m.show(0, r, []byte(s[i:i+n])).text)
		i += n
	}
	return b.String()
}

// sgrLen returns the length of the sequence of the colors at the start of
// b, ESC [ digits and semicolons m, or 0.
func sgrLen(b []byte) int {
	if len(b) < 3 || b[0] != 0x1b || b[1] != '[' {
		return 0
	}
	for i := 2; i < len(b); i++ {
		switch c := b[i]; {
		case c == 'm':
			return i + 1
		case c >= '0' && c <= '9' || c == ';':
		default:
			return 0
		}
	}
	return 0
}

// nextStop returns the column of the tab stop after the column col.
func (m *lineMode) nextStop(col int) int {
	tabs := m.tabs
	if len(tabs) == 0 {
		tabs = []int{8}
	}
	if len(tabs) == 1 {
		return (col/tabs[0] + 1) * tabs[0]
	}
	for _, t := range tabs {
		if t > col {
			return t
		}
	}
	// After the last stop, the stops go on at the step of the last two.
	last, step := tabs[len(tabs)-1], tabs[len(tabs)-1]-tabs[len(tabs)-2]
	if step <= 0 {
		return col + 1
	}
	return last + ((col-last)/step+1)*step
}

// row is one line of the screen: a whole line of the input, or a part of a
// long one.
type row struct {
	// start is the offset in the line of the first character of the row.
	start  int
	pieces []piece
	// more says that the line goes on in the next row, and full that the
	// row takes the whole width of the screen.
	more, full bool
}

// layout splits the characters ps of a line into the rows of a screen of
// width columns. With chop it keeps one row and marks a line that it cut
// with a > in standout. shift columns at the left of the line do not show.
func (m *lineMode) layout(ps []piece, width int, chop bool, shift int) []row {
	width = max(width, 1)
	var rows []row
	cur := row{}
	col := 0
	// logical counts the columns of the line, with the ones that the
	// shift hides.
	logical := 0
	for i := 0; i < len(ps); i++ {
		p := ps[i]
		w := p.width
		if p.text == "\t" {
			w = m.nextStop(logical) - logical
		}
		if logical < shift {
			// The piece is left of the screen, or straddles its edge.
			logical += w
			if logical > shift && p.text == "\t" {
				p.width = logical - shift
				p.text = strings.Repeat(" ", p.width)
				cur.pieces = append(cur.pieces, p)
				col += p.width
			}
			continue
		}
		if p.text == "\t" {
			p.width = w
			p.text = strings.Repeat(" ", w)
		}
		if col+w > width && w > 0 {
			if chop {
				cur.pieces = cutTo(cur.pieces, width-1)
				cur.pieces = append(cur.pieces, piece{off: p.off, text: ">", width: 1, attr: attrStand})
				cur.full = true
				return append(rows, cur)
			}
			cur.more, cur.full = true, col == width
			rows = append(rows, cur)
			cur = row{start: p.off}
			col = 0
		}
		cur.pieces = append(cur.pieces, p)
		col += w
		logical += w
	}
	cur.full = col == width
	return append(rows, cur)
}

// cutTo drops the pieces at the end of ps until they take at most n
// columns.
func cutTo(ps []piece, n int) []piece {
	col := 0
	for i, p := range ps {
		if col+p.width > n {
			return ps[:i]
		}
		col += p.width
	}
	return ps
}

// plain returns the text of the line that a search reads: the line without
// its overstrikes and, with -R, without its sequences of colors. idx maps
// each byte of the text to its offset in the line.
func (m *lineMode) plain(line []byte) (text []byte, idx []int) {
	for i := 0; i < len(line); {
		if m.raw == 'R' {
			if n := sgrLen(line[i:]); n > 0 {
				i += n
				continue
			}
		}
		if line[i] == '\b' && len(text) > 0 && i+1 < len(line) {
			// Drop the character before the backspace, and keep the one
			// after it, unless it is the underscore of an underline.
			last := idx[len(idx)-1]
			_, n := m.char(line[last:])
			if n == 0 {
				n = 1
			}
			r2, n2 := m.char(line[i+1:])
			if n2 == 0 {
				n2 = 1
			}
			if r2 == '_' {
				i += 1 + n2
				continue
			}
			text = text[:len(text)-n]
			idx = idx[:len(idx)-n]
			for k := range n2 {
				text = append(text, line[i+1+k])
				idx = append(idx, i+1+k)
			}
			i += 1 + n2
			continue
		}
		text = append(text, line[i])
		idx = append(idx, i)
		i++
	}
	return text, idx
}
