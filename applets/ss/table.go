package ss

import (
	"bufio"
	"strings"
	"unicode/utf8"
)

// column is a column of the output.
type column struct {
	title string
	// delim comes before each cell.
	delim string
	// right says that the text of a cell is at its right side.
	right bool
	// port says that a cell starts with its delimiter.
	port bool
}

// width returns the width of the cell s without its delimiter.
func (c *column) width(s string) int {
	n := utf8.RuneCountInString(s)
	if c.port {
		n--
	}
	return n
}

// fixed returns the width of what is always beside a cell: its delimiter. The
// delimiter of a port counts for the address before it, which is at the right
// side of its column.
func (c *column) fixed() int {
	n := len(c.delim)
	if c.right {
		n++
	}
	return n
}

// table holds the rows of the output. A row has a cell for each column, and
// its last cell, which has no title, holds the rest of the text.
type table struct {
	columns []column
	rows    [][]string
}

// header adds the row of the titles.
func (t *table) header() {
	row := make([]string, 0, len(t.columns)+1)
	for _, c := range t.columns {
		row = append(row, c.title)
	}
	t.rows = append(t.rows, append(row, ""))
}

// widths returns the width of each column. The last cell of the last row does
// not count, as in the reference.
func (t *table) widths() []int {
	w := make([]int, len(t.columns)+1)
	for i, row := range t.rows {
		for c, s := range row {
			if i == len(t.rows)-1 && c == len(row)-1 {
				continue
			}
			w[c] = max(w[c], t.cellWidth(c, s))
		}
	}
	return w
}

// cellWidth returns the width of the cell s of the column c.
func (t *table) cellWidth(c int, s string) int {
	if c < len(t.columns) {
		return t.columns[c].width(s)
	}
	return utf8.RuneCountInString(s)
}

// fixed returns the width of what is always beside a cell of the column c.
func (t *table) fixed(c int) int {
	if c < len(t.columns) {
		return t.columns[c].fixed()
	}
	return 0
}

// write writes the table. With a width of 0, each column is as wide as its
// widest cell, and the last column with a title has no spaces after it. With
// the width of a screen, the columns that fit in one line of the screen share
// the space that is left there.
func (t *table) write(out *bufio.Writer, screen int) {
	widths := t.widths()
	last := len(t.columns)
	// before and after hold the spaces that a column gets on a screen.
	extra := make([]int, len(widths))
	if screen > 0 {
		for i := range widths {
			widths[i] = min(widths[i], max(0, screen-t.fixed(i)))
		}
		t.spread(widths, extra, screen)
	} else {
		widths[last-1] = 0
	}
	for _, row := range t.rows {
		for c, s := range row {
			pad := max(0, widths[c]+extra[c]-t.cellWidth(c, s))
			if c < last {
				_, _ = out.WriteString(t.columns[c].delim)
				if t.columns[c].right {
					writeSpaces(out, pad)
					pad = 0
				}
			}
			_, _ = out.WriteString(s)
			writeSpaces(out, pad)
		}
		_ = out.WriteByte('\n')
	}
}

// spread gives each column its part of the space that is left in its line of
// the screen. A column that does not fit in the line starts the next one. The
// last columns of a line get what does not divide.
func (t *table) spread(widths, extra []int, screen int) {
	size := func(c int) int { return widths[c] + t.fixed(c) }
	for start := 0; start < len(widths); {
		end, used := start, 0
		for end < len(widths) && (end == start || used+size(end) <= screen) {
			used += size(end)
			end++
		}
		// A column without a text gets no space.
		n := 0
		for c := start; c < end; c++ {
			if size(c) > 0 {
				n++
			}
		}
		if free := screen - used; n > 0 && free > 0 {
			i := 0
			for c := start; c < end; c++ {
				if size(c) == 0 {
					continue
				}
				extra[c] = free / n
				if i >= n-free%n {
					extra[c]++
				}
				i++
			}
		}
		start = end
	}
}

// writeSpaces writes n spaces.
func writeSpaces(out *bufio.Writer, n int) {
	for ; n > 0; n -= 64 {
		_, _ = out.WriteString(strings.Repeat(" ", min(n, 64)))
	}
}
