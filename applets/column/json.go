package column

import (
	"bufio"
	"fmt"
	"strings"
)

// writeJSON writes the table as JSON, as libsmartcols does: an object that
// holds one array, named by -n, of one object for each row. A key is the
// name of a column in lower case, and an empty cell is null.
func (t *table) writeJSON(out *bufio.Writer) {
	out.WriteString("{\n   ")
	writeString(out, t.c.o.tableName, false)
	out.WriteString(": [\n")
	for i, cells := range t.rows {
		if i > 0 {
			out.WriteString(",")
		} else {
			out.WriteString("      ")
		}
		out.WriteString("{\n")
		for j, col := range t.visible {
			out.WriteString("         ")
			writeString(out, col.name, true)
			out.WriteString(": ")
			s := ""
			if k := t.index[col]; k < len(cells) {
				s = cells[k]
			}
			if s == "" {
				out.WriteString("null")
			} else {
				writeString(out, s, false)
			}
			if j < len(t.visible)-1 {
				out.WriteByte(',')
			}
			out.WriteByte('\n')
		}
		out.WriteString("      }")
	}
	out.WriteString("\n   ]\n}\n")
}

// writeString writes s as a string of JSON. With lower, it writes the
// letters of ASCII in lower case.
func writeString(out *bufio.Writer, s string, lower bool) {
	if lower {
		s = strings.Map(func(r rune) rune {
			if r >= 'A' && r <= 'Z' {
				return r + 'a' - 'A'
			}
			return r
		}, s)
	}
	out.WriteByte('"')
	for i := range len(s) {
		switch c := s[i]; c {
		case '"', '\\':
			out.WriteByte('\\')
			out.WriteByte(c)
		case '\b':
			out.WriteString(`\b`)
		case '\f':
			out.WriteString(`\f`)
		case '\n':
			out.WriteString(`\n`)
		case '\r':
			out.WriteString(`\r`)
		case '\t':
			out.WriteString(`\t`)
		default:
			if c < 0x20 {
				fmt.Fprintf(out, `\u%04x`, c)
			} else {
				out.WriteByte(c)
			}
		}
	}
	out.WriteByte('"')
}
