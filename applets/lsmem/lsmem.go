// Package lsmem is the applet lsmem, which follows lsmem of util-linux 2.42.4
// (D51). It reads the blocks of memory from /sys/devices/system/memory, and
// from /sys/firmware/memory on a machine that can add memory, through the file
// system of the invocation. With --sysroot it reads the same files under a
// folder, on every system.
//
// Only Linux divides the memory into blocks with a state. The other systems
// give the size of the memory, which free shows, so lsmem says there that it
// has no blocks to list.
package lsmem

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/smartcols"
	"github.com/xo/hail/internal/numeric"
	"github.com/xo/ox"
)

// Lsmem is the applet lsmem.
var Lsmem = &applet.Command{Name: "lsmem", Run: run}

// options holds the flags of lsmem.
type options struct {
	// numbers gives the decimal sign of the text. It is a point in JSON.
	numbers numeric.Locale

	all, bytes, noHeadings bool
	json, pairs, raw       bool
	outputAll              bool
	// output is the list of -o, and split that of -S.
	output, split       string
	hasOutput, hasSplit bool
	sysroot             string
	// noTable is true after --summary=only. The last of -J, -P, -r and the
	// other values of --summary decides noSummary.
	noTable, noSummary bool
	// first holds the first flag of each group of excl.
	first [len(excl)]string
}

// excl holds the groups of flags that cannot be combined.
var excl = [...][]string{{"json", "pairs", "raw"}, {"all", "split"}}

// hook returns a function that stops the parse with a message when the flag
// name cannot be combined with one before it, and sets b otherwise.
func (o *options) hook(inv *applet.Invocation, name string, b *bool) func(*ox.Context) error {
	return func(*ox.Context) error {
		*b = true
		if slices.Contains(excl[0], name) {
			o.noSummary = true
		}
		for i, g := range excl {
			for _, other := range g {
				switch {
				case other != name:
				case o.first[i] == "":
					o.first[i] = name
				case o.first[i] != name:
					inv.Errorf("options --%s and --%s cannot be combined", o.first[i], name)
					return &applet.Stop{Status: 1}
				}
			}
		}
		return nil
	}
}

// flags returns the flags of lsmem, which fill o.
func (o *options) flags(inv *applet.Invocation) *ox.FlagSet {
	return ox.Flags().
		Hook("json", "write JSON", o.hook(inv, "json", &o.json), ox.Short("J")).
		Hook("pairs", "write NAME=\"VALUE\" pairs", o.hook(inv, "pairs", &o.pairs), ox.Short("P")).
		Hook("all", "show each block of memory on a line of its own", o.hook(inv, "all", &o.all), ox.Short("a")).
		Bool("bytes", "show the sizes in bytes", ox.Short("b"), ox.Bind(&o.bytes)).
		Bool("noheadings", "write no line of headings", ox.Short("n"), ox.Bind(&o.noHeadings)).
		String("output", "show the columns in LIST: "+columnNames(), ox.Short("o"), ox.Spec("LIST"), ox.BindSet(&o.output, &o.hasOutput)).
		Bool("output-all", "show every column", ox.Bind(&o.outputAll)).
		Hook("raw", "write raw lines", o.hook(inv, "raw", &o.raw), ox.Short("r")).
		String("sysroot", "read the system under DIR", ox.Short("s"), ox.Spec("DIR"), ox.Bind(&o.sysroot)).
		Var("split", "start a range where one of the columns in LIST changes, or nowhere for none", ox.HookT, ox.Short("S"), ox.Spec("LIST"), ox.Default(func(c *ox.Context, s string) error {
			o.split = s
			return o.hook(inv, "split", &o.hasSplit)(c)
		})).
		Var("summary", "show the totals: never, always or only", ox.HookT, ox.NoArg(true, "only"), ox.OptionalValue("WHEN"), ox.Default(func(_ *ox.Context, s string) error {
			switch s {
			case "never":
				o.noSummary = true
			case "always":
				o.noSummary = false
			case "only":
				o.noTable = true
			default:
				inv.Errorf("unsupported --summary argument")
				return &applet.Stop{Status: 1}
			}
			return nil
		}))
}

// run runs lsmem.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	var o options
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:        "list the ranges of the memory of the system",
		HelpShort:    "h",
		VersionShort: "V",
		Flags:        o.flags(inv),
	})
	if !ok {
		return res
	}
	if !o.json {
		o.numbers = inv.Numbers()
	}
	if len(operands) > 0 {
		return inv.Usage(1, "bad usage")
	}
	if o.noTable && o.noSummary {
		inv.Errorf("options --{raw,json,pairs} and --summary=only are mutually exclusive")
		return applet.Exit(1)
	}
	m, err := readMemory(ctx, inv, o.sysroot)
	var cols []int
	if err == nil {
		cols, err = o.choose(m, inv.Env)
	}
	switch {
	case ctx.Err() != nil:
		return applet.Canceled(ctx)
	case err == errNoColumns:
		return applet.Exit(1)
	case err != nil:
		inv.Errorf("%s", errorText(err))
		return applet.Exit(1)
	}
	w := bufio.NewWriter(inv.Stdout)
	if !o.noTable {
		o.writeTable(inv, w, m, cols)
		if !o.noSummary {
			w.WriteByte('\n')
		}
	}
	if !o.noSummary {
		o.writeSummary(w, m)
	}
	if err := w.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(0)
}

// errorText returns the text of err, with the words of C for the error at its
// end.
func errorText(err error) string {
	inner := errors.Unwrap(err)
	if inner == nil || errors.Is(err, errors.ErrUnsupported) {
		return err.Error()
	}
	return strings.TrimSuffix(err.Error(), inner.Error()) + applet.ErrorText(applet.Unwrap(inner))
}

// errNoBlocks is the error of a system without the files of the blocks.
func errNoBlocks() error {
	return fmt.Errorf("cannot list the blocks of memory: %w on %s, and free shows the size of the memory", errors.ErrUnsupported, runtime.GOOS)
}

// writeTable writes the ranges of m with the columns cols.
func (o *options) writeTable(inv *applet.Invocation, w *bufio.Writer, m *memory, cols []int) {
	t := &smartcols.Table{Name: "memory", NoHeadings: o.noHeadings, UTF8: inv.LocaleUTF8(applet.LCCtype)}
	for _, id := range cols {
		c := smartcols.Column{Name: columns[id].name, Kind: columns[id].kind, Right: id != colRange, Hint: columns[id].hint}
		if id == colSize && o.bytes {
			c.Kind = smartcols.Number
		}
		t.Columns = append(t.Columns, c)
	}
	for _, b := range m.ranges(o.all) {
		r := &smartcols.Row{}
		for _, id := range cols {
			r.Cells = append(r.Cells, o.value(m, &b, id))
		}
		t.Rows = append(t.Rows, r)
	}
	if ws, err := inv.TerminalSize(1); err == nil {
		t.Width = int(ws.Cols)
	}
	switch {
	case len(cols) == 0:
	case o.json:
		t.WriteJSON(w, smartcols.FormOf(inv.Env.Get("LIBSMARTCOLS_JSON")))
	case o.pairs:
		t.WritePairs(w)
	case o.raw:
		t.WriteRaw(w)
	default:
		t.WriteTable(w)
	}
}

// writeSummary writes the totals of m.
func (o *options) writeSummary(w *bufio.Writer, m *memory) {
	size := func(name string, n uint64) {
		if o.bytes {
			fmt.Fprintf(w, "%-32s %15d\n", name, int64(n))
		} else {
			fmt.Fprintf(w, "%-32s %5s\n", name, o.numbers.Swap(smartcols.Size(n)))
		}
	}
	var online, offline uint64
	for _, b := range m.blocks {
		if b.state == stateOnline {
			online += m.blockSize
		} else {
			offline += m.blockSize
		}
	}
	size("Memory block size:", m.blockSize)
	size("Total online memory:", online)
	size("Total offline memory:", offline)
	if m.memmap != "" {
		width := 5
		if o.bytes {
			width = 15
		}
		fmt.Fprintf(w, "%-32s %*s\n", "Memmap on memory parameter:", width, m.memmap)
	}
}
