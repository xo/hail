package findmnt

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/mounts"
	"github.com/xo/hail/applets/internal/smartcols"
	"github.com/xo/hail/vfs"
)

// kind is the type of the values of a column.
type kind int

const (
	kindString kind = iota
	kindNumber
	// kindSize is a size, which is a string with a unit, or a number with
	// --bytes.
	kindSize
	// kindList is a list of strings with a newline between them.
	kindList
)

// kindNames gives the names of the kinds for --list-columns.
var kindNames = [...]string{"<string>", "<integer>", "<string|number>", "<string>"}

// column describes a column of findmnt.
type column struct {
	name string
	kind kind
	// right is true for a column on the right, and cut for one that a
	// narrow terminal cuts.
	right, cut bool
	// poll is true for a column that only --poll fills.
	poll bool
	help string
}

// columns holds the columns, in the order of util-linux.
var columns = []column{
	{name: "TARGET", help: "place of the mount"},
	{name: "ACTION", poll: true, help: "change that --poll saw"},
	{name: "AVAIL", kind: kindSize, right: true, help: "free size for a user"},
	{name: "FREQ", kind: kindNumber, right: true, help: "days between two runs of dump, only with --fstab"},
	{name: "FSROOT", help: "folder of the file system that the mount shows"},
	{name: "FSTYPE", help: "type of the file system"},
	{name: "FS-OPTIONS", cut: true, help: "options of the file system"},
	{name: "ID", kind: kindNumber, right: true, help: "number of the mount"},
	{name: "INO.AVAIL", right: true, help: "number of free inodes"},
	{name: "INO.TOTAL", right: true, help: "number of all inodes"},
	{name: "INO.USED", right: true, help: "number of inodes in use"},
	{name: "INO.USE%", right: true, help: "percent of the inodes in use"},
	{name: "LABEL", help: "label of the file system"},
	{name: "MAJ:MIN", help: "number of the device"},
	{name: "OLD-OPTIONS", poll: true, cut: true, help: "options before a change that --poll saw"},
	{name: "OLD-TARGET", poll: true, help: "place before a change that --poll saw"},
	{name: "OPTIONS", cut: true, help: "all the options"},
	{name: "OPT-FIELDS", help: "optional fields of mountinfo"},
	{name: "PARENT", kind: kindNumber, right: true, help: "number of the mount below"},
	{name: "PARTLABEL", help: "label of the partition"},
	{name: "PARTUUID", help: "UUID of the partition"},
	{name: "PASSNO", kind: kindNumber, right: true, help: "order of the checks of fsck, only with --fstab"},
	{name: "PROPAGATION", help: "where the mounts below the mount show"},
	{name: "SIZE", kind: kindSize, right: true, help: "size of the file system"},
	{name: "SOURCE", help: "device or name of the file system"},
	{name: "SOURCES", kind: kindList, help: "every device of the file system, of which hail knows one"},
	{name: "TID", kind: kindNumber, right: true, help: "number of the process whose table it is"},
	{name: "UNIQ-ID", kind: kindNumber, right: true, help: "64-bit number of the mount, which hail does not know"},
	{name: "USED", kind: kindSize, right: true, help: "size in use"},
	{name: "USE%", right: true, help: "percent of the size in use"},
	{name: "UUID", help: "UUID of the file system"},
	{name: "VFS-OPTIONS", cut: true, help: "options of the mount"},
}

// The sets of columns without -o.
var (
	defaultColumns = []string{"TARGET", "SOURCE", "FSTYPE", "OPTIONS"}
	dfColumns      = []string{"SOURCE", "FSTYPE", "SIZE", "USED", "AVAIL", "USE%", "TARGET"}
	dfiColumns     = []string{"SOURCE", "FSTYPE", "INO.TOTAL", "INO.USED", "INO.AVAIL", "INO.USE%", "TARGET"}
)

// columnID returns the index of the column name, in any case, or -1.
func columnID(name string) int {
	for i := range columns {
		if strings.EqualFold(columns[i].name, name) {
			return i
		}
	}
	return -1
}

// dataKind returns the type of the values of c.
func (f *finder) dataKind(c *column) smartcols.Kind {
	switch {
	case c.kind == kindNumber, c.kind == kindSize && f.bytes:
		return smartcols.Number
	case c.kind == kindList:
		return smartcols.Array
	}
	return smartcols.String
}

// findColumn returns the number of the column name and the type of its values
// for a filter.
func (f *finder) findColumn(name string) (int, smartcols.Kind, bool) {
	id := columnID(name)
	if id < 0 {
		return 0, smartcols.String, false
	}
	return id, f.dataKind(&columns[id]), true
}

// columnList returns the columns to show, from the flags.
func (f *finder) columnList() ([]int, error) {
	names := defaultColumns
	switch {
	case f.dfInodes:
		names = dfiColumns
	case f.df:
		names = dfColumns
	}
	var ids []int
	if f.outputAll {
		for i := range columns {
			if !columns[i].poll {
				ids = append(ids, i)
			}
		}
	} else {
		for _, n := range names {
			ids = append(ids, columnID(n))
		}
	}
	if !f.hasOutput {
		return ids, nil
	}
	list, more := strings.CutPrefix(f.output, "+")
	add, unknown, ok := smartcols.ParseList(list, 2*len(columns), columnID)
	switch {
	case unknown != "":
		return nil, fmt.Errorf("unknown column: %s", smartcols.Raw(unknown))
	case !ok:
		return nil, errReported
	}
	for _, id := range add {
		if columns[id].poll {
			return nil, &pollError{column: columns[id].name}
		}
	}
	if more {
		return append(ids, add...), nil
	}
	return add, nil
}

// write writes rows with the columns cols in the form of the flags.
func (f *finder) write(ctx context.Context, cols []int, rows []*node) {
	t := &smartcols.Table{Name: "filesystems", Shell: f.shell}
	tree := f.asTree()
	for _, id := range cols {
		c := &columns[id]
		col := smartcols.Column{Name: c.name, Kind: f.dataKind(c), Right: c.right, Cut: c.cut && !f.noTruncate}
		if c.name == "TARGET" && tree {
			col.Branch = true
			tree = false
		}
		t.Columns = append(t.Columns, col)
	}
	if tree {
		// Without the column TARGET there is no tree.
		rows = flatten(rows)
	}
	t.Rows = f.rows(ctx, cols, rows)
	f.writeTable(t)
}

// rows returns the rows of the nodes list.
func (f *finder) rows(ctx context.Context, cols []int, list []*node) []*smartcols.Row {
	var rows []*smartcols.Row
	for _, n := range list {
		if ctx.Err() != nil {
			return rows
		}
		v := &values{f: f, e: n.e}
		r := &smartcols.Row{Cells: make([]string, len(cols))}
		for i, id := range cols {
			r.Cells[i] = v.value(columns[id].name)
		}
		r.Kids = f.rows(ctx, cols, n.kids)
		rows = append(rows, r)
	}
	return rows
}

// writeTable writes t in the form of the flags.
func (f *finder) writeTable(t *smartcols.Table) {
	t.NoHeadings = t.NoHeadings || f.noHeadings
	t.UTF8 = f.inv.LocaleUTF8(applet.LCCtype)
	t.Tree = smartcols.ASCIITree
	if t.UTF8 && !f.ascii {
		t.Tree = smartcols.UTF8Tree
	}
	if ws, err := f.inv.TerminalSize(1); err == nil {
		t.Width = int(ws.Cols)
	}
	switch {
	case f.json:
		t.WriteJSON(f.out, smartcols.FormOf(f.inv.Env.Get("LIBSMARTCOLS_JSON")))
	case f.raw:
		t.WriteRaw(f.out)
	case f.pairs:
		t.WritePairs(f.out)
	default:
		t.WriteTable(f.out)
	}
}

// writeColumns writes the columns, their types and what they hold, for -H.
func (f *finder) writeColumns() {
	t := &smartcols.Table{
		Name: "findmnt-columns", NoHeadings: true,
		Columns: []smartcols.Column{{Name: "HOLDER", Right: true}, {Name: "TYPE"}, {Name: "DESCRIPTION"}},
	}
	for i := range columns {
		c := &columns[i]
		t.Rows = append(t.Rows, &smartcols.Row{Cells: []string{c.name, kindNames[c.kind], c.help}})
	}
	f.writeTable(t)
}

// values gives the values of the columns of one entry. It asks the system for
// the size and for the properties of the device at most once.
type values struct {
	f *finder
	e *entry
	// stat holds the numbers of the file system, once statRead is
	// true.
	stat     vfs.Statfs
	statErr  error
	statRead bool
	props    *mounts.Properties
}

// value returns the value of the column name, which is empty when the table
// does not know it.
func (v *values) value(name string) string {
	e := v.e
	switch name {
	case "TARGET":
		return e.Target
	case "SOURCE", "SOURCES":
		return v.source()
	case "FSTYPE":
		return e.Type
	case "OPTIONS":
		return e.options()
	case "VFS-OPTIONS":
		opts := e.Attrs
		if e.fstab {
			opts, _, _ = splitOptions(e.Attrs)
		}
		if v.f.vfsAll && e.Attrs != "" {
			return allOptions(opts)
		}
		return opts
	case "FS-OPTIONS":
		if e.fstab {
			_, opts, _ := splitOptions(e.Attrs)
			return opts
		}
		return e.Super
	case "FSROOT":
		if e.fstab {
			return ""
		}
		return e.Root
	case "FREQ", "PASSNO":
		switch {
		case !e.fstab:
			return ""
		case name == "FREQ":
			return strconv.Itoa(e.freq)
		}
		return strconv.Itoa(e.pass)
	case "ID", "PARENT", "PROPAGATION", "OPT-FIELDS", "MAJ:MIN":
		if e.numbered {
			return v.number(name)
		}
	case "TID":
		switch {
		case e.tid != 0:
			return strconv.Itoa(e.tid)
		case e.numbered && len(v.f.files) == 0:
			return strconv.Itoa(v.f.inv.PID())
		}
	case "UUID", "LABEL", "PARTUUID", "PARTLABEL":
		return v.property(name)
	case "SIZE", "USED", "AVAIL", "USE%", "INO.TOTAL", "INO.USED", "INO.AVAIL", "INO.USE%":
		return v.size(name)
	}
	return ""
}

// number returns the value of a column that only mountinfo has.
func (v *values) number(name string) string {
	switch e := v.e; name {
	case "ID":
		return strconv.Itoa(e.ID)
	case "PARENT":
		return strconv.Itoa(e.Parent)
	case "PROPAGATION":
		return mounts.Propagation(e.fields)
	case "OPT-FIELDS":
		return e.fields
	case "MAJ:MIN":
		if e.Major == 0 && e.Minor == 0 {
			return ""
		}
		if v.f.raw || v.f.pairs || v.f.json {
			return fmt.Sprintf("%d:%d", e.Major, e.Minor)
		}
		// In a table the colons are below each other.
		return fmt.Sprintf("%3d:%-3d", e.Major, e.Minor)
	}
	return ""
}

// source returns the source, with the folder of the file system when the
// mount shows only that folder.
func (v *values) source() string {
	e, f := v.e, v.f
	s := e.Source
	_, _, tag := mounts.SplitTag(s)
	switch {
	case tag && f.evaluate:
		s, _ = f.device(s)
	case !tag && f.showCanonical && strings.HasPrefix(s, "/"):
		s = f.canonical(s)
	}
	if !f.noRoot && e.Root != "" && e.Root != "/" {
		s += "[" + e.Root + "]"
	}
	return s
}

// property returns the property name of the device of the entry.
func (v *values) property(name string) string {
	if v.props == nil {
		v.props = &mounts.Properties{}
		if dev, ok := v.f.device(v.e.Source); ok && strings.HasPrefix(dev, "/") {
			*v.props = mounts.DeviceProperties(v.f.inv, dev)
		}
		// A tag gives its own value, also when no device has it.
		switch tag, value, _ := mounts.SplitTag(v.e.Source); tag {
		case "UUID":
			v.props.UUID = value
		case "LABEL":
			v.props.Label = value
		case "PARTUUID":
			v.props.PartUUID = value
		case "PARTLABEL":
			v.props.PartLabel = value
		}
	}
	switch name {
	case "UUID":
		return v.props.UUID
	case "LABEL":
		return v.props.Label
	case "PARTUUID":
		return v.props.PartUUID
	default:
		return v.props.PartLabel
	}
}

// size returns the value of a column of the size or of the inodes. It is
// empty when the system does not give the numbers.
func (v *values) size(name string) string {
	if !v.statRead {
		v.statRead = true
		v.stat, v.statErr = v.f.statfs(v.e.Target)
	}
	if v.statErr != nil {
		return ""
	}
	st, unit := &v.stat, uint64(max(v.stat.Frsize, 1))
	switch name {
	case "SIZE":
		return v.bytes(unit * st.Blocks)
	case "USED":
		return v.bytes(unit * (st.Blocks - st.Bfree))
	case "AVAIL":
		return v.bytes(unit * st.Bavail)
	case "USE%":
		return percent(st.Blocks-st.Bfree, st.Blocks)
	case "INO.TOTAL":
		return strconv.FormatUint(st.Files, 10)
	case "INO.USED":
		return strconv.FormatUint(st.Files-st.Ffree, 10)
	case "INO.AVAIL":
		return strconv.FormatUint(st.Ffree, 10)
	default:
		return percent(st.Files-st.Ffree, st.Files)
	}
}

// bytes returns the size n with a unit, or in bytes with -b.
func (v *values) bytes(n uint64) string {
	if v.f.bytes || n == 0 {
		return strconv.FormatUint(n, 10)
	}
	return v.f.numbers.Swap(smartcols.Size(n))
}

// percent returns n of all in percent, or "-" when all is 0.
func percent(n, all uint64) string {
	if all == 0 {
		return "-"
	}
	return fmt.Sprintf("%.0f%%", float64(n)/float64(all)*100)
}
