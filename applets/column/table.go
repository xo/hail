package column

import (
	"bufio"
	"cmp"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/width"
)

// tcolumn is one column of a table.
type tcolumn struct {
	name  string
	named bool

	hidden, right, trunc, wrap, noExtreme bool

	// width is the width of the column in the output, and min is the
	// width below which the layout does not shrink it.
	width, min int
	// cells holds the widths of the cells of the column, one for each
	// row. A row that has no cell for the column has one of width 0.
	cells []int
	// avg and dev are the mean and the standard deviation of cells.
	avg, dev float64
}

// table is the table of -t.
type table struct {
	c       *columnizer
	columns []*tcolumn
	// rows holds the cells of each line.
	rows [][]string
	// header is true when the names make a line of the output.
	header bool
	// namesRead is true when -K read its line of names, and hasNames when
	// that line named the columns.
	namesRead, hasNames bool
	// visible holds the columns to write, in their order.
	visible []*tcolumn
	// index maps each visible column to its index in a row.
	index map[*tcolumn]int
}

// newTable returns the table of the run of c.
func newTable(c *columnizer) *table {
	t := &table{c: c}
	if c.o.namesSet {
		for _, n := range strings.Split(c.o.names, ",") {
			if n != "" {
				t.columns = append(t.columns, &tcolumn{name: n, named: true})
			}
		}
	}
	return t
}

// split splits the line s into its cells, at most limit of them when limit
// is more than 0.
func (t *table) split(s string, limit int) []string {
	var cells []string
	if !t.c.o.inSepSet {
		// Runs of blanks split the words, and blanks at the ends do not
		// count.
		for {
			s = strings.TrimLeft(s, " \t")
			if s == "" {
				return cells
			}
			if limit > 0 && len(cells) == limit-1 {
				return append(cells, s)
			}
			i := strings.IndexAny(s, " \t")
			if i < 0 {
				return append(cells, s)
			}
			cells = append(cells, s[:i])
			s = s[i:]
		}
	}
	// Each separator splits, so two of them make an empty cell.
	for {
		if limit > 0 && len(cells) == limit-1 {
			return append(cells, s)
		}
		i, n := t.indexSep(s)
		if i < 0 {
			return append(cells, s)
		}
		cells = append(cells, s[:i])
		s = s[i+n:]
	}
}

// indexSep returns the index of the first separator in s, and its length,
// or -1.
func (t *table) indexSep(s string) (int, int) {
	if len(t.c.seps) == 0 {
		return -1, 0
	}
	for i, r := range s {
		if slices.Contains(t.c.seps, r) {
			return i, utf8.RuneLen(r)
		}
	}
	return -1, 0
}

// addLine adds the line s to the table.
func (t *table) addLine(s string) (applet.Result, bool) {
	o := t.c.o
	if o.headerAsColumns && !t.namesRead {
		// An empty line before the names of -K is a row. The names come
		// from the first line with words, split whole, without the limit
		// of -l. After an empty row, column of util-linux loses that line
		// and names no column.
		cells := t.split(s, 0)
		switch {
		case len(cells) == 0:
			t.rows = append(t.rows, nil)
			return applet.Result{}, true
		case len(t.rows) == 0:
			for _, n := range cells {
				t.columns = append(t.columns, &tcolumn{name: n, named: true})
			}
			t.namesRead, t.hasNames = true, true
			return applet.Result{}, true
		case !o.json:
			t.namesRead = true
			return applet.Result{}, true
		}
		t.namesRead = true
	}
	cells := t.split(s, o.limit)
	if len(cells) > len(t.columns) && o.json {
		// util-linux counts the line itself only when it has a column.
		n := len(t.rows) + 1
		if len(t.columns) > 0 {
			n++
		}
		t.c.inv.Errorf("line %d: for JSON the name of the column %d is required", n, len(t.columns)+1)
		return applet.Exit(1), false
	}
	for len(t.columns) < len(cells) {
		t.columns = append(t.columns, &tcolumn{})
	}
	t.rows = append(t.rows, cells)
	return applet.Result{}, true
}

// prepare applies the lists of columns of the options, and lays out the
// widths. ok is false when a list names a column that does not exist.
func (t *table) prepare() (applet.Result, bool) {
	o := t.c.o
	t.header = (o.namesSet || t.hasNames) && !o.noHeadings && !o.json
	for i, col := range t.columns {
		for _, cells := range t.rows {
			w := 0
			if i < len(cells) {
				w = textWidth(cells[i])
			}
			col.cells = append(col.cells, w)
		}
	}
	lists := []struct {
		list string
		set  func(*tcolumn)
	}{
		{o.hide, func(c *tcolumn) { c.hidden = true }},
		{o.right, func(c *tcolumn) { c.right = true }},
		{o.trunc, func(c *tcolumn) { c.trunc = true }},
		{o.noExtreme, func(c *tcolumn) { c.noExtreme = true }},
		{o.wrap, func(c *tcolumn) { c.wrap = true }},
	}
	for _, l := range lists {
		if l.list == "" {
			continue
		}
		if name, ok := t.apply(l.list, l.set); !ok {
			t.c.inv.Errorf("undefined column name '%s'", name)
			return applet.Exit(1), false
		}
	}
	if !o.noExtremeSet {
		if last := t.lastVisible(); last != nil {
			last.noExtreme = true
		}
	}
	order := slices.Clone(t.columns)
	if o.order != "" {
		var first []*tcolumn
		for _, name := range strings.Split(o.order, ",") {
			if name == "" {
				continue
			}
			col := t.lookup(name)
			if col == nil {
				t.c.inv.Errorf("undefined column name '%s'", name)
				return applet.Exit(1), false
			}
			if !slices.Contains(first, col) {
				first = append(first, col)
			}
		}
		order = first
		for _, col := range t.columns {
			if !slices.Contains(first, col) {
				order = append(order, col)
			}
		}
	}
	t.index = make(map[*tcolumn]int, len(t.columns))
	for i, col := range t.columns {
		t.index[col] = i
	}
	for _, col := range order {
		if !col.hidden {
			t.visible = append(t.visible, col)
		}
	}
	if !o.json {
		t.layout()
	}
	return applet.Result{}, true
}

// lastVisible returns the last column that is not hidden, or nil.
func (t *table) lastVisible() *tcolumn {
	for i := len(t.columns) - 1; i >= 0; i-- {
		if !t.columns[i].hidden {
			return t.columns[i]
		}
	}
	return nil
}

// lookup returns the column of the name or the number s, or nil.
func (t *table) lookup(s string) *tcolumn {
	for _, col := range t.columns {
		if col.named && col.name == s {
			return col
		}
	}
	if digits(s) {
		n, err := strconv.Atoi(s)
		if err == nil && n >= 1 && n <= len(t.columns) {
			return t.columns[n-1]
		}
	}
	return nil
}

// digits reports whether s is a run of decimal digits.
func digits(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}

// apply calls set for each column of the list. A list holds names and
// numbers of columns split by commas, ranges such as 1-3, 0 for every
// column, -1 for the last column that is not hidden, and - for the columns
// with no name. It returns the item that names no column, and false.
func (t *table) apply(list string, set func(*tcolumn)) (string, bool) {
	for _, item := range strings.Split(list, ",") {
		switch {
		case item == "":
		case item == "0":
			for _, col := range t.columns {
				set(col)
			}
		case item == "-1":
			if col := t.lastVisible(); col != nil {
				set(col)
			}
		case item == "-":
			for _, col := range t.columns {
				if !col.named {
					set(col)
				}
			}
		default:
			if col := t.lookup(item); col != nil {
				set(col)
				continue
			}
			lo, hi, ok := strings.Cut(item, "-")
			if !ok || !digits(lo) || !digits(hi) {
				return item, false
			}
			a, errA := strconv.Atoi(lo)
			b, errB := strconv.Atoi(hi)
			if errA != nil || errB != nil {
				return item, false
			}
			for n := max(a, 1); n <= min(b, len(t.columns)); n++ {
				set(t.columns[n-1])
			}
		}
	}
	return "", true
}

// separatorWidth returns the width of the separator of the output.
func (t *table) separatorWidth() int {
	return textWidth(t.c.o.outSep)
}

// reducible reports whether the layout can make the column col narrower
// than its text.
func (col *tcolumn) reducible() bool {
	return col.trunc || col.wrap || col.noExtreme
}

// stats sets avg and dev, as libsmartcols counts them: the deviation of
// a sample, and 0 for one row.
func (col *tcolumn) stats() {
	n := float64(len(col.cells))
	if n == 0 {
		return
	}
	sum := 0.0
	for _, w := range col.cells {
		sum += float64(w)
	}
	col.avg = sum / n
	if n < 2 {
		return
	}
	sq := 0.0
	for _, w := range col.cells {
		d := float64(w) - col.avg
		sq += d * d
	}
	col.dev = math.Sqrt(sq / (n - 1))
}

// extreme reports whether the widths of the cells of the column differ a
// lot: the deviation is more than the mean divided by 2.2, a limit found
// by runs of libsmartcols.
func (col *tcolumn) extreme() bool {
	return col.dev*2.2 > col.avg
}

// widest returns the width of the widest cell of the column.
func (col *tcolumn) widest() int {
	w := 0
	for _, c := range col.cells {
		w = max(w, c)
	}
	return w
}

// layout sets the width of each visible column, as libsmartcols does.
// When the table is wider than the output, it shrinks the columns that it
// can shrink in stages, until the table fits. It takes the columns in the
// order of their mean plus three deviations, from the largest. With -m, it
// widens every column in the same order to fill the output.
func (t *table) layout() {
	o := t.c.o
	if len(t.visible) == 0 {
		return
	}
	sep := t.separatorWidth()
	total := sep * (len(t.visible) - 1)
	for _, col := range t.visible {
		col.stats()
		col.width = col.widest()
		if o.wrapSep != "" && col.wrap {
			col.width = 0
			for _, cells := range t.rows {
				if k := t.index[col]; k < len(cells) {
					for part := range strings.SplitSeq(cells[k], o.wrapSep) {
						col.width = max(col.width, textWidth(part))
					}
				}
			}
		}
		col.min = 1
		if t.header {
			col.min = max(col.min, textWidth(col.name))
			col.width = max(col.width, textWidth(col.name))
		}
		if o.wrapSep != "" && col.wrap {
			col.min = max(col.min, col.width)
		}
		total += col.width
	}
	if o.termWidth <= 0 {
		return
	}
	order := slices.Clone(t.visible)
	slices.SortStableFunc(order, func(a, b *tcolumn) int {
		return cmp.Compare(a.avg+3*a.dev, b.avg+3*b.dev)
	})
	slices.Reverse(order)
	if total > o.termWidth {
		t.shrink(order, total)
		return
	}
	if o.maxout {
		for total < o.termWidth {
			for _, col := range order {
				if total == o.termWidth {
					break
				}
				col.width++
				total++
			}
		}
	}
}

// The last stage of shrink.
const lastStage = 6

// shrink makes the columns narrower until the table of the width total
// fits in the output, or no stage can shrink more. Each stage runs again
// while it shrinks a column:
//
//   - 0: the first column of the order, when it can shrink, to its mean
//     plus its deviation.
//   - 1: a column of -E whose cells differ a lot, to the same width.
//   - 2: a column of -E whose deviation is 1 or more, to the same width.
//   - 5: a column that can shrink and whose cells differ a lot, by 3 for
//     the first column of the order and by 1 for the others.
//   - 6: a column that can shrink, in the same steps.
//
// libsmartcols has stages 3 and 4 for the hints of width of a program,
// which column does not give.
func (t *table) shrink(order []*tcolumn, total int) {
	termWidth := t.c.o.termWidth
	// reduce makes the column col narrower by n, within the output and
	// above its least width.
	reduce := func(col *tcolumn, n int) {
		n = min(n, total-termWidth, col.width-col.min)
		if n > 0 {
			col.width -= n
			total -= n
		}
	}
	toMean := func(col *tcolumn) {
		reduce(col, col.width-int(col.avg+col.dev))
	}
	prev := total
	for stage := 0; stage <= lastStage && total > termWidth; {
		for nth, col := range order {
			if total <= termWidth {
				break
			}
			if col.widest() == 0 {
				continue
			}
			step := 1
			if nth == 0 {
				step = 3
			}
			switch {
			case stage == 0 && nth == 0 && col.reducible():
				toMean(col)
			case stage == 1 && col.noExtreme && col.extreme():
				toMean(col)
			case stage == 2 && col.noExtreme && col.dev >= 1:
				toMean(col)
			case stage == 5 && col.reducible() && col.extreme():
				reduce(col, step)
			case stage == 6 && col.reducible():
				reduce(col, step)
			}
		}
		if total == prev {
			stage++
		}
		prev = total
	}
}

// lines returns the lines of the cell s of the column col.
func (t *table) lines(col *tcolumn, s string) []string {
	switch {
	case col.wrap && t.c.o.wrapSep != "":
		return strings.Split(s, t.c.o.wrapSep)
	case col.wrap && textWidth(s) > col.width && col.width > 0:
		return wrapText(s, col.width)
	case col.trunc && textWidth(s) > col.width:
		return []string{truncate(s, col.width)}
	}
	return []string{s}
}

// wrapText splits s into parts of at most w columns. A character wider
// than w makes a part of its own.
func wrapText(s string, w int) []string {
	var parts []string
	start, pos := 0, 0
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		cw := max(width.Rune(r), 0)
		if r < utf8.RuneSelf && (r < 0x20 || r == 0x7f) {
			cw = 0
		}
		if pos+cw > w && i > start {
			parts = append(parts, s[start:i])
			start, pos = i, 0
		}
		pos += cw
		i += n
	}
	return append(parts, s[start:])
}

// truncate returns the start of s that takes at most w columns.
func truncate(s string, w int) string {
	pos := 0
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		cw := max(width.Rune(r), 0)
		if pos+cw > w {
			return s[:i]
		}
		pos += cw
		i += n
	}
	return s
}

// write writes the table.
func (t *table) write(out *bufio.Writer) {
	if len(t.visible) == 0 {
		n := len(t.rows)
		if t.header {
			n++
		}
		for range n {
			out.WriteByte('\n')
		}
		return
	}
	var names []string
	if t.header {
		names = make([]string, len(t.columns))
		for i, col := range t.columns {
			names[i] = col.name
		}
		t.writeRow(out, names, true)
	}
	height := 0
	if t.header && t.c.o.headerRepeat && t.c.inv.IsTerminal(1) {
		height = t.c.terminalHeight()
	}
	lines := 0
	for _, cells := range t.rows {
		if height > 0 && lines >= height {
			t.writeRow(out, names, true)
			lines = 0
		}
		lines += t.writeRow(out, cells, false)
	}
}

// writeRow writes one row of cells, on as many lines as its cells need,
// and returns the number of lines.
func (t *table) writeRow(out *bufio.Writer, cells []string, header bool) int {
	sep := t.c.o.outSep
	sepWidth := t.separatorWidth()
	parts := make([][]string, len(t.visible))
	n := 1
	for i, col := range t.visible {
		s := ""
		if k := t.index[col]; k < len(cells) {
			s = cells[k]
		}
		if header {
			parts[i] = []string{s}
		} else {
			parts[i] = t.lines(col, s)
		}
		n = max(n, len(parts[i]))
	}
	last := len(t.visible) - 1
	for line := range n {
		pos := 0
		for i, col := range t.visible {
			s := ""
			if line < len(parts[i]) {
				s = parts[i][line]
			}
			w := textWidth(s)
			pad := col.width - w
			// An empty cell takes its padding on its right, which the
			// last column leaves out.
			if col.right && len(parts[i]) == 1 && pad > 0 && s != "" {
				out.WriteString(strings.Repeat(" ", pad))
				pad = 0
			}
			out.WriteString(s)
			pos += col.width
			if i == last {
				switch {
				case !t.c.o.maxout:
				case pad > 0:
					out.WriteString(strings.Repeat(" ", pad))
				case pad < 0:
					// -m pads the line after text that runs past the
					// last column too.
					out.WriteByte('\n')
					out.WriteString(strings.Repeat(" ", pos))
				}
				break
			}
			if pad < 0 {
				// The text runs past the column: the rest of the row goes
				// on the next line, at its place.
				out.WriteByte('\n')
				out.WriteString(strings.Repeat(" ", pos+sepWidth))
			} else {
				out.WriteString(strings.Repeat(" ", pad))
				out.WriteString(sep)
			}
			pos += sepWidth
		}
		out.WriteByte('\n')
	}
	return n
}
