// Package lsfd holds the applet lsfd of util-linux, which lists the open files
// of the processes of Linux. It reads /proc with the reader of lsof, the
// sockets with the part SocketTable of the host, and what /proc does not say
// with the part FileProbe.
package lsfd

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/xo/ox"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/hyperlink"
	"github.com/xo/hail/applets/internal/smartcols"
)

// Lsfd is the applet lsfd.
var Lsfd = &applet.Command{Name: "lsfd", Run: run}

// exitFailure is the status of every failure.
const exitFailure = 1

// summary says whether lsfd writes the counts of the files.
type summary int

const (
	noSummary summary = iota
	appendSummary
	onlySummary
)

// counter is a filter that counts files.
type counter struct {
	name, expr string
	filter     *smartcols.Filter
	count      uint64
}

// options holds what the flags ask for.
type options struct {
	threads, json, noHeadings, raw, noTruncate bool
	listColumns, debugFilter, dumpCounters     bool
	links                                      bool
	output                                     string
	hasOutput                                  bool
	// pids holds the processes, or is nil for every process.
	pids []int
	// filter is the expression that chooses the files, when hasFilter is true.
	filter    string
	hasFilter bool
	summary   summary
	counters  []counter
}

// The expressions of -i. The first protocols are those of IPv4, and the others
// those of IPv6.
const (
	inet4Protocols = "TCP|UDP|RAW|PING|UDP-Lite|SCTP|DCCP|L2TP/IP|SMC"
	inet6Protocols = "TCPv6|UDPv6|RAWv6|PINGv6|UDPLITEv6|SCTPv6|DCCPv6|L2TP/IPv6|SMC6"
)

// flags returns the flags of lsfd, which fill o.
func (o *options) flags(inv *applet.Invocation) *ox.FlagSet {
	stop := func(format string, args ...any) error {
		inv.Errorf(format, args...)
		return &applet.Stop{Status: exitFailure}
	}
	// Each expression narrows the ones before it. The messages about the
	// expression show the whole text.
	filter := func(expr string) error {
		if o.hasFilter {
			expr = "(" + o.filter + ")and(" + expr + ")"
		}
		o.filter, o.hasFilter = expr, true
		return nil
	}
	return ox.Flags().
		Bool("threads", "show the files of each thread that are its own, and the threads of the kernel", ox.Short("l"), ox.Bind(&o.threads)).
		Bool("json", "write JSON", ox.Short("J"), ox.Bind(&o.json)).
		Bool("noheadings", "write no line of headings", ox.Short("n"), ox.Bind(&o.noHeadings)).
		String("output", "show the columns in LIST, or add them after a +", ox.Short("o"), ox.Spec("LIST"), ox.BindSet(&o.output, &o.hasOutput)).
		Bool("raw", "write raw lines", ox.Short("r"), ox.Bind(&o.raw)).
		Bool("notruncate", "do not cut the text in the columns", ox.Short("u"), ox.Bind(&o.noTruncate)).
		Var("pid", "show only the processes in LIST", ox.HookT, ox.Short("p"), ox.Spec("LIST"), ox.Default(func(_ *ox.Context, s string) error {
			pids, err := parsePIDs(s)
			if err != nil {
				return stop("%s", err)
			}
			if len(pids) > 0 {
				o.pids = append(o.pids, pids...)
			}
			return nil
		})).
		Var("inet", "show only the sockets of IP, or of the version 4 or 6 of it", ox.HookT, ox.Short("i"), ox.NoArg(true, ""), ox.OptionalValue("VERSION"), ox.Default(func(_ *ox.Context, s string) error {
			names, ok := map[string]string{"": inet4Protocols + "|" + inet6Protocols, "4": inet4Protocols, "6": inet6Protocols}[strings.TrimPrefix(s, "=")]
			if !ok {
				return stop("unknown -i/--inet argument: %s", s)
			}
			return filter(`(SOCK.PROTONAME =~ "^(` + names + `)$")`)
		})).
		Var("filter", "show only the files for which EXPR is true", ox.HookT, ox.Short("Q"), ox.Spec("EXPR"), ox.Default(func(_ *ox.Context, s string) error {
			return filter(s)
		})).
		Bool("debug-filter", "write the tree of the filter as JSON, and stop", ox.Bind(&o.debugFilter)).
		Var("counter", "count the files for which EXPR is true, for --summary", ox.HookT, ox.Short("C"), ox.Spec("NAME:EXPR"), ox.Default(func(_ *ox.Context, s string) error {
			name, expr, found := strings.Cut(s, ":")
			switch {
			case !found || name == "":
				return stop("no name for counter: -C/--counter %s", s)
			case strings.Contains(name, "{"):
				return stop("don't use `{' in the name of a counter: %s", name)
			case expr == "":
				return stop("empty counter expression given: -C/--counter %s", s)
			}
			o.counters = append(o.counters, counter{name: name, expr: expr})
			return nil
		})).
		Bool("dump-counters", "write the expressions of the counters, and stop", ox.Bind(&o.dumpCounters)).
		Var("hyperlink", "write the names of files as links of the terminal: always, never or auto", ox.HookT, ox.NoArg(true, "auto"), ox.OptionalValue("WHEN"), ox.Default(func(_ *ox.Context, s string) error {
			switch s {
			case "always":
				o.links = true
			case "never":
				o.links = false
			case "auto":
				_, err := inv.TerminalSize(1)
				o.links = err == nil
			default:
				return stop("invalid argument of --hyperlink: %s", s)
			}
			return nil
		})).
		Var("summary", "write the counts of the files: only, or append for after the files", ox.HookT, ox.NoArg(true, "only"), ox.OptionalValue("MODE"), ox.Default(func(_ *ox.Context, s string) error {
			var ok bool
			if o.summary, ok = map[string]summary{"only": onlySummary, "append": appendSummary, "never": noSummary}[s]; !ok {
				return stop("unsupported --summary argument")
			}
			return nil
		})).
		Bool("list-columns", "list the columns", ox.Short("H"), ox.Bind(&o.listColumns))
}

// parsePIDs reads a list of processes, with blanks or commas between them. A
// number that is too large for a process names none.
func parsePIDs(s string) ([]int, error) {
	const between = " \t\n\v\f\r,"
	var pids []int
	for {
		s = strings.TrimLeft(s, between)
		if s == "" {
			return pids, nil
		}
		digits := strings.TrimLeft(s, "+-")
		n := len(digits) - len(strings.TrimLeft(digits, "0123456789"))
		sign := s[:len(s)-len(digits)]
		if n == 0 || len(sign) > 1 {
			return nil, fmt.Errorf("garbage at the end of pid specification: %s", s)
		}
		v, err := strconv.ParseUint(digits[:n], 10, 63)
		switch {
		case err != nil:
			return nil, fmt.Errorf("unexpected value for pid specification: %s: %s", s, applet.ErrorText(syscall.ERANGE))
		case sign == "-" && v > 0:
			return nil, fmt.Errorf("out of range value for pid specification: -%d", v)
		}
		if s = digits[n:]; s != "" && !strings.ContainsRune(between, rune(s[0])) {
			return nil, fmt.Errorf("garbage at the end of pid specification: %s", s)
		}
		pids = append(pids, int(min(v, 1<<31-1)))
	}
}

// run runs lsfd.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	var o options
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:        "list the open files of the processes",
		HelpShort:    "h",
		VersionShort: "V",
		Flags:        o.flags(inv),
	})
	if !ok {
		return res
	}
	w := bufio.NewWriter(inv.Stdout)
	err := o.write(ctx, inv, w, operands)
	switch {
	case ctx.Err() != nil:
		return applet.Canceled(ctx)
	case errors.Is(err, errOperand):
		return inv.Usage(exitFailure, "")
	}
	if err != nil {
		// What is ready belongs before the message.
		if ferr := w.Flush(); ferr != nil {
			return inv.WriteError(ferr)
		}
		if err != errReported {
			inv.Errorf("%s", err)
		}
		return applet.Exit(exitFailure)
	}
	if err := w.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(0)
}

// errReported is the error of a run that wrote its message already, or that has
// none, such as one with a list of columns that lsfd cannot read.
var errReported = errors.New("the message is there already")

// errOperand is the error of a run with an operand.
var errOperand = errors.New("lsfd takes no operand")

// write writes what the flags ask for.
func (o *options) write(ctx context.Context, inv *applet.Invocation, w *bufio.Writer, operands []string) error {
	if o.listColumns {
		o.writeColumns(inv, w)
		return nil
	}
	if len(operands) > 0 {
		return errOperand
	}
	cols, err := o.columns()
	if err != nil {
		return err
	}
	var filter *smartcols.Filter
	if o.hasFilter {
		if filter, err = smartcols.ParseFilter(o.filter, inv.LocaleUTF8(applet.LCCtype)); err != nil {
			return err
		}
		bound := bind(inv, filter)
		if o.debugFilter {
			filter.Dump(w)
		}
		if !bound {
			return errReported
		}
		if o.debugFilter {
			return nil
		}
	}
	if o.dumpCounters {
		o.writeCounters(w)
		return nil
	}
	if o.summary != noSummary {
		if err := o.parseCounters(inv); err != nil {
			return err
		}
	}
	if inv.Host.Procs == nil || inv.Host.FileProbe == nil {
		return fmt.Errorf("cannot list the open files: %w on %s", errors.ErrUnsupported, runtime.GOOS)
	}
	g := newGatherer(inv, o.threads)
	slices.Sort(o.pids)
	if err := g.gather(ctx, slices.Compact(o.pids)); err != nil {
		return err
	}
	files, err := choose(ctx, g, filter)
	if err != nil {
		return err
	}
	if o.summary != onlySummary {
		o.writeFiles(ctx, g, w, files, cols)
	}
	if o.summary != noSummary {
		return o.writeSummary(ctx, g, w, files)
	}
	return nil
}

// bind gives the names in f their columns, and reports whether each names one.
func bind(inv *applet.Invocation, f *smartcols.Filter) bool {
	return f.Bind(findColumn, func(format string, args ...any) {
		// lsfd writes one line for each name, and no other line.
		if len(args) > 0 {
			inv.Errorf(format, args...)
		}
	})
}

// columns returns the columns to show.
func (o *options) columns() ([]int, error) {
	cols := processColumns
	if o.threads {
		cols = threadColumns
	}
	if !o.hasOutput {
		return cols, nil
	}
	list, more := strings.CutPrefix(o.output, "+")
	ids, unknown, ok := smartcols.ParseList(list, len(columns)*2, columnID)
	switch {
	case unknown != "":
		return nil, fmt.Errorf("unknown column: %s", unknown)
	case !ok:
		return nil, errReported
	case more:
		return slices.Concat(cols, ids), nil
	}
	return ids, nil
}

// choose returns the files that filter takes, or every file when it is nil.
func choose(ctx context.Context, g *gatherer, filter *smartcols.Filter) ([]*file, error) {
	if filter == nil {
		return g.files, nil
	}
	var files []*file
	for _, f := range g.files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		ok, err := filter.Match(func(id int) string { return g.cell(ctx, f, id) })
		if err != nil {
			return nil, fmt.Errorf("failed to apply filter: %s", applet.ErrorText(err))
		}
		if ok {
			files = append(files, f)
		}
	}
	return files, nil
}

// writeFiles writes the table of files.
func (o *options) writeFiles(ctx context.Context, g *gatherer, w *bufio.Writer, files []*file, cols []int) {
	t := &smartcols.Table{Name: "lsfd"}
	for _, id := range cols {
		c := columns[id].Column
		c.Cut = c.Cut && !o.noTruncate
		c.Split = c.Split && !o.raw
		t.Columns = append(t.Columns, c)
	}
	host := ""
	if o.links && g.inv.Host.System != nil {
		if u, err := g.inv.Host.System.Uname(); err == nil {
			host = u.Nodename
		}
	}
	for _, f := range files {
		r := &smartcols.Row{Cells: make([]string, len(cols))}
		link := o.links && f.class == classRegular && strings.HasPrefix(f.target, "/") && !f.deleted()
		if link {
			r.Links = make([]string, len(cols))
		}
		for i, id := range cols {
			r.Cells[i] = g.cell(ctx, f, id)
			if link && (id == colName || id == colKName) {
				r.Links[i] = hyperlink.File(host, f.target)
			}
		}
		t.Rows = append(t.Rows, r)
	}
	o.writeTable(g.inv, w, t)
}

// writeTable writes t in the form of the flags.
func (o *options) writeTable(inv *applet.Invocation, w *bufio.Writer, t *smartcols.Table) {
	t.NoHeadings = t.NoHeadings || o.noHeadings
	t.UTF8 = inv.LocaleUTF8(applet.LCCtype)
	if ws, err := inv.TerminalSize(1); err == nil {
		t.Width = int(ws.Cols)
	}
	switch {
	case o.json:
		t.WriteJSON(w, smartcols.FormOf(inv.Env.Get("LIBSMARTCOLS_JSON")))
	case o.raw:
		t.WriteRaw(w)
	default:
		t.WriteTable(w)
	}
}

// writeColumns writes the columns, their types and what they hold, for -H.
func (o *options) writeColumns(inv *applet.Invocation, w *bufio.Writer) {
	t := &smartcols.Table{
		Name: "lsfd-columns", NoHeadings: true,
		Columns: []smartcols.Column{{Name: "holder", Right: true}, {Name: "type"}, {Name: "description"}},
	}
	types := map[smartcols.Kind]string{smartcols.Number: "<integer>", smartcols.Bool: "<boolean>", smartcols.Float: "<float>"}
	for i := range columns {
		c := &columns[i]
		typ := types[c.Kind]
		if typ == "" {
			typ = "<string>"
		}
		t.Rows = append(t.Rows, &smartcols.Row{Cells: []string{c.Name, typ, c.help}})
	}
	o.writeTable(inv, w, t)
}
