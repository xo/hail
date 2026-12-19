package column

import (
	"bufio"
	"strings"
)

// tab is the distance between the tab stops of a terminal.
const tab = 8

// fill writes the entries in columns, down the columns first, or across
// the rows first with -x, as the column of 4.3BSD does. Each column is as
// wide as the widest entry, rounded up to the next tab stop, or with -S
// plus that many spaces.
func (c *columnizer) fill(out *bufio.Writer) {
	widths := make([]int, len(c.entries))
	maxWidth := 0
	for i, e := range c.entries {
		widths[i] = textWidth(e)
		maxWidth = max(maxWidth, widths[i])
	}
	if c.o.spacesSet {
		maxWidth += c.o.spaces
	} else {
		maxWidth = (maxWidth + tab) &^ (tab - 1)
	}
	if maxWidth <= 0 || maxWidth >= c.o.termWidth {
		for _, e := range c.entries {
			out.WriteString(e)
			out.WriteByte('\n')
		}
		return
	}
	cols := c.o.termWidth / maxWidth
	if c.o.fillRows {
		c.fillAcross(out, widths, maxWidth, cols)
		return
	}
	n := len(c.entries)
	rows := n / cols
	if n%cols != 0 {
		rows++
	}
	for row := range rows {
		end, pos := maxWidth, 0
		for i := row; ; {
			out.WriteString(c.entries[i])
			pos += widths[i]
			if i += rows; i >= n {
				break
			}
			pos = c.pad(out, pos, end)
			end += maxWidth
		}
		out.WriteByte('\n')
	}
}

// fillAcross writes the entries across the rows first, for -x.
func (c *columnizer) fillAcross(out *bufio.Writer, widths []int, maxWidth, cols int) {
	end, pos, col := maxWidth, 0, 0
	for i, e := range c.entries {
		out.WriteString(e)
		pos += widths[i]
		if i == len(c.entries)-1 {
			break
		}
		if col++; col == cols {
			out.WriteByte('\n')
			end, pos, col = maxWidth, 0, 0
			continue
		}
		pos = c.pad(out, pos, end)
		end += maxWidth
	}
	// A last row that takes no column ends with no newline, as in the
	// column of 4.3BSD.
	if pos > 0 {
		out.WriteByte('\n')
	}
}

// pad moves from the column pos to the column end, the start of the next
// column, with tabs, or with spaces for -S, and returns the new column.
func (c *columnizer) pad(out *bufio.Writer, pos, end int) int {
	if c.o.spacesSet {
		if end > pos {
			out.WriteString(strings.Repeat(" ", end-pos))
		}
		return max(pos, end)
	}
	for next := (pos + tab) &^ (tab - 1); next <= end; next = (pos + tab) &^ (tab - 1) {
		out.WriteByte('\t')
		pos = next
	}
	return pos
}
