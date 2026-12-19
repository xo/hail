package lsblk

import (
	"bufio"
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/width"
)

// maxDepth bounds the depth of the tree, for a system whose holders hold
// each other.
const maxDepth = 64

// writer writes the devices in the format of the flags.
type writer struct {
	inv  *applet.Invocation
	r    *reader
	o    *options
	cols []int
	// utf8 tells that the locale is of UTF-8, and art that the tree is
	// drawn with its characters.
	utf8, art bool
	out       *bufio.Writer
}

// row is one device in the output.
type row struct {
	d, parent *device
	depth     int
	// next tells, for each level from 1 to depth, whether the line of
	// that level has a sibling below it.
	next []bool
	kids []*row
	vals []string
}

// newWriter returns a writer of the columns cols.
func newWriter(inv *applet.Invocation, r *reader, cols []int) *writer {
	w := &writer{inv: inv, r: r, o: r.o, cols: cols, out: bufio.NewWriter(inv.Stdout)}
	w.utf8 = inv.LocaleUTF8("LC_CTYPE")
	w.art = w.utf8 && !w.o.ascii
	return w
}

// table reports whether the output is a table with padded columns.
func (w *writer) table() bool {
	return !w.o.raw && !w.o.pairs && !w.o.json
}

// tree reports whether the table draws the tree.
func (w *writer) tree() bool {
	return w.table() && !w.o.list
}

// write writes the devices roots and the devices below them.
func (w *writer) write(ctx context.Context, roots []*device) error {
	var rows []*row
	for i, d := range roots {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		rows = append(rows, w.build(d, nil, 0, []bool{i < len(roots)-1}))
	}
	switch {
	case w.o.list:
		rows = w.flatten(rows, true)
	case !w.o.raw && !w.o.pairs && !slices.Contains(w.cols, columnID("NAME")):
		// Without the column NAME there is no tree, and util-linux
		// writes each line of the tree, sorted.
		rows = w.flatten(rows, false)
	}
	switch {
	case w.o.json:
		w.writeJSON(rows)
	case w.o.pairs, w.o.raw:
		w.writeLines(rows)
	default:
		w.writeTable(rows)
	}
	return w.out.Flush()
}

// build returns the row of d below parent, with the rows of its children.
func (w *writer) build(d, parent *device, depth int, next []bool) *row {
	r := &row{d: d, parent: parent, depth: depth, next: next}
	r.vals = make([]string, len(w.cols))
	for i, id := range w.cols {
		r.vals[i] = w.value(d, parent, id)
	}
	if depth >= maxDepth {
		return r
	}
	kids := d.children()
	for i, k := range kids {
		r.kids = append(r.kids, w.build(k, d, depth+1, append(slices.Clip(next), i < len(kids)-1)))
	}
	return r
}

// flatten returns the rows of the tree rows as a list sorted by device
// number. With once, it keeps each device once, with the first parent that
// the tree gives it.
func (w *writer) flatten(rows []*row, once bool) []*row {
	var list []*row
	seen := make(map[*device]bool)
	for _, r := range all(rows) {
		if !once || !seen[r.d] {
			seen[r.d] = true
			list = append(list, r)
		}
	}
	slices.SortStableFunc(list, func(a, b *row) int {
		switch {
		case a.d.maj != b.d.maj:
			return cmpUint(a.d.maj, b.d.maj)
		}
		return cmpUint(a.d.min, b.d.min)
	})
	for _, r := range list {
		r.kids, r.depth = nil, 0
	}
	return list
}

// cmpUint compares a and b.
func cmpUint(a, b uint64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// all returns the rows of the tree rows in their order, each row before
// the rows below it.
func all(rows []*row) []*row {
	var list []*row
	var walk func([]*row)
	walk = func(rows []*row) {
		for _, r := range rows {
			list = append(list, r)
			walk(r.kids)
		}
	}
	walk(rows)
	return list
}

// heading returns the heading of the column id.
func (w *writer) heading(id int) string {
	if w.o.shell {
		return shellName(columns[id].name)
	}
	return columns[id].name
}

// treeColumn returns the index of the column that draws the tree, or -1.
func (w *writer) treeColumn() int {
	if !w.tree() {
		return -1
	}
	return slices.Index(w.cols, columnID("NAME"))
}

// The pieces of the tree, in UTF-8 and in ASCII.
var (
	utf8Art  = [4]string{"├─", "└─", "│ ", "  "}
	asciiArt = [4]string{"|-", "`-", "| ", "  "}
)

// branch returns the tree before the name of r.
func (w *writer) branch(r *row) string {
	art := asciiArt
	if w.art {
		art = utf8Art
	}
	var b strings.Builder
	for i := 1; i < r.depth; i++ {
		if r.next[i] {
			b.WriteString(art[2])
		} else {
			b.WriteString(art[3])
		}
	}
	if r.depth > 0 {
		if r.next[r.depth] {
			b.WriteString(art[0])
		} else {
			b.WriteString(art[1])
		}
	}
	return b.String()
}

// stem returns the tree on the lines of r below its first.
func (w *writer) stem(r *row) string {
	art := asciiArt
	if w.art {
		art = utf8Art
	}
	var b strings.Builder
	for i := 1; i <= r.depth; i++ {
		if r.next[i] {
			b.WriteString(art[2])
		} else {
			b.WriteString(art[3])
		}
	}
	if len(r.kids) > 0 {
		b.WriteString(art[2])
	}
	return b.String()
}

// cell is a value of the table, escaped, with its width.
type cell struct {
	text  string
	width int
}

// writeTable writes the rows as a table.
func (w *writer) writeTable(rows []*row) {
	list := all(rows)
	if len(list) == 0 {
		return
	}
	tc := w.treeColumn()
	// lines holds the lines of each row, and each line its cells.
	lines := make([][][]cell, len(list))
	widths := make([]int, len(w.cols))
	for i, r := range list {
		n := 1
		split := make([][]string, len(w.cols))
		for c, id := range w.cols {
			if columns[id].lines && r.vals[c] != "" {
				split[c] = strings.Split(r.vals[c], "\n")
			} else {
				split[c] = []string{r.vals[c]}
			}
			n = max(n, len(split[c]))
		}
		for l := 0; l < n; l++ {
			line := make([]cell, len(w.cols))
			for c := range w.cols {
				s := ""
				if l < len(split[c]) {
					s = split[c][l]
				}
				line[c] = w.encode(s)
				if c == tc {
					art := w.branch(r)
					if l > 0 {
						art = w.stem(r)
					}
					line[c].text = art + line[c].text
					line[c].width += utf8.RuneCountInString(art)
				}
				widths[c] = max(widths[c], line[c].width)
			}
			lines[i] = append(lines[i], line)
		}
	}
	for c, id := range w.cols {
		col := &columns[id]
		least := 1
		if !w.o.noHeadings {
			// util-linux measures the heading before -y renames it.
			least = max(least, w.displayWidth(col.name))
		}
		data := widths[c]
		switch {
		case data <= least:
			widths[c] = least
		case col.hint >= 1 && data < col.hint:
			widths[c] = col.hint
		}
		if data == 0 && w.o.noHeadings && widths[c] <= 1 {
			widths[c] = 0
		}
	}
	if !w.o.noHeadings {
		head := make([]cell, len(w.cols))
		for c, id := range w.cols {
			head[c] = w.encode(w.heading(id))
		}
		w.writeRow(head, widths)
	}
	for _, r := range lines {
		for _, line := range r {
			w.writeRow(line, widths)
		}
	}
}

// writeRow writes one line of the table.
func (w *writer) writeRow(line []cell, widths []int) {
	for c, id := range w.cols {
		if c > 0 {
			w.out.WriteByte(' ')
		}
		pad := max(0, widths[c]-line[c].width)
		switch {
		case c == len(w.cols)-1 && line[c].text == "":
		case columns[id].right:
			w.out.WriteString(strings.Repeat(" ", pad))
			w.out.WriteString(line[c].text)
		case c == len(w.cols)-1:
			w.out.WriteString(line[c].text)
		default:
			w.out.WriteString(line[c].text)
			w.out.WriteString(strings.Repeat(" ", pad))
		}
	}
	w.out.WriteByte('\n')
}

// encode escapes s for the table as libsmartcols does: a character that
// does not print, any byte past ASCII outside a locale of UTF-8, and a
// backslash before an x, as \xHH.
func (w *writer) encode(s string) cell {
	var b strings.Builder
	n := 0
	for i := 0; i < len(s); {
		r, size := rune(s[i]), 1
		if r >= utf8.RuneSelf && w.utf8 {
			r, size = utf8.DecodeRuneInString(s[i:])
		}
		cw := -1
		switch {
		case r == '\\' && i+1 < len(s) && s[i+1] == 'x':
			// A backslash before x would read as an escape.
		case r < utf8.RuneSelf || w.utf8 && r != utf8.RuneError:
			cw = width.Rune(r)
		}
		if cw < 0 {
			for j := 0; j < size; j++ {
				fmt.Fprintf(&b, `\x%02x`, s[i+j])
			}
			n += 4 * size
		} else {
			b.WriteString(s[i : i+size])
			n += cw
		}
		i += size
	}
	return cell{text: b.String(), width: n}
}

// displayWidth returns the width of s in the table.
func (w *writer) displayWidth(s string) int {
	return w.encode(s).width
}

// writeLines writes the rows as raw lines, or as NAME="VALUE" pairs.
func (w *writer) writeLines(rows []*row) {
	list := all(rows)
	if w.o.raw && !w.o.noHeadings && len(list) > 0 {
		for c, id := range w.cols {
			if c > 0 {
				w.out.WriteByte(' ')
			}
			w.out.WriteString(rawEscape(w.heading(id)))
		}
		w.out.WriteByte('\n')
	}
	for _, r := range list {
		for c, id := range w.cols {
			if c > 0 {
				w.out.WriteByte(' ')
			}
			if w.o.pairs {
				w.out.WriteString(w.heading(id))
				w.out.WriteString(`="`)
				w.out.WriteString(pairEscape(r.vals[c]))
				w.out.WriteByte('"')
				continue
			}
			w.out.WriteString(rawEscape(r.vals[c]))
		}
		w.out.WriteByte('\n')
	}
}

// rawEscape escapes s for a raw line: a blank, a backslash and a byte that
// does not print as \xHH.
func rawEscape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == ' ' || c == '\t' || c == '\\' || c < 0x20 || c >= 0x7f {
			fmt.Fprintf(&b, `\x%02x`, c)
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}

// pairEscape escapes s for the value of a pair: the characters that a
// shell reads in double quotes and a byte that does not print as \xHH.
func pairEscape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '"' || c == '\\' || c == '`' || c == '$' || c < 0x20 || c >= 0x7f {
			fmt.Fprintf(&b, `\x%02x`, c)
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}

// writeJSON writes the rows as JSON, with the rows below each row in its
// children.
func (w *writer) writeJSON(rows []*row) {
	w.out.WriteString("{\n   \"blockdevices\": [\n")
	if len(rows) == 0 {
		w.out.WriteString("\n")
	}
	w.jsonRows(rows, 6)
	w.out.WriteString("   ]\n}\n")
}

// jsonRows writes rows as objects whose braces are at the column indent.
func (w *writer) jsonRows(rows []*row, indent int) {
	pad := strings.Repeat(" ", indent)
	inner := pad + "   "
	for i, r := range rows {
		if i == 0 {
			w.out.WriteString(pad + "{\n")
		}
		for c, id := range w.cols {
			key := strings.ToLower(w.heading(id))
			w.out.WriteString(inner)
			w.out.WriteString(jsonString(key))
			w.out.WriteString(": ")
			w.jsonValue(&columns[id], r.vals[c], inner)
			if c < len(w.cols)-1 || len(r.kids) > 0 {
				w.out.WriteByte(',')
			}
			w.out.WriteByte('\n')
		}
		if len(r.kids) > 0 {
			w.out.WriteString(inner + "\"children\": [\n")
			w.jsonRows(r.kids, indent+6)
			w.out.WriteString(inner + "]\n")
		}
		if i < len(rows)-1 {
			w.out.WriteString(pad + "},{\n")
		} else {
			w.out.WriteString(pad + "}\n")
		}
	}
}

// jsonValue writes the value v of the column col, whose key is at indent.
func (w *writer) jsonValue(col *column, v, indent string) {
	switch {
	case col.lines:
		if v == "" {
			w.out.WriteString("[]")
			return
		}
		var items []string
		for _, s := range strings.Split(v, "\n") {
			items = append(items, jsonString(s))
		}
		w.out.WriteString("[\n" + indent + "    " + strings.Join(items, ", ") + "\n" + indent + "]")
	case col.kind == kindBool:
		if v == "" || v[0] == '0' || v[0] == 'N' || v[0] == 'n' {
			w.out.WriteString("false")
		} else {
			w.out.WriteString("true")
		}
	case v == "":
		w.out.WriteString("null")
	case col.kind == kindNumber, col.kind == kindSize && w.o.bytes:
		w.out.WriteString(v)
	default:
		w.out.WriteString(jsonString(v))
	}
}

// jsonString returns s as a string of JSON, as libsmartcols escapes it.
func jsonString(s string) string {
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
