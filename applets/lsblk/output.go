package lsblk

import (
	"bufio"
	"cmp"
	"context"
	"fmt"
	"slices"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/smartcols"
	"github.com/xo/hail/applets/internal/termcolors"
	"github.com/xo/hail/internal/numeric"
)

// maxDepth bounds the depth of the tree, for a system whose holders hold
// each other.
const maxDepth = 64

// highlight is the color of the lines of --highlight.
const highlight = "\x1b[31m"

// writer writes the devices in the format of the flags.
type writer struct {
	inv  *applet.Invocation
	r    *reader
	o    *options
	cols []int
	out  *bufio.Writer
	// numbers gives the decimal sign of the sizes. It is a point in JSON.
	numbers numeric.Locale
}

// row is one device in the output.
type row struct {
	d, parent *device
	kids      []*row
}

// filterError is the error of a filter that cannot compare the values of a
// device.
type filterError struct{ err error }

// Error returns the message.
func (e *filterError) Error() string {
	return "failed to apply filter: " + applet.ErrorText(e.err)
}

// newWriter returns a writer of the columns cols.
func newWriter(inv *applet.Invocation, r *reader, cols []int) *writer {
	w := &writer{inv: inv, r: r, o: r.o, cols: cols, out: bufio.NewWriter(inv.Stdout)}
	if !r.o.json {
		w.numbers = inv.Numbers()
	}
	return w
}

// table reports whether the output is a table with padded columns.
func (w *writer) table() bool {
	return !w.o.raw && !w.o.pairs && !w.o.json
}

// bind finds the columns of the filters. It writes a message and returns false
// when one names no column. The reference looks at --highlight only when it
// can color a line.
func (o *options) bind(inv *applet.Invocation) bool {
	if !termcolors.Enabled(inv, "lsblk", termcolors.Auto) {
		o.highlight = nil
	}
	for _, f := range append([]*smartcols.Filter{o.filter, o.highlight}, o.counters...) {
		if f != nil && !f.Bind(findColumn, inv.Errorf) {
			return false
		}
	}
	return true
}

// findColumn returns the number of the column name and the type of its values
// for a filter. A size is a number of bytes.
func findColumn(name string) (int, smartcols.Kind, bool) {
	id := columnID(name)
	if id < 0 {
		return 0, smartcols.String, false
	}
	return id, columns[id].dataKind(true), true
}

// cell returns the function that gives a filter the values of r.
func (w *writer) cell(r *row) func(id int) string {
	return func(id int) string { return w.value(r.d, r.parent, id, true) }
}

// write writes the devices roots and the devices below them.
func (w *writer) write(ctx context.Context, roots []*device) error {
	var rows []*row
	for _, d := range roots {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		rows = append(rows, w.build(d, nil, 0))
	}
	switch {
	case w.o.list, w.o.filter != nil && !w.o.raw && !w.o.pairs:
		rows = sorted(once(all(rows)))
	case !w.o.raw && !w.o.pairs && !slices.Contains(w.cols, columnID("NAME")):
		// Without the column NAME there is no tree, and util-linux
		// writes each line of the tree, sorted.
		rows = sorted(all(rows))
	}
	if w.o.filter != nil {
		var err error
		if rows, err = w.filter(ctx, rows); err != nil {
			return err
		}
		rows = sorted(rows)
	}
	t := &smartcols.Table{
		Name: "blockdevices", Rows: w.rows(rows), NoHeadings: w.o.noHeadings, Shell: w.o.shell,
		UTF8: w.inv.LocaleUTF8(applet.LCCtype), Tree: smartcols.ASCIITree,
	}
	if t.UTF8 && !w.o.ascii {
		t.Tree = smartcols.UTF8Tree
	}
	tree := w.table() && !w.o.list
	for _, id := range w.cols {
		c := columns[id]
		col := smartcols.Column{Name: c.name, Kind: c.dataKind(w.o.bytes), Right: c.right, Hint: c.hint, Split: c.lines}
		if tree && c.name == "NAME" {
			col.Branch = true
			tree = false
		}
		t.Columns = append(t.Columns, col)
	}
	switch {
	case w.o.json:
		t.WriteJSON(w.out, smartcols.FormOf(w.inv.Env.Get("LIBSMARTCOLS_JSON")))
	case w.o.pairs:
		t.WritePairs(w.out)
	case w.o.raw:
		t.WriteRaw(w.out)
	default:
		t.WriteTable(w.out)
	}
	w.summary(once(all(rows)))
	return w.out.Flush()
}

// build returns the row of d below parent, with the rows of its children.
func (w *writer) build(d, parent *device, depth int) *row {
	r := &row{d: d, parent: parent}
	if depth < maxDepth {
		for _, k := range d.children() {
			r.kids = append(r.kids, w.build(k, d, depth+1))
		}
	}
	return r
}

// filter returns the rows of the tree rows that the filter of -Q takes. The
// rows below a row that it drops move to the top.
func (w *writer) filter(ctx context.Context, rows []*row) ([]*row, error) {
	var top []*row
	var walk func(rows []*row, to *[]*row) error
	walk = func(rows []*row, to *[]*row) error {
		for _, r := range rows {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			ok, err := w.o.filter.Match(w.cell(r))
			if err != nil {
				return &filterError{err}
			}
			kids := &top
			if ok {
				kept := &row{d: r.d, parent: r.parent}
				*to = append(*to, kept)
				kids = &kept.kids
			}
			if err := walk(r.kids, kids); err != nil {
				return err
			}
		}
		return nil
	}
	err := walk(rows, &top)
	return top, err
}

// rows returns the lines of the table for list.
func (w *writer) rows(list []*row) []*smartcols.Row {
	var rows []*smartcols.Row
	for _, r := range list {
		line := &smartcols.Row{Cells: make([]string, len(w.cols))}
		for i, id := range w.cols {
			line.Cells[i] = w.value(r.d, r.parent, id, w.o.bytes)
		}
		if w.o.highlight != nil {
			// A value that the filter cannot compare gives no color.
			if ok, err := w.o.highlight.Match(w.cell(r)); ok && err == nil {
				line.Color = highlight
			}
		}
		line.Kids = w.rows(r.kids)
		rows = append(rows, line)
	}
	return rows
}

// summary writes the counters of --ct for the devices of list.
func (w *writer) summary(list []*row) {
	if len(w.o.counters) == 0 {
		return
	}
	w.out.WriteString("\nSummary:\n")
	for _, f := range w.o.counters {
		for _, r := range list {
			f.Count(w.cell(r))
		}
		for _, c := range f.Counters {
			fmt.Fprintf(w.out, "%16d %s\n", c.Result, c.Name)
		}
	}
}

// all returns the rows of the tree rows in their order, each row before the
// rows below it, and without those.
func all(rows []*row) []*row {
	var list []*row
	for _, r := range rows {
		list = append(append(list, &row{d: r.d, parent: r.parent}), all(r.kids)...)
	}
	return list
}

// once returns the first row of each device in list.
func once(list []*row) []*row {
	seen := make(map[*device]bool)
	return slices.DeleteFunc(list, func(r *row) bool {
		again := seen[r.d]
		seen[r.d] = true
		return again
	})
}

// sorted sorts list by device number, and returns it.
func sorted(list []*row) []*row {
	slices.SortStableFunc(list, func(a, b *row) int {
		return cmp.Or(cmp.Compare(a.d.maj, b.d.maj), cmp.Compare(a.d.min, b.d.min))
	})
	return list
}
