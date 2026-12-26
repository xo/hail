package btop

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/mattn/go-runewidth"
)

// attr is a set of the looks of a character beside its colors.
type attr uint8

const (
	bold attr = 1 << iota
	strike
)

// style is how a character looks.
type style struct {
	fg, bg color
	attr   attr
}

// cell is one place of the screen. A wide character has the rune 0 in the
// cell after it.
type cell struct {
	r  rune
	st style
}

// canvas is a screen in memory, on which btop draws a frame.
type canvas struct {
	w, h  int
	cells []cell
	base  style
	// zones holds the places that the mouse can click.
	zones []zone
}

// zone is a place of the screen that gives a key when the mouse clicks it.
type zone struct {
	x, y, w, h int
	key        string
}

// resize gives the canvas w columns and h rows, and clears it.
func (c *canvas) resize(w, h int) {
	c.w, c.h = w, h
	if n := w * h; cap(c.cells) >= n {
		c.cells = c.cells[:n]
	} else {
		c.cells = make([]cell, n)
	}
	c.clear()
}

// clear fills the canvas with blanks.
func (c *canvas) clear() {
	for i := range c.cells {
		c.cells[i] = cell{' ', c.base}
	}
	c.zones = c.zones[:0]
}

// set puts the character r, of one column, at the column x and the row y,
// both from 0. A place that is not on the canvas changes nothing.
func (c *canvas) set(x, y int, r rune, st style) {
	if x < 0 || y < 0 || x >= c.w || y >= c.h {
		return
	}
	i := y*c.w + x
	if c.cells[i].r == 0 && x > 0 {
		c.cells[i-1].r = ' '
	}
	if x+1 < c.w && c.cells[i+1].r == 0 {
		c.cells[i+1].r = ' '
	}
	if st.bg == 0 {
		st.bg = c.base.bg
	}
	c.cells[i] = cell{r, st}
}

// put writes the text s from the column x on, in at most w columns, and
// returns the column after it. The text can hold data, such as the name of a
// process, so put replaces each character that does not print (D82).
func (c *canvas) put(x, y, w int, s string, st style) int {
	end := x + w
	for _, r := range s {
		n := 1
		if r >= utf8.RuneSelf || r < ' ' || r == 0x7f {
			r, n = printable(r)
		}
		if x+n > end {
			break
		}
		c.set(x, y, r, st)
		if n == 2 && x >= 0 && x+1 < c.w && y >= 0 && y < c.h {
			c.set(x+1, y, ' ', st)
			c.cells[y*c.w+x+1].r = 0
		}
		x += n
	}
	return x
}

// printable returns the character that shows for r, and its columns. A
// control character, a mark with no width and a character that changes the
// direction of the text show as a dot.
func printable(r rune) (rune, int) {
	switch {
	case r >= 0x2500 && r < 0x2600 || r >= 0x2800 && r < 0x2900:
		// The lines, the blocks and the dots of the graphs.
		return r, 1
	case r == utf8.RuneError || !unicode.IsPrint(r):
		return '.', 1
	}
	cond := runewidth.Condition{StrictEmojiNeutral: true}
	if n := cond.RuneWidth(r); n > 0 {
		return r, n
	}
	return '.', 1
}

// width returns the columns that put uses for s.
func width(s string) int {
	n := 0
	for _, r := range s {
		if r < utf8.RuneSelf {
			n++
			continue
		}
		_, w := printable(r)
		n += w
	}
	return n
}

// zone says that a click in the place gives the key key.
func (c *canvas) zone(x, y, w, h int, key string) {
	c.zones = append(c.zones, zone{x, y, w, h, key})
}

// hit returns the key of the place that the mouse clicked. The last zone
// lies on top.
func (c *canvas) hit(x, y int) (string, bool) {
	for i := len(c.zones) - 1; i >= 0; i-- {
		if z := c.zones[i]; x >= z.x && x < z.x+z.w && y >= z.y && y < z.y+z.h {
			return z.key, true
		}
	}
	return "", false
}

// display sends the frames to the terminal, and only the cells that
// changed.
type display struct {
	// last holds the frame that the terminal shows, or nothing when btop
	// does not know what it shows.
	last []cell
	w, h int
	b    strings.Builder
}

// forget makes the next frame whole.
func (d *display) forget() {
	d.last = nil
}

// maxGap is how many cells that did not change the display sends again in
// place of a move of the cursor, which takes about as many bytes.
const maxGap = 4

// frame returns the bytes that turn the frame that the terminal shows into
// that of c. sync asks the terminal to show the change at once.
func (d *display) frame(c *canvas, sync bool) string {
	b := &d.b
	b.Reset()
	if sync {
		b.WriteString("\x1b[?2026h")
	}
	start := b.Len()
	whole := d.last == nil || d.w != c.w || d.h != c.h
	if whole {
		d.w, d.h = c.w, c.h
		d.last = make([]cell, len(c.cells))
		b.WriteString("\x1b[m\x1b[2J")
	}
	var now style
	known := whole
	for y := range c.h {
		// at is the column of the cursor in this row, or -1.
		at := -1
		row, old := c.cells[y*c.w:(y+1)*c.w], d.last[y*c.w:(y+1)*c.w]
		for x := 0; x < c.w; x++ {
			if row[x] == old[x] || row[x].r == 0 {
				continue
			}
			from := x
			if at >= 0 && x-at <= maxGap && same(row[at:x], now) {
				from = at
			} else if at != x {
				b.WriteString("\x1b[" + strconv.Itoa(y+1) + ";" + strconv.Itoa(x+1) + "H")
			}
			for ; from <= x; from++ {
				if !known || row[from].st != now {
					now, known = row[from].st, true
					now.write(b)
				}
				if row[from].r != 0 {
					b.WriteRune(row[from].r)
				}
			}
			at = x + 1
			if at < c.w && row[at].r == 0 {
				at++
			}
			if at == c.w {
				// The cursor waits at the edge of the window.
				at = -1
			}
		}
		copy(old, row)
	}
	if b.Len() == start {
		return ""
	}
	b.WriteString("\x1b[m")
	if sync {
		b.WriteString("\x1b[?2026l")
	}
	return b.String()
}

// same reports whether each cell of row has the style st.
func same(row []cell, st style) bool {
	for i := range row {
		if row[i].st != st {
			return false
		}
	}
	return true
}

// write writes the sequence that turns on the style st, and no other.
func (st style) write(b *strings.Builder) {
	b.WriteString("\x1b[0")
	if st.attr&bold != 0 {
		b.WriteString(";1")
	}
	if st.attr&strike != 0 {
		b.WriteString(";9")
	}
	if st.fg != 0 {
		b.WriteByte(';')
		st.fg.code(b, false)
	}
	if st.bg != 0 {
		b.WriteByte(';')
		st.bg.code(b, true)
	}
	b.WriteByte('m')
}
