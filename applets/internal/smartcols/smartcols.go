// Package smartcols writes tables as the library libsmartcols of util-linux
// writes them, for lsblk and lscpu: as aligned columns, as raw lines and as
// JSON, with the escapes of the library.
package smartcols

import (
	"bufio"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/xo/hail/applets/internal/width"
)

// Encode escapes s for a table, and returns its width. A character that does
// not print, a byte past ASCII outside a locale of UTF-8, and a backslash
// before an x become \xHH.
func Encode(s string, isUTF8 bool) (string, int) {
	var b strings.Builder
	n := 0
	for i := 0; i < len(s); {
		text, size, w := next(s[i:], isUTF8)
		b.WriteString(text)
		n += w
		i += size
	}
	return b.String(), n
}

// next returns the first character of s escaped, its size in s and its width.
func next(s string, isUTF8 bool) (text string, size, w int) {
	r, size := rune(s[0]), 1
	if r >= utf8.RuneSelf && isUTF8 {
		r, size = utf8.DecodeRuneInString(s)
	}
	w = -1
	switch {
	case r == '\\' && len(s) > 1 && s[1] == 'x':
		// A backslash before x would read as an escape.
	case r < utf8.RuneSelf || isUTF8 && r != utf8.RuneError:
		w = width.Rune(r)
	}
	if w >= 0 {
		return s[:size], size, w
	}
	var b strings.Builder
	for i := range size {
		fmt.Fprintf(&b, `\x%02x`, s[i])
	}
	return b.String(), size, 4 * size
}

// Raw escapes s for a raw line: a blank, a backslash and a byte that does
// not print become \xHH.
func Raw(s string) string {
	return escape(s, " \t\\")
}

// Pair escapes s for the value of NAME="VALUE": the characters that a shell
// reads in double quotes and a byte that does not print become \xHH.
func Pair(s string) string {
	return escape(s, "\"\\`$")
}

// escape writes the bytes of s that do not print, and those in set, as \xHH.
func escape(s, set string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if c := s[i]; c < 0x20 || c >= 0x7f || strings.IndexByte(set, c) >= 0 {
			fmt.Fprintf(&b, `\x%02x`, c)
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}

// JSONString returns s as a string of JSON.
func JSONString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '"', '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if c < 0x20 {
				fmt.Fprintf(&b, `\u%04x`, c)
			} else {
				b.WriteByte(c)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

// Kind is the type of the data of a column, which decides how JSON writes a
// value.
type Kind int

// The kinds of data. A number is written as it is, and a value of Bool that
// is empty or starts with 0, N or n is false.
const (
	String Kind = iota
	Number
	Bool
)

// Column is a column of a [Table].
type Column struct {
	Name  string
	Kind  Kind
	Right bool
	// Note is a text that a terminal can show for the heading. It is
	// written when it is not empty, except in a raw line.
	Note string
}

// Row is a line of a [Table], with a value for each column. The value of the
// first column of a row in Kids is indented by two blanks for each level.
type Row struct {
	Cells []string
	Kids  []*Row
}

// JSONForm is a layout of JSON.
type JSONForm int

// The layouts of JSON: on many lines, a line for each row in an array, and
// each row as a value of its own.
const (
	Pretty JSONForm = iota
	Compact
	Lines
)

// Table is a table. Its rows have no more than a few levels.
type Table struct {
	// Name is the key that holds the rows in JSON.
	Name    string
	Columns []Column
	Rows    []*Row
	// NoHeadings leaves out the line of headings.
	NoHeadings bool
	// UTF8 says that the locale is of UTF-8.
	UTF8 bool
	// Wrap, when it is not 0, is the width of the terminal, and the last
	// column goes on in the next line where it is wider.
	Wrap int
}

// line is a row with the depth of its place in the tree.
type line struct {
	row   *Row
	depth int
}

// lines returns the rows of t, each before the rows below it.
func (t *Table) lines() []line {
	var list []line
	var walk func(rows []*Row, depth int)
	walk = func(rows []*Row, depth int) {
		for _, r := range rows {
			list = append(list, line{r, depth})
			walk(r.Kids, depth+1)
		}
	}
	walk(t.Rows, 0)
	return list
}

// WriteTable writes t as aligned columns. It writes nothing for a table with
// no rows.
func (t *Table) WriteTable(w *bufio.Writer) {
	type cell struct {
		text  string
		width int
	}
	list := t.lines()
	if len(list) == 0 {
		return
	}
	widths := make([]int, len(t.Columns))
	rows := make([][]cell, 0, len(list)+1)
	add := func(cells []cell) {
		for i, c := range cells {
			widths[i] = max(widths[i], c.width)
		}
		rows = append(rows, cells)
	}
	if !t.NoHeadings {
		head := make([]cell, len(t.Columns))
		for i, c := range t.Columns {
			head[i].text, head[i].width = Encode(c.Name, t.UTF8)
			head[i].text = note(head[i].text, c.Note)
		}
		add(head)
	}
	for _, l := range list {
		cells := make([]cell, len(t.Columns))
		for i := range cells {
			cells[i].text, cells[i].width = Encode(l.row.Cells[i], t.UTF8)
		}
		if l.depth > 0 {
			cells[0].text = strings.Repeat("  ", l.depth) + cells[0].text
			cells[0].width += 2 * l.depth
		}
		add(cells)
	}
	last := len(t.Columns) - 1
	before := 0
	for _, n := range widths[:last] {
		before += n + 1
	}
	for _, cells := range rows {
		for i, c := range cells {
			pad := strings.Repeat(" ", widths[i]-c.width)
			switch {
			case i == last && c.text == "":
			case t.Columns[i].Right:
				w.WriteString(pad + c.text)
			case i == last && t.Wrap > 0:
				t.wrap(w, c.text, before)
			case i == last:
				w.WriteString(c.text)
			default:
				w.WriteString(c.text + pad)
			}
			if i < last {
				w.WriteByte(' ')
			}
		}
		w.WriteByte('\n')
	}
}

// wrap writes the text s, which starts in the column before, on lines that
// end at the width t.Wrap. A line holds one character at least.
func (t *Table) wrap(w *bufio.Writer, s string, before int) {
	room := max(1, t.Wrap-before)
	used := 0
	for len(s) > 0 {
		r, size := utf8.DecodeRuneInString(s)
		n := max(0, width.Rune(r))
		if used > 0 && used+n > room {
			w.WriteString("\n" + strings.Repeat(" ", before))
			used = 0
		}
		w.WriteString(s[:size])
		used += n
		s = s[size:]
	}
}

// note returns text with a note, as a link of the terminal that has a title
// and no address.
func note(text, note string) string {
	if note == "" {
		return text
	}
	return "\x1b]8;;" + note + "\x1b\\" + text + "\x1b]8;;\x1b\\"
}

// WriteRaw writes t as lines whose values have one blank between them.
func (t *Table) WriteRaw(w *bufio.Writer) {
	list := t.lines()
	if len(list) == 0 {
		return
	}
	write := func(n int, value func(i int) string) {
		for i := range n {
			if i > 0 {
				w.WriteByte(' ')
			}
			w.WriteString(Raw(value(i)))
		}
		w.WriteByte('\n')
	}
	if !t.NoHeadings {
		write(len(t.Columns), func(i int) string { return t.Columns[i].Name })
	}
	for _, l := range list {
		write(len(t.Columns), func(i int) string { return l.row.Cells[i] })
	}
}

// WriteJSON writes t as JSON. The names of the columns are the keys, in lower
// case, and the rows below a row are in its key children.
func (t *Table) WriteJSON(w *bufio.Writer, form JSONForm) {
	switch form {
	case Lines:
		for _, r := range t.Rows {
			t.compact(w, r)
			w.WriteByte('\n')
		}
	case Compact:
		w.WriteString("{" + JSONString(t.Name) + ":[\n")
		for i, r := range t.Rows {
			t.compact(w, r)
			if i < len(t.Rows)-1 {
				w.WriteByte(',')
			}
			w.WriteByte('\n')
		}
		w.WriteString("]}\n")
	default:
		w.WriteString("{\n   " + JSONString(t.Name) + ": [\n")
		if len(t.Rows) == 0 {
			w.WriteByte('\n')
		}
		t.pretty(w, t.Rows, 6)
		w.WriteString("   ]\n}\n")
	}
}

// compact writes the row r on one line.
func (t *Table) compact(w *bufio.Writer, r *Row) {
	w.WriteByte('{')
	for i := range t.Columns {
		if i > 0 {
			w.WriteByte(',')
		}
		w.WriteString(JSONString(strings.ToLower(t.Columns[i].Name)) + ":" + t.jsonValue(i, r.Cells[i]))
	}
	if len(r.Kids) > 0 {
		w.WriteString(`,"children":[`)
		for i, k := range r.Kids {
			if i > 0 {
				w.WriteByte(',')
			}
			t.compact(w, k)
		}
		w.WriteByte(']')
	}
	w.WriteByte('}')
}

// pretty writes rows as objects whose braces are at the column indent.
func (t *Table) pretty(w *bufio.Writer, rows []*Row, indent int) {
	pad := strings.Repeat(" ", indent)
	inner := pad + "   "
	for i, r := range rows {
		if i == 0 {
			w.WriteString(pad + "{\n")
		}
		for c := range t.Columns {
			w.WriteString(inner + JSONString(strings.ToLower(t.Columns[c].Name)) + ": " + t.jsonValue(c, r.Cells[c]))
			if c < len(t.Columns)-1 || len(r.Kids) > 0 {
				w.WriteByte(',')
			}
			w.WriteByte('\n')
		}
		if len(r.Kids) > 0 {
			w.WriteString(inner + "\"children\": [\n")
			t.pretty(w, r.Kids, indent+6)
			w.WriteString(inner + "]\n")
		}
		if i < len(rows)-1 {
			w.WriteString(pad + "},{\n")
		} else {
			w.WriteString(pad + "}\n")
		}
	}
}

// jsonValue returns the value s of the column i as JSON.
func (t *Table) jsonValue(i int, s string) string {
	switch t.Columns[i].Kind {
	case Bool:
		if s == "" || strings.IndexByte("0Nn", s[0]) >= 0 {
			return "false"
		}
		return "true"
	case Number:
		if number(s) {
			return s
		}
	}
	if s == "" {
		return "null"
	}
	return JSONString(s)
}

// number reports whether s is a decimal number that JSON takes as it is.
func number(s string) bool {
	whole, frac, dot := strings.Cut(strings.TrimPrefix(s, "-"), ".")
	digits := func(s string) bool {
		return s != "" && strings.Trim(s, "0123456789") == ""
	}
	return digits(whole) && (!dot || digits(frac))
}
