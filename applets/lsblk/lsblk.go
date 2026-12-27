// Package lsblk is the applet lsblk, which follows lsblk of util-linux 2.42
// (D51). It reads the block devices from /sys/block and /sys/dev/block, the
// mounts from /proc/self/mountinfo, the swaps from /proc/swaps and the
// properties of udev from /run/udev/data, through the file system of the
// invocation. With --sysroot it reads the same files under a folder, and the
// properties from the file dev/NAME there, as util-linux does. It probes no
// device, as blkid would.
//
// macOS, the BSD systems and Windows have no /sys. There lsblk shows what the
// part Blocks of the host knows, which is less: see host.go.
package lsblk

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/smartcols"
	"github.com/xo/ox"
)

// Lsblk is the applet lsblk.
var Lsblk = &applet.Command{Name: "lsblk", Run: run}

// The exit statuses of lsblk for its operands: each failed, or some failed.
const (
	exitAllFailed = 32
	exitSomeOK    = 64
)

// options holds the flags of lsblk.
type options struct {
	all, bytes, nodeps, ascii, json, list bool
	noHeadings, paths, raw, pairs, shell  bool
	// scsi, nvme and virtio keep only the devices of that transport.
	scsi, nvme, virtio bool
	listColumns        bool
	// columns holds the columns that the flags of a set of columns gave.
	columns []int
	// output is the list of -o, which replaces the columns, or adds to
	// them when it starts with '+'.
	output    string
	hasOutput bool
	// majors holds the major numbers of -I or -e, and include tells which.
	majors    []uint64
	hasMajors bool
	include   bool
	sysroot   string
	// filter is that of -Q, and highlight that of --highlight. counters holds
	// the filters of --ct-filter, each with the counters of --ct after it.
	filter, highlight *smartcols.Filter
	counters          []*smartcols.Filter
	// seen holds the first flag of each group of excl.
	seen        [len(excl)]byte
	unsupported string
}

// excl holds the groups of flags that cannot be combined, as util-linux
// gives them.
var excl = [...]string{"DO", "Ie", "JPr", "OS", "Of", "Om", "Oo", "Ot", "PTlr"}

// longNames holds the long names of the flags of excl.
var longNames = map[byte]string{
	'D': "discard", 'I': "include", 'J': "json", 'O': "output-all", 'P': "pairs",
	'S': "scsi", 'T': "tree", 'e': "exclude", 'f': "fs", 'l': "list",
	'm': "perms", 'o': "output", 'r': "raw", 't': "topology",
}

// check stops the parse when the flag c is in a group of excl with a flag
// that came before it.
func (o *options) check(inv *applet.Invocation, c byte) error {
	for i, g := range excl {
		if strings.IndexByte(g, c) < 0 {
			continue
		}
		switch o.seen[i] {
		case 0:
			o.seen[i] = c
		case c:
		default:
			inv.Errorf("options --%s and --%s cannot be combined", longNames[o.seen[i]], longNames[c])
			return &applet.Stop{Status: 1}
		}
	}
	return nil
}

// addColumns adds the columns names to the columns of the flags, each
// once.
func (o *options) addColumns(names ...string) {
	for _, n := range names {
		if id := columnID(n); !slices.Contains(o.columns, id) {
			o.columns = append(o.columns, id)
		}
	}
}

// run runs lsblk.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	var o options
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:        "list the block devices",
		Operands:     "[DEVICE...]",
		HelpShort:    "h",
		VersionShort: "V",
		Flags:        o.flags(inv),
	})
	if !ok {
		return res
	}
	if o.unsupported != "" {
		inv.Errorf("%s is not supported by this lsblk", o.unsupported)
		return applet.Exit(1)
	}
	if o.listColumns {
		return listColumns(inv)
	}
	cols, st := o.columnList(inv)
	if st >= 0 {
		return applet.Exit(st)
	}
	if !o.bind(inv) {
		return applet.Exit(1)
	}
	hostBlocks := inv.Host.Blocks != nil && o.sysroot == ""
	if !o.all && !o.hasMajors && !hostBlocks {
		// The RAM disks of Linux are hidden by default. The major number 1
		// is that of every disk on macOS.
		o.majors, o.hasMajors = []uint64{1}, true
	}
	r := newReader(inv, &o)
	if hostBlocks {
		if err := r.readHost(); err != nil {
			inv.Errorf("%s", applet.ErrorText(applet.Unwrap(err)))
			return applet.Exit(exitAllFailed)
		}
	}
	var roots []*device
	failed := 0
	if len(operands) > 0 {
		for _, arg := range operands {
			if ctx.Err() != nil {
				return applet.Canceled(ctx)
			}
			d := r.operand(arg)
			if d == nil {
				failed++
				continue
			}
			if r.kept(d) {
				roots = append(roots, d)
			}
		}
	} else {
		var err error
		if roots, err = r.roots(ctx); err != nil {
			if ctx.Err() != nil {
				return applet.Canceled(ctx)
			}
			inv.Errorf("%s", applet.ErrorText(err))
			return applet.Exit(exitAllFailed)
		}
	}
	sortDevices(roots)
	w := newWriter(inv, r, cols)
	if err := w.write(ctx, roots); err != nil {
		if ctx.Err() != nil {
			return applet.Canceled(ctx)
		}
		if _, ok := errors.AsType[*filterError](err); ok {
			inv.Errorf("%s", err)
			return applet.Exit(1)
		}
		return inv.WriteError(err)
	}
	switch {
	case failed > 0 && failed == len(operands):
		return applet.Exit(exitAllFailed)
	case failed > 0:
		return applet.Exit(exitSomeOK)
	}
	return applet.Exit(0)
}

// flags returns the flags of lsblk, which fill o.
func (o *options) flags(inv *applet.Invocation) *ox.FlagSet {
	// flag returns a hook that checks the flag c and then runs f.
	flag := func(c byte, f func()) func(*ox.Context) error {
		return func(*ox.Context) error {
			if err := o.check(inv, c); err != nil {
				return err
			}
			f()
			return nil
		}
	}
	// refuse returns a hook that keeps the first flag that hail does not
	// support, after it checks the flag c of excl, when c is not 0.
	refuse := func(name string, c byte) func(*ox.Context) error {
		return func(*ox.Context) error {
			if c != 0 {
				if err := o.check(inv, c); err != nil {
					return err
				}
			}
			if o.unsupported == "" {
				o.unsupported = name
			}
			return nil
		}
	}
	refuseValue := func(name string) func(*ox.Context, string) error {
		return func(c *ox.Context, _ string) error {
			return refuse(name, 0)(c)
		}
	}
	// filter returns a hook that reads a filter for f.
	filter := func(f func(*smartcols.Filter)) func(*ox.Context, string) error {
		return func(_ *ox.Context, s string) error {
			x, err := smartcols.ParseFilter(s, inv.LocaleUTF8(applet.LCCtype))
			if err != nil {
				inv.Errorf("%s", err)
				return &applet.Stop{Status: 1}
			}
			f(x)
			return nil
		}
	}
	majors := func(c byte, include bool) func(*ox.Context, string) error {
		return func(_ *ox.Context, s string) error {
			if err := o.check(inv, c); err != nil {
				return err
			}
			list, msg := parseMajors(s)
			if msg != "" {
				inv.Errorf("%s", msg)
				return &applet.Stop{Status: 1}
			}
			o.majors, o.hasMajors, o.include = list, true, include
			return nil
		}
	}
	return ox.Flags().
		Hook("noempty", "do not print empty devices, which hail does not do", refuse("-A", 0), ox.Short("A")).
		Hook("discard", "show the discard capabilities", flag('D', func() {
			o.addColumns("NAME", "DISC-ALN", "DISC-GRAN", "DISC-MAX", "DISC-ZERO")
		}), ox.Short("D")).
		Var("dedup", "remove the lines with the same COLUMN, which hail does not do", ox.HookT, ox.Short("E"), ox.Spec("COLUMN"), ox.Default(refuseValue("-E"))).
		Var("include", "show only the devices of the major numbers in LIST", ox.HookT, ox.Short("I"), ox.Spec("LIST"), ox.Default(majors('I', true))).
		Hook("json", "write JSON", flag('J', func() { o.json = true }), ox.Short("J")).
		Hook("merge", "group the parents of a subtree, which hail does not do", refuse("-M", 0), ox.Short("M")).
		Hook("output-all", "show every column", flag('O', func() {
			o.columns = o.columns[:0]
			for i := range columns {
				o.columns = append(o.columns, i)
			}
		}), ox.Short("O")).
		Hook("pairs", "write NAME=\"VALUE\" pairs", flag('P', func() { o.pairs = true }), ox.Short("P")).
		Var("filter", "show only the lines for which EXPR is true", ox.HookT, ox.Short("Q"), ox.Spec("EXPR"), ox.Default(filter(func(f *smartcols.Filter) { o.filter = f }))).
		Var("highlight", "color the lines for which EXPR is true", ox.HookT, ox.Spec("EXPR"), ox.Default(filter(func(f *smartcols.Filter) { o.highlight = f }))).
		Var("ct-filter", "let the counters after this flag see only the lines for which EXPR is true", ox.HookT, ox.Spec("EXPR"), ox.Default(filter(func(f *smartcols.Filter) { o.counters = append(o.counters, f) }))).
		Var("ct", "count the lines, or give the count, min, max or sum of COLUMN", ox.HookT, ox.Spec("NAME[:COLUMN[:FUNC]]"), ox.Default(func(_ *ox.Context, s string) error {
			c, err := smartcols.ParseCounter(s)
			if err != nil {
				inv.Errorf("%s", err)
				return &applet.Stop{Status: 1}
			}
			if len(o.counters) == 0 {
				o.counters = append(o.counters, &smartcols.Filter{})
			}
			f := o.counters[len(o.counters)-1]
			f.Counters = append(f.Counters, c)
			return nil
		})).
		Hook("scsi", "show the SCSI devices", flag('S', func() {
			o.nodeps, o.scsi = true, true
			o.addColumns("NAME", "HCTL", "TYPE", "VENDOR", "MODEL", "REV", "SERIAL", "TRAN")
		}), ox.Short("S")).
		Hook("nvme", "show the NVMe devices", func(*ox.Context) error {
			o.nodeps, o.nvme = true, true
			o.addColumns("NAME", "TYPE", "MODEL", "SERIAL", "REV", "TRAN", "RQ-SIZE", "MQ")
			return nil
		}, ox.Short("N")).
		Hook("virtio", "show the virtio devices", func(*ox.Context) error {
			o.nodeps, o.virtio = true, true
			o.addColumns("NAME", "TYPE", "TRAN", "SIZE", "RQ-SIZE", "MQ")
			return nil
		}, ox.Short("v")).
		Hook("tree", "write a tree, which is the default, and which hail does only by NAME", refuse("-T", 'T'), ox.Short("T")).
		Bool("all", "show every device, also the empty ones and the RAM disks", ox.Short("a"), ox.Bind(&o.all)).
		Bool("bytes", "show the sizes in bytes", ox.Short("b"), ox.Bind(&o.bytes)).
		Bool("nodeps", "show no holders and no partitions", ox.Short("d"), ox.Bind(&o.nodeps)).
		Var("exclude", "hide the devices of the major numbers in LIST", ox.HookT, ox.Short("e"), ox.Spec("LIST"), ox.Default(majors('e', false))).
		Hook("fs", "show the file systems", flag('f', func() {
			o.addColumns("NAME", "FSTYPE", "FSVER", "LABEL", "UUID", "FSAVAIL", "FSUSE%", "MOUNTPOINTS")
		}), ox.Short("f")).
		Hook("hyperlink", "write the paths as links, which hail does not do", refuse("--hyperlink", 0)).
		Bool("ascii", "draw the tree with ASCII characters", ox.Short("i"), ox.Bind(&o.ascii)).
		Hook("list", "write a list", flag('l', func() { o.list = true }), ox.Short("l")).
		Hook("perms", "show the owners and the modes", flag('m', func() {
			o.addColumns("NAME", "SIZE", "OWNER", "GROUP", "MODE")
		}), ox.Short("m")).
		Bool("noheadings", "write no line of headings", ox.Short("n"), ox.Bind(&o.noHeadings)).
		Var("output", "show the columns in LIST", ox.HookT, ox.Short("o"), ox.Spec("LIST"), ox.Default(func(_ *ox.Context, s string) error {
			if err := o.check(inv, 'o'); err != nil {
				return err
			}
			o.output, o.hasOutput = s, true
			return nil
		})).
		Bool("paths", "show the whole path of each device", ox.Short("p"), ox.Bind(&o.paths)).
		Hook("raw", "write raw lines", flag('r', func() { o.raw = true }), ox.Short("r")).
		Hook("inverse", "show the dependencies upside down, which hail does not do", refuse("-s", 0), ox.Short("s")).
		Hook("topology", "show the topology", flag('t', func() {
			o.addColumns("NAME", "ALIGNMENT", "MIN-IO", "OPT-IO", "PHY-SEC", "LOG-SEC", "ROTA", "SCHED", "RQ-SIZE", "RA", "WSAME")
		}), ox.Short("t")).
		Var("width", "fit the lines to NUM columns, which hail does not do", ox.HookT, ox.Short("w"), ox.Spec("NUM"), ox.Default(refuseValue("-w"))).
		Var("sort", "sort the lines by COLUMN, which hail does not do", ox.HookT, ox.Short("x"), ox.Spec("COLUMN"), ox.Default(refuseValue("-x"))).
		Bool("shell", "name the columns as variables of the shell", ox.Short("y"), ox.Bind(&o.shell)).
		Hook("zoned", "show the zones", func(*ox.Context) error {
			o.addColumns("NAME", "ZONED", "ZONE-SZ", "ZONE-NR", "ZONE-AMAX", "ZONE-OMAX", "ZONE-APP", "ZONE-WGRAN")
			return nil
		}, ox.Short("z")).
		String("sysroot", "read the system under DIR", ox.Spec("DIR"), ox.Bind(&o.sysroot)).
		Var("properties-by", "the ways to read the properties, which hail does not choose", ox.HookT, ox.Spec("LIST"), ox.Default(refuseValue("--properties-by"))).
		Bool("list-columns", "list the columns", ox.Short("H"), ox.Bind(&o.listColumns))
}

// columnList returns the columns to show, from the flags and -o. It returns
// a status of 0 or more when lsblk must stop with it.
func (o *options) columnList(inv *applet.Invocation) ([]int, int) {
	cols := o.columns
	if len(cols) == 0 {
		for _, n := range []string{"NAME", "MAJ:MIN", "RM", "SIZE", "RO", "TYPE", "MOUNTPOINTS"} {
			cols = append(cols, columnID(n))
		}
	}
	if o.hasOutput {
		list := o.output
		if strings.HasPrefix(list, "+") {
			list = list[1:]
		} else {
			cols = nil
		}
		ids, name, ok := parseColumns(list, 2*len(columns)-len(cols))
		switch {
		case name != "":
			inv.Errorf("unknown column: %s", name)
			return nil, 1
		case !ok:
			return nil, 1
		}
		cols = append(slices.Clip(cols), ids...)
	}
	return cols, -1
}

// parseColumns reads the names of the list of -o, as string_to_idarray of
// util-linux does, up to max names. It returns the name that names no
// column, or false for a list that it cannot read, as an empty one. An empty
// name in the middle of the list makes it unreadable, and a ',' at its end
// joins the last name.
func parseColumns(list string, max int) ([]int, string, bool) {
	if list == "" {
		return nil, "", false
	}
	var ids []int
	begin := -1
	for i := 0; i < len(list); i++ {
		if len(ids) >= max {
			return nil, "", false
		}
		if begin < 0 {
			begin = i
		}
		end := -1
		if list[i] == ',' {
			end = i
		}
		if i+1 == len(list) {
			end = i + 1
		}
		if end < 0 {
			continue
		}
		if end <= begin {
			return nil, "", false
		}
		id := columnID(list[begin:end])
		if id < 0 {
			return nil, list[begin:end], false
		}
		ids = append(ids, id)
		begin = -1
	}
	return ids, "", true
}

// parseMajors reads the list of major numbers of -I or -e, as strtoul
// reads each, and returns the message of an error.
func parseMajors(s string) ([]uint64, string) {
	var list []uint64
	for str := s; str != ""; {
		n, rest, ok, over := strtoul(str)
		if !ok || rest != "" && rest[0] != ',' {
			return nil, fmt.Sprintf("failed to parse list '%s'", s)
		}
		if over {
			return nil, fmt.Sprintf("failed to parse list '%s': %s", s, applet.ErrorText(syscall.ERANGE))
		}
		list = append(list, n)
		if len(list) == 256 {
			return nil, "the list of excluded devices is too large (limit is 256 devices)"
		}
		if rest == "" {
			break
		}
		str = rest[1:]
	}
	return list, ""
}

// strtoul reads a number in base 10 at the start of s as strtoul(3) does,
// with the blanks and the sign before it. It returns the rest of s, false
// when s starts with no number, and true for over when the number is past
// the range of 64 bits.
func strtoul(s string) (n uint64, rest string, ok, over bool) {
	i := 0
	for i < len(s) && (s[i] == ' ' || s[i] >= '\t' && s[i] <= '\r') {
		i++
	}
	neg := false
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		neg = s[i] == '-'
		i++
	}
	start := i
	for ; i < len(s) && s[i] >= '0' && s[i] <= '9'; i++ {
		d := uint64(s[i] - '0')
		if n > (1<<64-1-d)/10 {
			over = true
		}
		n = n*10 + d
	}
	if i == start {
		return 0, s, false, false
	}
	if over {
		return 1<<64 - 1, s[i:], true, true
	}
	if neg {
		n = -n
	}
	return n, s[i:], true, false
}

// listColumns writes the columns, their types and what they hold, for -H.
func listColumns(inv *applet.Invocation) applet.Result {
	nameW, typeW := 0, 0
	for _, c := range columns {
		nameW = max(nameW, len(c.name))
		typeW = max(typeW, len(c.typeName()))
	}
	var b strings.Builder
	for _, c := range columns {
		help := c.help
		if c.kind == kindSize {
			help += ", use <number> if --bytes is given"
		}
		fmt.Fprintf(&b, "%*s %-*s %s\n", nameW, c.name, typeW, c.typeName(), help)
	}
	if _, err := inv.Stdout.Write([]byte(b.String())); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(0)
}
