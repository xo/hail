// Package readelf is the applet readelf, which follows readelf of GNU binutils
// 2.47 (D51, W337). It shows the headers, the tables and the notes of files in
// the format ELF, of 32 and 64 bits and of both byte orders.
//
// The files are not trusted. The package objfile reads each part with bounds,
// and a name sends no control character to a terminal (D82). The names of
// processors, relocations and notes come from the public specifications.
package readelf

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/arfile"
	"github.com/xo/hail/applets/internal/objcli"
	"github.com/xo/hail/applets/internal/objfile"
	"github.com/xo/hail/applets/internal/quotestyle"
	"github.com/xo/ox"
)

// Readelf is the applet readelf.
var Readelf = &applet.Command{Name: "readelf", Run: run}

// The ways to show the contents of a section.
const (
	dumpHex     = 'x'
	dumpStrings = 'p'
	dumpAuto    = 'j'
)

// dump asks for the contents of one section.
type dump struct {
	kind    byte
	section string
}

// options holds the command line.
type options struct {
	header, segments, sections, groups, details bool
	symbols, dynsyms, dynamic, relocs, notes    bool
	versions, arch, unwind, histogram, got      bool
	index, wide, useDynamic, extra, noMark      bool
	base                                        int
	unicode                                     objcli.Unicode
	dumps                                       []dump
}

// any reports whether the options ask for something.
func (o *options) any() bool {
	return o.header || o.segments || o.sections || o.groups || o.details || o.symbols ||
		o.dynsyms || o.dynamic || o.relocs || o.notes || o.versions || o.arch || o.unwind ||
		o.histogram || o.got || o.index || len(o.dumps) > 0
}

// spec returns the flags, which set o.
func spec(inv *applet.Invocation, o *options) applet.Spec {
	fail := func(format string, args ...any) error {
		message(inv, "Error", format, args...)
		return &applet.Stop{Status: 1}
	}
	missing := func(flag, why string) ox.Option {
		return ox.Default(func(*ox.Context, string) error {
			return fail("the option %s is not supported: %s", flag, why)
		})
	}
	section := func(kind byte) ox.Option {
		return ox.Default(func(_ *ox.Context, s string) error {
			o.dumps = append(o.dumps, dump{kind, s})
			return nil
		})
	}
	const debug = "hail does not read the data of a debugger"
	return applet.Spec{
		Usage:        "show the parts of files in the format ELF",
		Operands:     "FILE...",
		HelpShort:    "H",
		VersionShort: "v",
		Flags: ox.Flags().
			Hook("all", "the same as -h -l -S -s -r -d -V -A -I -g -n -u --got-contents", func(*ox.Context) {
				o.header, o.segments, o.sections, o.symbols, o.relocs = true, true, true, true, true
				o.dynamic, o.versions, o.arch, o.histogram, o.groups = true, true, true, true, true
				o.notes, o.unwind, o.got = true, true, true
			}, ox.Short("a")).
			Bool("file-header", "show the header of the file", ox.Short("h"), ox.Bind(&o.header)).
			Bool("program-headers", "show the segments", ox.Short("l"), ox.Bind(&o.segments)).
			Hook("segments", "the same as --program-headers", func(*ox.Context) { o.segments = true }).
			Bool("section-headers", "show the sections", ox.Short("S"), ox.Bind(&o.sections)).
			Hook("sections", "the same as --section-headers", func(*ox.Context) { o.sections = true }).
			Bool("section-groups", "show the groups of sections", ox.Short("g"), ox.Bind(&o.groups)).
			Bool("section-details", "show more about the sections", ox.Short("t"), ox.Bind(&o.details)).
			Hook("headers", "the same as -h -l -S", func(*ox.Context) {
				o.header, o.segments, o.sections = true, true, true
			}, ox.Short("e")).
			Bool("syms", "show the symbols", ox.Short("s"), ox.Bind(&o.symbols)).
			Hook("symbols", "the same as --syms", func(*ox.Context) { o.symbols = true }).
			Bool("dyn-syms", "show the symbols of the dynamic linker", ox.Bind(&o.dynsyms)).
			Var("lto-syms", "not supported: show the symbols of the compiler", ox.HookT, ox.NoArg(true, ""), missing("--lto-syms", "hail does not read the data of a compiler")).
			Var("sym-base", "write the sizes of symbols in the base BASE: 0, 8, 10 or 16", ox.HookT, ox.Spec("BASE"),
				ox.Default(func(_ *ox.Context, s string) error {
					switch s {
					case "0", "8", "10", "16":
						o.base, _ = strconv.Atoi(s)
						return nil
					}
					return fail("Unsupported base for symbol: %s", s)
				})).
			Var("demangle", "not supported: write the names of C++ and Rust as the source has them", ox.HookT, ox.Short("C"), ox.OptionalValue(""), ox.Spec("[STYLE]"),
				ox.Default(func(_ *ox.Context, s string) error {
					if s == "none" {
						return nil
					}
					return fail("the option %s is not supported: %s", "--demangle", "hail cannot demangle a name")
				})).
			Bool("no-demangle", "write the names as the file has them, which is the default").
			Bool("recurse-limit", "ignored", ox.Hidden(true)).
			Bool("no-recurse-limit", "ignored", ox.Hidden(true)).
			Var("unicode", "show characters outside ASCII as they are, or as hex, escape, invalid or highlight", ox.HookT, ox.Short("U"), ox.Spec("METHOD"),
				ox.Default(func(_ *ox.Context, s string) error {
					var ok bool
					if o.unicode, ok = objcli.ParseUnicode(s); !ok {
						return fail("invalid argument to -U/--unicode: %s", s)
					}
					return nil
				})).
			Bool("extra-sym-info", "also show the name of the section of a symbol", ox.Short("X"), ox.Bind(&o.extra)).
			Hook("no-extra-sym-info", "do not show the name of the section, which is the default", func(*ox.Context) { o.extra = false }).
			Bool("notes", "show the notes", ox.Short("n"), ox.Bind(&o.notes)).
			Bool("relocs", "show the relocations", ox.Short("r"), ox.Bind(&o.relocs)).
			Bool("unwind", "show the tables to unwind the stack of ARM", ox.Short("u"), ox.Bind(&o.unwind)).
			Bool("dynamic", "show the section for the dynamic linker", ox.Short("d"), ox.Bind(&o.dynamic)).
			Bool("version-info", "show the versions of the symbols", ox.Short("V"), ox.Bind(&o.versions)).
			Bool("arch-specific", "show what belongs to the processor", ox.Short("A"), ox.Bind(&o.arch)).
			Bool("archive-index", "show the table of symbols of an archive", ox.Short("c"), ox.Bind(&o.index)).
			Bool("use-dynamic", "find the symbols and the relocations through the dynamic section", ox.Short("D"), ox.Bind(&o.useDynamic)).
			Bool("lint", "ignored: the warnings are always on", ox.Short("L")).
			Bool("enable-checks", "the same as --lint", ox.Hidden(true)).
			Var("hex-dump", "show the bytes of a section, which is a number or a name", ox.HookT, ox.Short("x"), ox.Spec("SECTION"), section(dumpHex)).
			Var("string-dump", "show the strings of a section", ox.HookT, ox.Short("p"), ox.Spec("SECTION"), section(dumpStrings)).
			Var("display-section", "show a section in the form that fits its type", ox.HookT, ox.Short("j"), ox.Spec("SECTION"), section(dumpAuto)).
			Var("relocated-dump", "not supported: show the bytes of a section after the relocations", ox.HookT, ox.Short("R"), ox.Spec("SECTION"), missing("--relocated-dump", "hail does not relocate a section")).
			Var("decompress", "not supported: decompress a section first", ox.HookT, ox.Short("z"), ox.NoArg(true, ""), missing("--decompress", "it shows a section as the file has it")).
			Var("debug-dump", "not supported: show the data of a debugger", ox.HookT, ox.Short("w"), ox.OptionalValue(""), ox.Spec("[PARTS]"), missing("--debug-dump", debug)).
			Var("process-links", "not supported: read separate files of a debugger", ox.HookT, ox.Short("P"), ox.NoArg(true, ""), missing("--process-links", debug)).
			String("dwarf-depth", "ignored", ox.Hidden(true)).
			String("dwarf-start", "ignored", ox.Hidden(true)).
			String("debug-dir", "ignored", ox.Hidden(true)).
			Var("ctf", "not supported: show the types in the format CTF", ox.HookT, ox.Spec("SECTION"), missing("--ctf", debug)).
			Var("sframe", "not supported: show the frames in the format SFrame", ox.HookT, ox.OptionalValue(""), ox.Spec("[SECTION]"), missing("--sframe", debug)).
			Bool("histogram", "show how long the lists of the hash tables are", ox.Short("I"), ox.Bind(&o.histogram)).
			Bool("got-contents", "show the global offset tables", ox.Bind(&o.got)).
			Bool("wide", "write lines of more than 80 columns", ox.Short("W"), ox.Bind(&o.wide)).
			Bool("silent-truncation", "write no [...] after a name that is cut", ox.Short("T"), ox.Bind(&o.noMark)),
	}
}

// message writes a message of the kind kind, such as Error.
func message(inv *applet.Invocation, kind, format string, args ...any) {
	_, _ = fmt.Fprintf(inv.Stderr, "%s: %s: %s\n", inv.Name(), kind, quotestyle.Message(inv, format, args...))
}

// dumper shows one file.
type dumper struct {
	ctx context.Context
	inv *applet.Invocation
	o   *options
	out *bufio.Writer
	p   *objcli.Printer
	f   *objfile.ELF
	// failed is true after an error.
	failed bool

	// dynAt and dyn hold the place and the entries of the dynamic section, and
	// dynSect its index, or -1.
	dynAt   uint64
	dyn     []dynEntry
	dynSect int
	relocs  map[uint32]string
	// strs holds the tables of strings by the number of their section.
	strs map[int]string
}

// run runs readelf.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	inv.Args = objcli.Expand(inv, inv.Args)
	o := &options{base: 0}
	sp := spec(inv, o)
	files, res, ok := inv.Parse(sp)
	if !ok {
		return res
	}
	if len(files) == 0 || !o.any() {
		if len(files) > 0 {
			message(inv, "Warning", "Nothing to do.")
		}
		return inv.Usage(1, "")
	}
	d := &dumper{ctx: ctx, inv: inv, o: o, out: bufio.NewWriterSize(inv.Stdout, 32*1024), p: objcli.NewPrinter(inv)}
	d.p.Unicode, d.p.Carets, d.p.Braces = o.unicode, true, true
	for _, name := range files {
		if ctx.Err() != nil {
			break
		}
		d.file(name, len(files) > 1)
		if err := d.out.Flush(); err != nil {
			return inv.WriteError(err)
		}
	}
	switch {
	case ctx.Err() != nil:
		return applet.Canceled(ctx)
	case d.failed:
		return applet.Exit(1)
	}
	return applet.Exit(0)
}

// printf writes to the standard output.
func (d *dumper) printf(format string, args ...any) {
	fmt.Fprintf(d.out, format, args...)
}

// errorf writes the message of an error, after the output that comes before
// it.
func (d *dumper) errorf(format string, args ...any) {
	_ = d.out.Flush()
	message(d.inv, "Error", format, args...)
	d.failed = true
}

// warnf writes a warning.
func (d *dumper) warnf(format string, args ...any) {
	_ = d.out.Flush()
	message(d.inv, "Warning", format, args...)
}

// file shows the file or the archive name.
func (d *dumper) file(name string, many bool) {
	src, f, err := objcli.Open(d.inv, name)
	if err != nil {
		switch {
		case errors.Is(err, objcli.ErrDirectory), errors.Is(err, objcli.ErrSpecial):
			d.errorf("'%s' is not an ordinary file", name)
		case errors.Is(err, fs.ErrNotExist):
			d.errorf("'%s': No such file", name)
		default:
			d.errorf("Input file '%s' is not readable: %s", name, applet.ErrorText(err))
		}
		return
	}
	defer func() { _ = f.Close() }()
	if objfile.IsArchive(src) {
		if r, ok := f.(io.ReaderAt); ok {
			d.archive(name, src, r)
		}
		return
	}
	if d.o.index {
		message(d.inv, "Error", "File %s is not an archive so its index cannot be displayed.", name)
	}
	if many {
		d.printf("\nFile: %s\n", d.p.Name(name))
	}
	d.object(name, src)
}

// shows reports whether the options ask for more than the table of an archive.
func (d *dumper) shows() bool {
	o := *d.o
	o.index = false
	return o.any()
}

// archive shows each member of the archive name.
func (d *dumper) archive(name string, src objfile.Source, r io.ReaderAt) {
	a, err := arfile.Read(r, int64(src.Size()))
	if err != nil {
		d.errorf("%s: %s", name, err)
		return
	}
	pair := func(m *arfile.Member) string {
		if a.Thin {
			return d.p.Name(name) + "[" + d.p.Name(m.Name) + "]"
		}
		return d.p.Name(name) + "(" + d.p.Name(m.Name) + ")"
	}
	if d.o.index {
		d.index(name, a, pair)
	}
	if !d.shows() {
		return
	}
	for _, m := range a.Members {
		if d.ctx.Err() != nil {
			return
		}
		part, file, done, err := objcli.Member(d.inv, name, src, a, m)
		if err != nil {
			d.errorf("Input file '%s' is not readable: %s", file, applet.ErrorText(err))
			continue
		}
		if part.Size() >= smallest {
			d.printf("\nFile: %s\n", pair(m))
		}
		d.object(pair(m), part)
		done()
	}
}

// index shows the table of symbols of the archive name.
func (d *dumper) index(name string, a *arfile.Archive, pair func(*arfile.Member) string) {
	syms, err := a.Index()
	switch {
	case err != nil:
		d.errorf("%s: %s", name, err)
		return
	case !a.HasIndex():
		if len(a.Members) > 0 {
			d.printf("%s has no archive index\n", d.p.Name(name))
			_ = d.out.Flush()
		}
		message(d.inv, "Error", "%s: unable to dump the index as none was found", name)
		return
	}
	size := 0
	for _, s := range syms {
		size += len(s.Name) + 1
	}
	size += size & 1
	d.printf("Index of archive %s: (%d entries, 0x%x bytes in the symbol table)\n", d.p.Name(name), len(syms), size)
	members := make(map[int64]*arfile.Member, len(a.Members))
	for _, m := range a.Members {
		members[m.Start] = m
	}
	last := int64(-1)
	for i, s := range syms {
		if i == 0 || s.Start != last {
			last = s.Start
			m, ok := members[s.Start]
			if !ok {
				d.errorf("%s: the table of symbols names a member at offset 0x%x that is not there", name, s.Start)
			} else {
				d.printf("Contents of binary %s at offset 0x%x\n", pair(m), s.Start)
			}
		}
		d.printf("\t%s\n", d.p.Name(s.Name))
	}
}

// smallest is the size of the header of a file of 32 bits.
const smallest = 52

// object shows the file src with the name name.
func (d *dumper) object(name string, src objfile.Source) {
	f, err := objfile.NewELF(src)
	switch {
	case errors.Is(err, objfile.ErrFormat):
		if src.Size() == 0 {
			d.errorf("%s: Failed to read file's magic number", name)
			return
		}
		if src.Size() < smallest {
			d.errorf("%s: Failed to read file header", name)
			return
		}
		if string(src.Upto(0, 10)) == "go object " {
			d.errorf("This is a GO binary file - try using 'go tool objdump' or 'go tool nm'")
			return
		}
		d.errorf("Not an ELF file - it has the wrong magic bytes at the start")
		return
	case err != nil:
		d.errorf("%s: Failed to read file header", name)
		return
	}
	d.f, d.dyn, d.dynSect, d.dynAt, d.relocs, d.strs = f, nil, -1, 0, nil, map[int]string{}
	if err := f.LoadSections(); err != nil {
		d.errorf("the section headers at offset 0x%x cannot be read: they have a wrong size or pass the end of the file", f.SectOff)
	}
	if err := f.LoadSegments(); err != nil {
		d.errorf("the program headers at offset 0x%x cannot be read: they have a wrong size or pass the end of the file", f.ProgOff)
	}
	d.loadDynamic()
	parts := []struct {
		on   bool
		show func()
	}{
		{d.o.header, d.header},
		{d.o.sections || d.o.details, d.sections},
		{d.o.groups, d.groups},
		{d.o.segments, d.segments},
		{d.o.dynamic, d.dynamic},
		{d.o.relocs, d.relocations},
		{d.o.unwind, d.unwind},
		{d.o.symbols || d.o.dynsyms, d.symbols},
		{d.o.histogram, d.histogram},
		{d.o.versions, d.versions},
		{len(d.o.dumps) > 0, d.contents},
		{d.o.got, d.got},
		{d.o.notes, d.notes},
		{d.o.arch, d.archSpecific},
	}
	for _, p := range parts {
		if d.ctx.Err() != nil {
			return
		}
		if p.on {
			p.show()
		}
	}
}

// strings returns the table of strings in the section i.
func (d *dumper) strings(i int) string {
	if s, ok := d.strs[i]; ok {
		return s
	}
	b, err := d.f.Data(i)
	if err != nil {
		d.errorf("the string table in section %d cannot be read: %s", i, err)
	}
	d.strs[i] = string(b)
	return d.strs[i]
}

// text returns the string at the place off of the table strs, or a mark.
func text(strs string, off uint64) string {
	s, ok := objfile.Text(strs, off)
	if !ok {
		return "<corrupt>"
	}
	return s
}

// address returns the address n with the digits of the file.
func (d *dumper) address(n uint64) string {
	if d.f.Wide {
		return fmt.Sprintf("%016x", n)
	}
	return fmt.Sprintf("%08x", n)
}

// find returns the index of the first section with the name name, or -1.
func (d *dumper) find(name string) int {
	return slices.IndexFunc(d.f.Sections, func(s objfile.ELFSection) bool { return s.Name == name })
}

// cut returns the name s in at most width columns. A long name ends in [...],
// unless the options ask for no mark. The width is that of the characters, so
// that a cut never splits one.
func (d *dumper) cut(s string, width int) string {
	const mark = "[...]"
	s = d.p.Name(s)
	if d.o.wide || columns(s) <= width {
		return s
	}
	if d.o.noMark || width == 0 {
		return first(s, width)
	}
	return first(s, max(width-len(mark), 0)) + mark
}

// columns returns the number of characters of s.
func columns(s string) int {
	return len([]rune(s))
}

// first returns the first n characters of s.
func first(s string, n int) string {
	for i := range s {
		if n == 0 {
			return s[:i]
		}
		n--
	}
	return s
}

// pad returns s with spaces after it up to width characters.
func pad(s string, width int) string {
	return s + strings.Repeat(" ", max(width-columns(s), 0))
}
