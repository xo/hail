// Package lscpu is the applet lscpu, which follows lscpu of util-linux 2.42.4
// (D51). On Linux, and with --sysroot on every system, it reads
// /proc/cpuinfo, /sys/devices/system/cpu and /sys/devices/system/node through
// the file system of the invocation.
//
// macOS, the BSD systems and Windows have no such files. There lscpu shows
// what the part CPUs of the host knows: see host.go.
package lscpu

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/smartcols"
	"github.com/xo/ox"
)

// Lscpu is the applet lscpu.
var Lscpu = &applet.Command{Name: "lscpu", Run: run}

// The modes of the output.
const (
	modeSummary = iota
	modeExtended
	modeParse
	modeCaches
)

// options holds the flags of lscpu.
type options struct {
	mode int
	// list is the value of -e, -p or -C, and hasList is false without one.
	list    string
	hasList bool

	all, online, offline       bool
	bytes, json, raw, hex      bool
	physical, outputAll        bool
	listColumns                bool
	sysroot                    string
	hierarchic, annotate       string
	armID, armModel            string
	hasHierarchic, hasAnnotate bool
	hasArmID, hasArmModel      bool

	// tree says that the summary has sections, and notes that the headings
	// have the text of -H as a note.
	tree, notes bool
	// first holds the first flag of each group of excl.
	first [len(excl)]string
}

// excl holds the groups of flags that cannot be combined.
var excl = [...][]string{{"all", "online", "offline"}, {"extended", "parse", "caches"}}

// check stops the parse with a message when the flag name cannot be combined
// with one before it.
func (o *options) check(inv *applet.Invocation, name string) error {
	for i, g := range excl {
		if !slices.Contains(g, name) {
			continue
		}
		if o.first[i] == "" {
			o.first[i] = name
		}
		if o.first[i] != name {
			inv.Errorf("options --%s and --%s cannot be combined", o.first[i], name)
			return &applet.Stop{Status: 1}
		}
	}
	return nil
}

// flags returns the flags of lscpu, which fill o.
func (o *options) flags(inv *applet.Invocation) *ox.FlagSet {
	flag := func(name string, b *bool) func(*ox.Context) error {
		return func(*ox.Context) error {
			*b = true
			return o.check(inv, name)
		}
	}
	// noList is what ox gives for a flag without its list.
	const noList = "\x00"
	table := func(name string, mode int) func(*ox.Context, string) error {
		return func(_ *ox.Context, s string) error {
			if err := o.check(inv, name); err != nil {
				return err
			}
			o.mode = mode
			if s != noList {
				// -e=LIST gives the "=" too.
				o.list, o.hasList = strings.TrimPrefix(s, "="), true
			}
			return nil
		}
	}
	return ox.Flags().
		Hook("all", "show the CPUs that are off-line too, the default for -e", flag("all", &o.all), ox.Short("a")).
		Hook("online", "show only the CPUs that are on-line, the default for -p", flag("online", &o.online), ox.Short("b")).
		Bool("bytes", "show the sizes in bytes", ox.Short("B"), ox.Bind(&o.bytes)).
		Var("caches", "show the caches in a table", ox.HookT, ox.Short("C"), ox.NoArg(true, noList), ox.OptionalValue("LIST"), ox.Default(table("caches", modeCaches))).
		Hook("offline", "show only the CPUs that are off-line", flag("offline", &o.offline), ox.Short("c")).
		Bool("json", "write JSON", ox.Short("J"), ox.Bind(&o.json)).
		Var("extended", "show the CPUs in a table", ox.HookT, ox.Short("e"), ox.NoArg(true, noList), ox.OptionalValue("LIST"), ox.Default(table("extended", modeExtended))).
		Var("parse", "show the CPUs in a form for programs", ox.HookT, ox.Short("p"), ox.NoArg(true, noList), ox.OptionalValue("LIST"), ox.Default(table("parse", modeParse))).
		Bool("raw", "write the tables as raw lines", ox.Short("r"), ox.Bind(&o.raw)).
		String("sysroot", "read the system under DIR", ox.Short("s"), ox.Spec("DIR"), ox.Bind(&o.sysroot)).
		Bool("hex", "show the sets of CPUs as masks in hexadecimal", ox.Short("x"), ox.Bind(&o.hex)).
		Bool("physical", "show the numbers of the hardware", ox.Short("y"), ox.Bind(&o.physical)).
		String("hierarchic", "show the summary in sections: always, never or auto", ox.Spec("WHEN"), ox.NoArg(true, "always"), ox.OptionalValue("WHEN"), ox.BindSet(&o.hierarchic, &o.hasHierarchic)).
		Bool("output-all", "show every column of -e, -p or -C", ox.Bind(&o.outputAll)).
		String("arm-id", "list the companies that make CPUs of ARM, or the cores of the company ID", ox.Spec("ID"), ox.NoArg(true, noList), ox.OptionalValue("ID"), ox.BindSet(&o.armID, &o.hasArmID)).
		String("arm-model", "print the name of the core ID, with --arm-id", ox.Spec("ID"), ox.BindSet(&o.armModel, &o.hasArmModel)).
		String("annotate", "add a note to each heading: always, never or auto", ox.Spec("WHEN"), ox.NoArg(true, "auto"), ox.OptionalValue("WHEN"), ox.BindSet(&o.annotate, &o.hasAnnotate)).
		Bool("list-columns", "list the columns", ox.Short("H"), ox.Bind(&o.listColumns))
}

// run runs lscpu.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	var o options
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:        "show the processors of the system",
		HelpShort:    "h",
		VersionShort: "V",
		Flags:        o.flags(inv),
	})
	if !ok {
		return res
	}
	terminal := inv.IsTerminal(1)
	switch o.hierarchic {
	case "", "auto":
		o.tree = terminal
	case "always":
		o.tree = true
	case "never":
	default:
		inv.Errorf("unsupported --flat argument")
		return applet.Exit(1)
	}
	switch o.annotate {
	case "", "auto":
		o.notes = terminal
	case "always":
		o.notes = true
	case "never":
	default:
		inv.Errorf("invalid argument of --annotate: %s", o.annotate)
		return applet.Exit(1)
	}
	if len(operands) > 0 {
		return inv.Usage(1, "bad usage")
	}
	w := bufio.NewWriter(inv.Stdout)
	flush := func() applet.Result {
		if err := w.Flush(); err != nil {
			return inv.WriteError(err)
		}
		return applet.Exit(0)
	}
	t := &printer{inv: inv, o: &o, w: w, terminal: terminal}
	switch {
	case o.hasArmID || o.hasArmModel:
		if msg := t.armNames(); msg != "" {
			inv.Errorf("%s", msg)
			return applet.Exit(1)
		}
		return flush()
	case o.listColumns:
		t.listColumns()
		return flush()
	}
	if (o.all || o.online || o.offline) && o.mode != modeExtended && o.mode != modeParse {
		inv.Errorf("options --all, --online and --offline may only be used with options --extended or --parse.")
		return applet.Exit(1)
	}
	m, err := newMachine(ctx, inv, &o)
	switch {
	case ctx.Err() != nil:
		return applet.Canceled(ctx)
	case err != nil:
		inv.Errorf("%s", errorText(err))
		return applet.Exit(1)
	}
	if err := t.write(m); err != nil {
		if msg := err.Error(); msg != "" {
			inv.Errorf("%s", msg)
		}
		return applet.Exit(1)
	}
	return flush()
}

// newMachine reads the system.
func newMachine(ctx context.Context, inv *applet.Invocation, o *options) (*machine, error) {
	if o.sysroot != "" {
		return readMachine(ctx, inv, o.sysroot, false)
	}
	if inv.Host.CPUs == nil {
		return readMachine(ctx, inv, "/", true)
	}
	info, err := inv.Host.CPUs.CPUInfo()
	switch {
	case errors.Is(err, applet.ErrCPUFiles):
		return readMachine(ctx, inv, "/", true)
	case err != nil:
		return nil, fmt.Errorf("cannot read the processors: %w", err)
	}
	return hostMachine(inv, info), nil
}

// errorText returns the text of err, with the words of C for the error at its
// end.
func errorText(err error) string {
	inner := errors.Unwrap(err)
	if inner == nil {
		return applet.ErrorText(err)
	}
	return strings.TrimSuffix(err.Error(), inner.Error()) + applet.ErrorText(inner)
}

// printer writes the output of lscpu.
type printer struct {
	inv      *applet.Invocation
	o        *options
	w        *bufio.Writer
	terminal bool
}

// table writes t in the form of the flags.
func (p *printer) table(t *smartcols.Table) {
	t.UTF8 = p.inv.LocaleUTF8(applet.LCCtype)
	switch {
	case p.o.raw && p.o.mode != modeSummary || p.o.raw && p.o.listColumns:
		t.WriteRaw(p.w)
	case p.o.json:
		form := smartcols.Pretty
		switch p.inv.Env.Get("LIBSMARTCOLS_JSON") {
		case "compact":
			form = smartcols.Compact
		case "lines":
			form = smartcols.Lines
		}
		t.WriteJSON(p.w, form)
	default:
		t.WriteTable(p.w)
	}
}

// write writes the machine m.
func (p *printer) write(m *machine) error {
	switch p.o.mode {
	case modeSummary:
		t := &smartcols.Table{
			Name: "lscpu", Columns: []smartcols.Column{{Name: "field"}, {Name: "data"}},
			Rows: m.summary(p.o), NoHeadings: true,
		}
		if p.terminal && !p.o.json {
			if ws, err := p.inv.TerminalSize(1); err == nil {
				t.Wrap = int(ws.Cols)
			}
		}
		p.table(t)
		return nil
	case modeCaches:
		cols, err := p.columns(cacheColumns, "LSCPU_CACHES_COLUMNS", defaultCacheColumns)
		if err != nil {
			return err
		}
		t := &smartcols.Table{Name: "caches"}
		for _, id := range cols {
			t.Columns = append(t.Columns, p.heading(&cacheColumns[id], cacheColumns[id].name))
		}
		for _, name := range m.cacheNames() {
			r := &smartcols.Row{}
			for _, id := range cols {
				r.Cells = append(r.Cells, p.o.cacheColumnValue(m.cachesOf(name), id))
			}
			t.Rows = append(t.Rows, r)
		}
		p.table(t)
		return nil
	case modeParse:
		return p.parse(m)
	}
	cols, err := p.columns(cpuColumns, "LSCPU_COLUMNS", m.defaultCPUColumns())
	if err != nil {
		return err
	}
	t := &smartcols.Table{Name: "cpus"}
	for _, id := range cols {
		t.Columns = append(t.Columns, p.heading(&cpuColumns[id], m.heading(id, ":")))
	}
	f := formTable
	if p.o.json {
		f = formJSON
	}
	for _, c := range p.shown(m, true) {
		r := &smartcols.Row{}
		for _, id := range cols {
			v := m.cpuValue(p.o, c, id, f)
			if v == "" {
				v = "-"
			}
			r.Cells = append(r.Cells, v)
		}
		t.Rows = append(t.Rows, r)
	}
	for i := range t.Columns {
		// A column with a value that is not known holds texts in JSON.
		if slices.ContainsFunc(t.Rows, func(r *smartcols.Row) bool { return r.Cells[i] == "-" }) {
			t.Columns[i].Kind = smartcols.String
		}
	}
	p.table(t)
	return nil
}

// heading returns the column c of a table with the heading name.
func (p *printer) heading(c *column, name string) smartcols.Column {
	h := smartcols.Column{Name: name, Kind: c.kind, Right: c.right}
	if p.o.notes {
		h.Note = c.help
	}
	return h
}

// shown returns the processors that the flags -a, -b and -c choose. all says
// that -a is the default.
func (p *printer) shown(m *machine, all bool) []*cpu {
	switch {
	case p.o.all:
		all = true
	case p.o.online, p.o.offline:
		all = false
	}
	var list []*cpu
	for _, c := range m.cpus {
		if c.present && (all || !m.hasOnline || m.online.has(c.id) != p.o.offline) {
			list = append(list, c)
		}
	}
	return list
}

// parse writes the output of -p.
func (p *printer) parse(m *machine) error {
	def := columnIDs(cpuColumns, "CPU", "CORE", "SOCKET", "NODE")
	if len(m.caches) > 0 {
		def = append(def, columnID(cpuColumns, "CACHE"))
	}
	cols, err := p.columns(cpuColumns, "LSCPU_COLUMNS", def)
	if err != nil {
		return err
	}
	sep, compat := ":", false
	if _, set := p.inv.Env.Lookup("LSCPU_COLUMNS"); !p.o.hasList && !set {
		// Without a list, two commas are before the caches, and one is
		// between them.
		sep, compat = ",", true
	}
	p.w.WriteString("# The following is the parsable format, which can be fed to other\n" +
		"# programs. Each different item in every column has an unique ID\n" +
		"# starting usually from zero.\n# ")
	cache := columnID(cpuColumns, "CACHE")
	for i, id := range cols {
		if i > 0 {
			p.w.WriteByte(',')
		}
		if compat && id == cache {
			p.w.WriteByte(',')
		}
		p.w.WriteString(m.parseHeading(id, sep))
	}
	p.w.WriteByte('\n')
	for _, c := range p.shown(m, false) {
		for i, id := range cols {
			if i > 0 {
				p.w.WriteByte(',')
			}
			v := m.cpuValue(p.o, c, id, formParse)
			if v == "" && p.o.physical && slices.Contains(numbered, cpuColumns[id].name) {
				v = "-"
			}
			if id == cache && compat {
				v = "," + m.cacheValue(c, sep)
			}
			p.w.WriteString(v)
		}
		p.w.WriteByte('\n')
	}
	return nil
}

// numbered holds the columns whose value is - in the output of -p -y when it
// is not known.
var numbered = []string{"CORE", "SOCKET", "BOOK", "DRAWER"}

// errNoColumns is the error of a list of columns that names none. util-linux
// has no message for it.
var errNoColumns = errors.New("")

// columns returns the columns of list to show: those of the flag, those of
// the variable env, every column with --output-all, or def.
func (p *printer) columns(list []column, env string, def []int) ([]int, error) {
	names, ok := p.o.list, p.o.hasList
	if !ok {
		names, ok = p.inv.Env.Lookup(env)
	}
	if p.o.outputAll {
		def = def[:0:0]
		for id := range list {
			def = append(def, id)
		}
	}
	if !ok {
		return def, nil
	}
	var cols []int
	if rest, more := strings.CutPrefix(names, "+"); more {
		if p.o.outputAll && p.o.mode != modeCaches {
			return nil, errNoColumns
		}
		names = rest
		cols = slices.Clip(def)
	}
	ids, bad, ok := parseColumns(list, names)
	switch {
	case bad != "":
		return nil, fmt.Errorf("unknown column: %s", bad)
	case !ok:
		return nil, errNoColumns
	}
	return append(cols, ids...), nil
}

// parseColumns reads the names of a list as string_to_idarray of util-linux
// does. It returns the name that names no column, or false for a list that it
// cannot read, such as one with an empty name. A ',' at the end of the list
// joins the last name.
func parseColumns(list []column, names string) (ids []int, bad string, ok bool) {
	for names != "" {
		name, rest, more := strings.Cut(names, ",")
		if more && rest == "" {
			name, rest = names, ""
		}
		if name == "" {
			return nil, "", false
		}
		id := columnID(list, name)
		if id < 0 {
			return nil, name, false
		}
		ids = append(ids, id)
		names = rest
	}
	return ids, "", len(ids) > 0
}

// listColumns writes the columns, their types and what they hold, for -H.
func (p *printer) listColumns() {
	for i, g := range []struct {
		title, name string
		list        []column
	}{
		{"Available output columns for -e or -p:", "lscpu-columns", cpuColumns},
		{"Available output columns for -C:", "lscpu-caches-columns", cacheColumns},
	} {
		if i > 0 {
			p.w.WriteByte('\n')
		}
		p.w.WriteString(g.title + "\n")
		t := &smartcols.Table{Name: g.name, Columns: []smartcols.Column{{Name: "holder", Right: true}, {Name: "type"}, {Name: "description"}}, NoHeadings: true}
		for _, c := range g.list {
			t.Rows = append(t.Rows, &smartcols.Row{Cells: []string{c.name, c.typeName(), c.help}})
		}
		p.table(t)
	}
}

// armNames writes the names of --arm-id and --arm-model, or returns a
// message.
func (p *printer) armNames() string {
	if !p.o.hasArmID {
		return "--arm-model option needs to be used with --arm-id"
	}
	list := armCompanies
	if p.o.armID != "\x00" {
		id, ok := parseID(p.o.armID)
		if !ok {
			return "failed to parse implementer id: '" + p.o.armID + "'"
		}
		if armLookup(armCompanies, id) == "" {
			return "implementer not found"
		}
		list = armPartsOf(id)
	}
	if p.o.hasArmModel {
		id, ok := parseID(p.o.armModel)
		if !ok {
			return "failed to parse model id: '" + p.o.armModel + "'"
		}
		name := armLookup(list, id)
		if name == "" {
			return "model not found"
		}
		p.w.WriteString(name + "\n")
		return ""
	}
	t := &smartcols.Table{Name: "arm-models", Columns: []smartcols.Column{{Name: "id"}, {Name: "name"}}}
	if p.o.armID == "\x00" {
		t.Name = "arm-implementers"
	}
	for _, n := range list {
		t.Rows = append(t.Rows, &smartcols.Row{Cells: []string{fmt.Sprintf("%#x", n.id), n.name}})
	}
	p.table(t)
	return ""
}
