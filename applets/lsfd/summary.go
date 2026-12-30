package lsfd

import (
	"bufio"
	"context"
	"fmt"
	"strconv"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/smartcols"
)

// defaultCounters are the counters of --summary without --counter.
var defaultCounters = [...]counter{
	{name: "processes", expr: "ASSOC == 'cwd'"},
	{name: "root owned processes", expr: "(ASSOC == 'cwd') && (UID == 0)"},
	{name: "kernel threads", expr: "(ASSOC == 'cwd') && KTHREAD"},
	{name: "open files", expr: "FD >= 0"},
	{name: "RO open files", expr: "(FD >= 0) and (MODE == 'r--')"},
	{name: "WO open files", expr: "(FD >= 0) and (MODE == '-w-')"},
	{name: "shared mappings", expr: "ASSOC == 'shm'"},
	{name: "RO shared mappings", expr: "(ASSOC == 'shm') and (MODE == 'r--')"},
	{name: "WO shared mappings", expr: "(ASSOC == 'shm') and (MODE == '-w-')"},
	{name: "regular files", expr: "(FD >= 0) && (STTYPE == 'REG')"},
	{name: "directories", expr: "(FD >= 0) && (STTYPE == 'DIR')"},
	{name: "sockets", expr: "(FD >= 0) && (STTYPE == 'SOCK')"},
	{name: "fifos/pipes", expr: "(FD >= 0) && (STTYPE == 'FIFO')"},
	{name: "character devices", expr: "(FD >= 0) && (STTYPE == 'CHR')"},
	{name: "block devices", expr: "(FD >= 0) && (STTYPE == 'BLK')"},
	{name: "unknown types", expr: "(FD >= 0) && (STTYPE == 'UNKN')"},
}

// parseCounters reads the expressions of the counters.
func (o *options) parseCounters(inv *applet.Invocation) error {
	if len(o.counters) == 0 {
		o.counters = append(o.counters, defaultCounters[:]...)
	}
	for i := range o.counters {
		c := &o.counters[i]
		var err error
		if c.filter, err = smartcols.ParseFilter(c.expr, inv.LocaleUTF8(applet.LCCtype)); err != nil {
			return err
		}
		if !bind(inv, c.filter) {
			return errReported
		}
	}
	return nil
}

// writeCounters writes the expressions of the counters.
func (o *options) writeCounters(w *bufio.Writer) {
	title, list := "custom", o.counters
	if len(list) == 0 {
		title, list = "default", defaultCounters[:]
	}
	fmt.Fprintf(w, "%s counter specs:\n", title)
	for _, c := range list {
		fmt.Fprintf(w, "\t%s:%s\n", c.name, c.expr)
	}
}

// writeSummary counts files and writes the table of the counters.
func (o *options) writeSummary(ctx context.Context, g *gatherer, w *bufio.Writer, files []*file) error {
	t := &smartcols.Table{Name: "lsfd-summary", Columns: []smartcols.Column{{Name: "VALUE", Kind: smartcols.Number, Right: true}, {Name: "COUNTER"}}}
	for i := range o.counters {
		c := &o.counters[i]
		for _, f := range files {
			if err := ctx.Err(); err != nil {
				return err
			}
			ok, err := c.filter.Match(func(id int) string { return g.cell(ctx, f, id) })
			if err != nil {
				return fmt.Errorf("failed to apply filter: %s", applet.ErrorText(err))
			}
			if ok {
				c.count++
			}
		}
		t.Rows = append(t.Rows, &smartcols.Row{Cells: []string{strconv.FormatUint(c.count, 10), c.name}})
	}
	o.writeTable(g.inv, w, t)
	return nil
}
