// Package size is the applet size, which follows size of GNU binutils 2.47
// (D51, W337). It shows how many bytes of code and of data object files,
// programs, libraries and archives hold, in the formats ELF, Mach-O and PE.
package size

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strconv"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/arfile"
	"github.com/xo/hail/applets/internal/objcli"
	"github.com/xo/hail/applets/internal/objfile"
	"github.com/xo/ox"
)

// Size is the applet size.
var Size = &applet.Command{Name: "size", Run: run}

// The formats of the output.
const (
	formatBerkeley = 'b'
	formatSysV     = 's'
	formatGNU      = 'g'
)

// The statuses after an error.
const (
	// statusMember follows a member of a thin archive that is not there.
	statusMember = 2
	// statusFormat follows a file that is not an object file.
	statusFormat = 3
)

// meter runs one command line.
type meter struct {
	inv *applet.Invocation
	out *bufio.Writer
	p   *objcli.Printer

	format         byte
	base           int
	common, totals bool

	// head is true after the titles of the columns.
	head bool
	// text, data and bss are the sums of all files.
	text, data, bss uint64
	status          int
}

// spec returns the flags, which set m.
func (m *meter) spec() applet.Spec {
	set := func(f byte) func(*ox.Context) { return func(*ox.Context) { m.format = f } }
	base := func(n int) func(*ox.Context) { return func(*ox.Context) { m.base = n } }
	return applet.Spec{
		Usage:        "show how large the parts of object files are",
		Operands:     "[FILE]...",
		HelpShort:    "h",
		VersionShort: "V",
		Flags: ox.Flags().
			Hook("A", "show each section, as size of System V does", set(formatSysV), ox.Short("A"), ox.ShortOnly()).
			Hook("B", "show the code, the data and the memory without data in one line, which is the default", set(formatBerkeley), ox.Short("B"), ox.ShortOnly()).
			Hook("G", "show one line, and count constants as data", set(formatGNU), ox.Short("G"), ox.ShortOnly()).
			Var("format", "use the format FORMAT: sysv, berkeley or gnu", ox.HookT, ox.Spec("FORMAT"),
				ox.Default(func(_ *ox.Context, s string) error {
					switch s[:min(len(s), 1)] {
					case "s", "S":
						m.format = formatSysV
					case "b", "B":
						m.format = formatBerkeley
					case "g", "G":
						m.format = formatGNU
					default:
						objcli.Messagef(m.inv, "invalid argument to --format: %s", s)
						return &applet.Stop{Status: 1, Usage: true}
					}
					return nil
				})).
			Hook("o", "write the numbers in base 8", base(8), ox.Short("o"), ox.ShortOnly()).
			Hook("d", "write the numbers in base 10, which is the default", base(10), ox.Short("d"), ox.ShortOnly()).
			Hook("x", "write the numbers in base 16", base(16), ox.Short("x"), ox.ShortOnly()).
			Var("radix", "write the numbers in the base RADIX: 8, 10 or 16", ox.HookT, ox.Spec("RADIX"),
				ox.Default(func(_ *ox.Context, s string) error {
					switch s {
					case "8", "10", "16":
						m.base, _ = strconv.Atoi(s)
						return nil
					}
					objcli.Messagef(m.inv, "Invalid radix: %s", s)
					return &applet.Stop{Status: 1}
				})).
			Bool("common", "also count the common symbols", ox.Bind(&m.common)).
			Bool("totals", "write the sum of all files", ox.Short("t"), ox.Bind(&m.totals)).
			String("target", "ignored, because hail finds the format itself", ox.Spec("NAME")).
			Bool("f", "ignored", ox.Short("f"), ox.ShortOnly()).
			Hook("v", "the same as --version", func(*ox.Context) error {
				m.inv.WriteVersion()
				return &applet.Stop{}
			}, ox.Short("v"), ox.ShortOnly(), ox.Hidden(true)),
	}
}

// run runs size.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	inv.Args = objcli.Expand(inv, inv.Args)
	m := &meter{inv: inv, out: bufio.NewWriterSize(inv.Stdout, 32*1024), p: objcli.NewPrinter(inv), format: formatBerkeley, base: 10}
	files, res, ok := inv.Parse(m.spec())
	if !ok {
		return res
	}
	if len(files) == 0 {
		files = []string{"a.out"}
	}
	for _, name := range files {
		if ctx.Err() != nil {
			return applet.Canceled(ctx)
		}
		m.file(ctx, name)
		if err := m.out.Flush(); err != nil {
			return inv.WriteError(err)
		}
	}
	if ctx.Err() != nil {
		return applet.Canceled(ctx)
	}
	if m.totals && m.format != formatSysV {
		// The sum has no titles of its own.
		m.head = true
		m.line(m.text, m.data, m.bss, "(TOTALS)")
	}
	if err := m.out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(m.status)
}

// messagef writes a message, after the output that comes before it.
func (m *meter) messagef(status int, format string, args ...any) {
	_ = m.out.Flush()
	objcli.Messagef(m.inv, format, args...)
	m.status = status
}

// file measures the file or the archive name.
func (m *meter) file(ctx context.Context, name string) {
	src, f, err := objcli.Open(m.inv, name)
	if err != nil {
		objcli.OpenError(m.inv, name, err)
		m.status = 1
		return
	}
	defer func() { _ = f.Close() }()
	if parts, ok := objfile.Universal(src); ok {
		for _, p := range parts {
			m.object(p.Src, p.Name, name)
		}
		return
	}
	if !objfile.IsArchive(src) {
		m.object(src, name, "")
		return
	}
	r, ok := f.(io.ReaderAt)
	if !ok {
		return
	}
	a, err := arfile.Read(r, int64(src.Size()))
	if err != nil {
		m.messagef(1, "%s: %s", name, err)
		return
	}
	for _, x := range a.Members {
		if ctx.Err() != nil {
			return
		}
		part, file, done, err := objcli.Member(m.inv, name, src, a, x)
		if err != nil {
			m.messagef(statusMember, "%s: %s", name, applet.ErrorText(err))
			return
		}
		m.object(part, file, name)
		done()
	}
}

// object measures the object file src with the name name, which is a member of
// the archive archive, unless that is "".
func (m *meter) object(src objfile.Source, name, archive string) {
	f, err := objfile.Open(src)
	if err != nil {
		m.messagef(statusFormat, "%s: %s", name, err)
		return
	}
	if f.Cut {
		_ = m.out.Flush()
		objcli.Messagef(m.inv, "warning: %s has a section extending past end of file", name)
	}
	of := ""
	if archive != "" {
		of = " (ex " + m.p.Name(archive) + ")"
	}
	if m.format == formatSysV {
		m.sections(f, m.p.Name(name), of)
		return
	}
	var text, data, bss uint64
	for _, s := range f.Sections {
		switch {
		case s.Flags&objfile.Alloc == 0:
		case s.Flags&objfile.Code != 0, m.format == formatBerkeley && s.Flags&objfile.ReadOnly != 0:
			text += s.Size
		case s.Flags&objfile.Contents != 0:
			data += s.Size
		default:
			bss += s.Size
		}
	}
	if m.common {
		bss += f.CommonSize()
	}
	m.text, m.data, m.bss = m.text+text, m.data+data, m.bss+bss
	m.line(text, data, bss, m.p.Name(name)+of)
}

// number returns n in the base of the options, with the mark of the base.
func (m *meter) number(n uint64) string {
	s := strconv.FormatUint(n, m.base)
	switch m.base {
	case 8:
		return "0" + s
	case 16:
		return "0x" + s
	}
	return s
}

// line writes the line of a file, after the titles of the columns.
func (m *meter) line(text, data, bss uint64, name string) {
	total := text + data + bss
	if m.format == formatGNU {
		if !m.head {
			m.out.WriteString("      text       data        bss      total filename\n")
		}
		fmt.Fprintf(m.out, "%10s %10s %10s %10s %s\n", m.number(text), m.number(data), m.number(bss), m.number(total), name)
		m.head = true
		return
	}
	title, sum := "dec", strconv.FormatUint(total, 10)
	if m.base == 8 {
		title, sum = "oct", strconv.FormatUint(total, 8)
	}
	if !m.head {
		fmt.Fprintf(m.out, "   text\t   data\t    bss\t    %s\t    hex\tfilename\n", title)
	}
	fmt.Fprintf(m.out, "%7s\t%7s\t%7s\t%7s\t%7x\t%s\n", m.number(text), m.number(data), m.number(bss), sum, total, name)
	m.head = true
}

// sections writes the sections of the file f.
func (m *meter) sections(f *objfile.File, name, of string) {
	list := f.Sections
	if m.common {
		list = append(list[:len(list):len(list)], objfile.Section{Name: "*COM*", Size: f.CommonSize()})
	}
	var total uint64
	names, sizes, addrs := len("section"), len("size"), len("addr")
	for _, s := range list {
		total += s.Size
		names = max(names, len(m.p.Name(s.Name)))
		sizes = max(sizes, len(m.number(s.Size)))
		addrs = max(addrs, len(m.number(s.Addr)))
	}
	sizes = max(sizes, len(m.number(total)))
	fmt.Fprintf(m.out, "%s  %s:\n%-*s   %*s   %*s\n", name, of, names, "section", sizes, "size", addrs, "addr")
	for _, s := range list {
		fmt.Fprintf(m.out, "%-*s   %*s   %*s\n", names, m.p.Name(s.Name), sizes, m.number(s.Size), addrs, m.number(s.Addr))
	}
	fmt.Fprintf(m.out, "%-*s   %*s\n\n\n", names, "Total", sizes, m.number(total))
}
