// Package smartcols writes tables as the library libsmartcols of util-linux
// writes them, for lsblk, lscpu, lsmem, lsns and others: as aligned columns, as
// raw lines, as pairs and as JSON, with the escapes of the library. It also has
// the expressions that select the rows of a table.
package smartcols

import (
	"bufio"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/xo/hail/applets/internal/hyperlink"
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
	// Array is a list of strings with a newline between them, which JSON
	// writes as an array.
	Array
	// Float is a number with a fraction.
	Float
	// Numbers is a list as Array, of numbers.
	Numbers
)

// Column is a column of a [Table].
type Column struct {
	Name  string
	Kind  Kind
	Right bool
	// Note is a text that a terminal can show for the heading. It is
	// written when it is not empty, except in a raw line.
	Note string
	// Hint is the width that the column gets when its values are wider than
	// its heading and narrower than Hint, or when a terminal has room.
	Hint int
	// Cut says that a narrow terminal cuts the values of the column.
	Cut bool
	// Split says that a newline in a value starts a new line in the cell.
	Split bool
	// Branch says that the column shows the place of a row in the tree.
	Branch bool
}

// Row is a line of a [Table], with a value for each column.
type Row struct {
	Cells []string
	Kids  []*Row
	// Color, when it is not empty, is the escape sequence that starts the
	// color of the lines of the row in aligned columns.
	Color string
	// Links, when it is not nil, holds the start of a link of the terminal for
	// each cell, or "" for a cell without one. Only aligned columns have links.
	Links []string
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

// TreeForm says how a table shows the place of a row in the tree.
type TreeForm int

// The forms of a tree: two blanks for each level, and only in aligned
// columns, or lines of characters of ASCII or of UTF-8.
const (
	Indent TreeForm = iota
	ASCIITree
	UTF8Tree
)

// art holds the pieces of a tree: the branch of a row with a row of its level
// below it, that of the last row, and the same two for a level above it.
var art = map[TreeForm][4]string{
	Indent:    {"  ", "  ", "  ", "  "},
	ASCIITree: {"|-", "`-", "| ", "  "},
	UTF8Tree:  {"├─", "└─", "│ ", "  "},
}

// Table is a table, whose rows can have rows below them.
type Table struct {
	// Name is the key that holds the rows in JSON.
	Name    string
	Columns []Column
	Rows    []*Row
	// NoHeadings leaves out the line of headings.
	NoHeadings bool
	// Shell writes each name as [ShellName] gives it. The names keep the
	// widths that they had, as in the reference.
	Shell bool
	// UTF8 says that the locale is of UTF-8.
	UTF8 bool
	// Tree is the form of the tree.
	Tree TreeForm
	// Wrap, when it is not 0, is the width of the terminal, and the last
	// column goes on in the next line where it is wider.
	Wrap int
	// Width, when it is not 0, is the width of the terminal, and the columns
	// with a Hint or with Cut fit the table to it.
	Width int
}

// line is a row with its place in the tree.
type line struct {
	row *Row
	// branch is the tree before the first line of the row, and stem that
	// before the lines after it.
	branch, stem string
}

// ShellName returns the name of a column as a variable of the shell: FSUSE% is
// FSUSE_PCT, and MAJ:MIN is MAJ_MIN.
func ShellName(name string) string {
	return strings.NewReplacer("%", "_PCT", ":", "_", "-", "_", ".", "_").Replace(name)
}

// name returns the name of the column i that t writes.
func (t *Table) name(i int) string {
	if t.Shell {
		return ShellName(t.Columns[i].Name)
	}
	return t.Columns[i].Name
}

// lines returns the rows of t, each before the rows below it.
func (t *Table) lines() []line {
	form := art[t.Tree]
	var list []line
	var walk func(rows []*Row, above string, top bool)
	walk = func(rows []*Row, above string, top bool) {
		for i, r := range rows {
			l := line{row: r, branch: above, stem: above}
			if !top {
				last := i == len(rows)-1
				l.branch += form[pick(last)]
				l.stem += form[2+pick(last)]
			}
			below := l.stem
			if len(r.Kids) > 0 {
				l.stem += form[2]
			}
			list = append(list, l)
			walk(r.Kids, below, false)
		}
	}
	walk(t.Rows, "", true)
	return list
}

// pick returns 1 when b is true, and 0 otherwise.
func pick(b bool) int {
	if b {
		return 1
	}
	return 0
}

// cell is an escaped value of a table, with its width.
type cell struct {
	text  string
	width int
}

// cells returns the lines of l, each with a cell for every column.
func (t *Table) cells(l line) [][]cell {
	parts := make([][]string, len(t.Columns))
	n := 1
	for i, c := range t.Columns {
		parts[i] = []string{l.row.Cells[i]}
		if c.Split {
			parts[i] = strings.Split(l.row.Cells[i], "\n")
		}
		n = max(n, len(parts[i]))
	}
	rows := make([][]cell, n)
	for k := range rows {
		rows[k] = make([]cell, len(t.Columns))
		for i, col := range t.Columns {
			var c cell
			if k < len(parts[i]) {
				c.text, c.width = Encode(parts[i][k], t.UTF8)
			}
			if col.Branch {
				tree := l.branch
				if k > 0 {
					tree = l.stem
				}
				c.text = tree + c.text
				c.width += utf8.RuneCountInString(tree)
			}
			rows[k][i] = c
		}
	}
	return rows
}

// WriteTable writes t as aligned columns. It writes nothing for a table with
// no rows.
func (t *Table) WriteTable(w *bufio.Writer) {
	list := t.lines()
	if len(list) == 0 || len(t.Columns) == 0 {
		return
	}
	head := make([]cell, len(t.Columns))
	least := make([]int, len(t.Columns))
	if !t.NoHeadings {
		for i, c := range t.Columns {
			_, least[i] = Encode(c.Name, t.UTF8)
			head[i].text, head[i].width = Encode(t.name(i), t.UTF8)
			head[i].text = note(head[i].text, c.Note)
		}
	}
	rows := make([][][]cell, len(list))
	widths := make([]int, len(t.Columns))
	for k, l := range list {
		rows[k] = t.cells(l)
		for _, cells := range rows[k] {
			for i, c := range cells {
				widths[i] = max(widths[i], c.width)
			}
		}
	}
	t.fit(widths, least)
	if !t.NoHeadings {
		t.writeLine(w, head, widths)
		w.WriteByte('\n')
	}
	for k, l := range list {
		for _, cells := range rows[k] {
			for i, c := range cells {
				cells[i] = c.cut(widths[i])
				if l.row.Links != nil && l.row.Links[i] != "" {
					cells[i].text = l.row.Links[i] + cells[i].text + hyperlink.End
				}
			}
			w.WriteString(l.row.Color)
			t.writeLine(w, cells, widths)
			if l.row.Color != "" {
				w.WriteString("\x1b[0m")
			}
			w.WriteByte('\n')
		}
	}
}

// writeLine writes cells in columns of the widths widths, without the end of
// the line.
func (t *Table) writeLine(w *bufio.Writer, cells []cell, widths []int) {
	last := len(widths) - 1
	before := 0
	for _, n := range widths[:last] {
		before += n + 1
	}
	for i, c := range cells {
		pad := strings.Repeat(" ", max(0, widths[i]-c.width))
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
}

// fit changes widths, which holds the widths of the values, to those of the
// columns. least holds the widths of the headings.
func (t *Table) fit(widths, least []int) {
	room := t.Width - len(widths) + 1
	for i, c := range t.Columns {
		switch {
		case widths[i] == 0 && least[i] == 0:
		case widths[i] <= max(1, least[i]):
			widths[i] = max(1, least[i])
		default:
			widths[i] = max(widths[i], c.Hint)
		}
		room -= widths[i]
	}
	if t.Width == 0 {
		return
	}
	// Each round starts at the last column and gives a column one blank.
	for grown := true; grown && room > 0; {
		grown = false
		for i := len(widths) - 1; i >= 0 && room > 0; i-- {
			if widths[i] < t.Columns[i].Hint {
				widths[i]++
				room--
				grown = true
			}
		}
	}
	for i := len(widths) - 1; i >= 0 && room < 0; i-- {
		if t.Columns[i].Cut {
			n := min(-room, widths[i]-max(1, least[i]))
			widths[i] -= max(n, 0)
			room += max(n, 0)
		}
	}
}

// cut returns c with no more than n columns.
func (c cell) cut(n int) cell {
	if c.width <= n {
		return c
	}
	used := 0
	for i, r := range c.text {
		size := max(0, width.Rune(r))
		if used+size > n {
			return cell{c.text[:i], used}
		}
		used += size
	}
	return cell{c.text, used}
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

// WriteRaw writes t as lines whose values have one blank between them. A tree
// of lines is a part of its column.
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
		write(len(t.Columns), t.name)
	}
	for _, l := range list {
		write(len(t.Columns), func(i int) string {
			if t.Columns[i].Branch && t.Tree != Indent {
				return l.branch + l.row.Cells[i]
			}
			return l.row.Cells[i]
		})
	}
}

// WritePairs writes t as lines of pairs NAME="VALUE", without the tree.
func (t *Table) WritePairs(w *bufio.Writer) {
	for _, l := range t.lines() {
		for i := range t.Columns {
			if i > 0 {
				w.WriteByte(' ')
			}
			w.WriteString(t.name(i) + `="` + Pair(l.row.Cells[i]) + `"`)
		}
		w.WriteByte('\n')
	}
}

// FormOf returns the layout of JSON that s, the value of the variable
// LIBSMARTCOLS_JSON, names.
func FormOf(s string) JSONForm {
	switch s {
	case "compact":
		return Compact
	case "lines":
		return Lines
	}
	return Pretty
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
		w.WriteString(JSONString(strings.ToLower(t.name(i))) + ":" + t.jsonValue(i, r.Cells[i], ""))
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
			w.WriteString(inner + JSONString(strings.ToLower(t.name(c))) + ": " + t.jsonValue(c, r.Cells[c], inner))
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

// jsonValue returns the value s of the column i as JSON. An array starts a
// line of its own for its values when indent is not empty.
func (t *Table) jsonValue(i int, s, indent string) string {
	switch t.Columns[i].Kind {
	case Array, Numbers:
		if s == "" {
			return "[]"
		}
		var list []string
		for v := range strings.SplitSeq(s, "\n") {
			if t.Columns[i].Kind == Array || !number(v) {
				v = JSONString(v)
			}
			list = append(list, v)
		}
		if indent == "" {
			return "[" + strings.Join(list, ",") + "]"
		}
		return "[\n" + indent + "    " + strings.Join(list, ", ") + "\n" + indent + "]"
	case Bool:
		if s == "" || strings.IndexByte("0Nn", s[0]) >= 0 {
			return "false"
		}
		return "true"
	case Number, Float:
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
