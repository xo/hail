package losetup

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strconv"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/loops"
	"github.com/xo/hail/applets/internal/smartcols"
	"github.com/xo/hail/vfs"
)

// row is what the table shows of a device.
type row struct {
	loops.Device
	applet.LoopStatus
	// name is the path of the device, with a note when /dev lost it.
	name string
	// known is true when the device told its status.
	known bool
}

// column is a column of the table.
type column struct {
	smartcols.Column
	value func(*row) string
}

func number(name string, hint int, value func(*row) string) column {
	return column{smartcols.Column{Name: name, Kind: smartcols.Number, Right: true, Hint: hint}, value}
}

func boolean(name string, value func(*row) bool) column {
	return column{smartcols.Column{Name: name, Kind: smartcols.Bool, Right: true}, func(r *row) string {
		if value(r) {
			return "1"
		}
		return "0"
	}}
}

func words(name string, value func(*row) string) column {
	return column{smartcols.Column{Name: name}, value}
}

// inUse returns s for a device with a file, and "" for another one.
func (r *row) inUse(s string) string {
	if !r.InUse {
		return ""
	}
	return s
}

// status returns s for a device that told its status, and "" for another one.
func (r *row) status(s string) string {
	if !r.known {
		return ""
	}
	return s
}

// part returns one of the two numbers of the device.
func (r *row) part(i int) string {
	major, minor, _ := strings.Cut(r.Number, ":")
	return [...]string{major, minor}[i]
}

// columns holds the columns in the order of --output-all.
var columns = []column{
	words("NAME", func(r *row) string { return r.name }),
	boolean("AUTOCLEAR", func(r *row) bool { return r.Autoclear }),
	words("BACK-FILE", func(r *row) string { return r.File }),
	number("BACK-INO", 4, func(r *row) string { return r.status(strconv.FormatUint(r.Inode, 10)) }),
	words("BACK-MAJ:MIN", func(r *row) string { return r.status(fmt.Sprintf("%d:%d", r.Major, r.Minor)) }),
	number("BACK-MAJ", 4, func(r *row) string { return r.status(strconv.FormatUint(uint64(r.Major), 10)) }),
	number("BACK-MIN", 4, func(r *row) string { return r.status(strconv.FormatUint(uint64(r.Minor), 10)) }),
	words("MAJ:MIN", func(r *row) string { return r.Number }),
	number("MAJ", 4, func(r *row) string { return r.part(0) }),
	number("MIN", 4, func(r *row) string { return r.part(1) }),
	number("OFFSET", 5, func(r *row) string { return r.inUse(strconv.FormatUint(r.Offset, 10)) }),
	boolean("PARTSCAN", func(r *row) bool { return r.PartScan }),
	words("REF", func(r *row) string { return r.Ref }),
	boolean("RO", func(r *row) bool { return r.ReadOnly }),
	number("SIZELIMIT", 5, func(r *row) string { return r.inUse(strconv.FormatUint(r.SizeLimit, 10)) }),
	boolean("DIO", func(r *row) bool { return r.DirectIO }),
	number("LOG-SEC", 4, func(r *row) string { return r.Sector }),
}

// standard holds the columns of --list in their order.
var standard = [...]string{"NAME", "SIZELIMIT", "OFFSET", "AUTOCLEAR", "RO", "BACK-FILE", "DIO", "LOG-SEC"}

// columnNames returns the names of the columns, for the help.
func columnNames() string {
	names := make([]string, len(columns))
	for i, c := range columns {
		names[i] = c.Name
	}
	return strings.Join(names, ", ")
}

// columnID returns the index of the column with the name, or -1. The case of
// the name does not count.
func columnID(name string) int {
	for i, c := range columns {
		if strings.EqualFold(c.Name, name) {
			return i
		}
	}
	return -1
}

// chosen returns the columns to show.
func (o *options) chosen() ([]int, error) {
	var cols []int
	if o.allColumns {
		for i := range columns {
			cols = append(cols, i)
		}
	} else {
		for _, name := range standard {
			cols = append(cols, columnID(name))
		}
	}
	if !o.hasColumns {
		return cols, nil
	}
	list, add := strings.CutPrefix(o.columns, "+")
	if !add {
		cols = nil
	}
	ids, unknown, ok := smartcols.ParseList(list, 2*len(columns)-len(cols), columnID)
	switch {
	case unknown != "":
		return nil, fmt.Errorf("unknown column: %s", unknown)
	case !ok:
		return nil, errors.New("no columns")
	}
	return append(cols, ids...), nil
}

// row reads what the table shows of the device d.
func (c *caller) row(d loops.Device) *row {
	r := &row{Device: d, name: d.Path()}
	if c.lost(&d) {
		r.name += " (lost)"
	} else if d.InUse && c.inv.Host.Loops != nil {
		if s, err := c.inv.Host.Loops.Status(d.Path()); err == nil {
			r.LoopStatus, r.known = s, true
		}
	}
	return r
}

// line returns r in the old format, which --all writes without --list.
func (r *row) line() string {
	s := fmt.Sprintf("%s: []: (%s)", r.name, r.File)
	if r.known {
		// The number of the device is written as stat(2) gives it.
		dev := uint64(r.Minor)&0xff | uint64(r.Major)&0xfff<<8 | uint64(r.Minor)&^0xff<<12
		s = fmt.Sprintf("%s: [%04d]:%d (%s)", r.name, dev, r.Inode, r.File)
	}
	if r.Offset != 0 {
		s += fmt.Sprintf(", offset %d", r.Offset)
	}
	if r.SizeLimit != 0 {
		s += fmt.Sprintf(", sizelimit %d", r.SizeLimit)
	}
	return s
}

// showAll shows the devices with a file, or those of the file of --associated.
func (c *caller) showAll() int {
	var same func(*row) bool
	if c.hasAssociated {
		if same = c.sameFile(); same == nil {
			return 0
		}
	}
	list, err := loops.List(c.inv)
	if err != nil {
		return c.fail("cannot list the loop devices: %s", text(err))
	}
	var rows []*row
	for _, d := range list {
		r := c.row(d)
		if same != nil && (!same(r) || c.hasOffset && c.offset != r.Offset) {
			continue
		}
		rows = append(rows, r)
	}
	return c.write(rows)
}

// sameFile returns the function that reports whether a device has the file of
// --associated. It is nil when there is no such file.
func (c *caller) sameFile() func(*row) bool {
	p := c.canonical(c.associated)
	info, err := c.inv.Stat(p)
	if err != nil {
		return nil
	}
	st, ok := vfs.StatOf(info)
	return func(r *row) bool {
		if r.known && ok {
			// The device knows its file by a number, which stays when another
			// file takes the path.
			major := uint32(st.Dev>>8&0xfff | st.Dev>>32&^0xfff)
			minor := uint32(st.Dev&0xff | st.Dev>>12&^0xff)
			return r.Inode == st.Ino && r.Major == major && r.Minor == minor
		}
		return r.File == p
	}
}

// showOne shows the device that an operand names.
func (c *caller) showOne(device string) int {
	name := deviceName(device)
	p := c.canonical(name)
	dir, base := path.Split(p)
	d := loops.Device{Name: strings.TrimPrefix(p, "/dev/")}
	if dir == "/dev/" && strings.HasPrefix(base, "loop") {
		d = loops.Get(c.inv, base)
	}
	if !d.InUse && !c.list {
		err := error(syscall.ENXIO)
		if _, missing := c.inv.Stat(p); missing != nil {
			err = missing
		} else if d.Number == "" {
			err = syscall.ENOTTY
		}
		return c.fail("%s: %s", c.show(name), text(err))
	}
	if d.Number == "" {
		// This is no loop device, and the table has nothing to say about it.
		return c.fail("%s: %s", c.show(name), text(fs.ErrNotExist))
	}
	return c.write([]*row{c.row(d)})
}

// write writes the rows in the format of the flags.
func (c *caller) write(rows []*row) int {
	if !c.list {
		for _, r := range rows {
			c.out.WriteString(r.line() + "\n")
		}
		return 0
	}
	cols, err := c.chosen()
	if err != nil {
		return c.fail("%s", c.show(err.Error()))
	}
	t := &smartcols.Table{Name: "loopdevices", NoHeadings: c.noHeadings, UTF8: c.inv.LocaleUTF8(applet.LCCtype)}
	for _, id := range cols {
		t.Columns = append(t.Columns, columns[id].Column)
	}
	aligned := !c.json && !c.raw
	for _, r := range rows {
		cells := make([]string, len(cols))
		for i, id := range cols {
			cells[i] = columns[id].value(r)
			if name := columns[id].Name; aligned && strings.HasSuffix(name, "MAJ:MIN") {
				if major, minor, ok := strings.Cut(cells[i], ":"); ok {
					cells[i] = fmt.Sprintf("%3s:%-3s", major, minor)
				}
			}
		}
		t.Rows = append(t.Rows, &smartcols.Row{Cells: cells})
	}
	switch {
	case c.json:
		t.WriteJSON(c.out, smartcols.FormOf(c.inv.Env.Get("LIBSMARTCOLS_JSON")))
	case c.raw:
		t.WriteRaw(c.out)
	default:
		t.WriteTable(c.out)
	}
	return 0
}
