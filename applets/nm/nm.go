// Package nm is the applet nm, which follows nm of GNU binutils 2.47 (D51,
// W337). It lists the symbols of object files, programs, libraries and
// archives, in the formats ELF, Mach-O and PE.
//
// The files are not trusted. The package objfile reads them with bounds, and a
// name sends no control character to a terminal (D82).
package nm

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/arfile"
	"github.com/xo/hail/applets/internal/objcli"
	"github.com/xo/hail/applets/internal/objfile"
	"github.com/xo/ox"
)

// Nm is the applet nm.
var Nm = &applet.Command{Name: "nm", Run: run}

// The formats of the output.
const (
	formatBSD     = 'b'
	formatSysV    = 's'
	formatPosix   = 'p'
	formatSymbols = 'j'
)

// options holds the command line.
type options struct {
	format byte
	base   int

	names, debug, dynamic bool
	external, undefined   bool
	defined, noWeak       bool
	byValue, bySize       bool
	noSort, reverse       bool
	sizes, index, special bool
	quiet, noVersions     bool
	unicode               objcli.Unicode
	// ifunc holds the letters of a global and of a local indirect function.
	ifunc [2]byte
}

// lister runs one command line.
type lister struct {
	ctx context.Context
	inv *applet.Invocation
	o   *options
	out *bufio.Writer
	p   *objcli.Printer
	// many is true when the command line names more than one file.
	many bool
}

// notSupported returns the hook of a flag that hail does not have.
func notSupported(inv *applet.Invocation, flag, why string) func(*ox.Context, string) error {
	return func(*ox.Context, string) error {
		objcli.Messagef(inv, "the option %s is not supported: %s", flag, why)
		return &applet.Stop{Status: 1}
	}
}

// spec returns the flags, which set o.
func spec(inv *applet.Invocation, o *options) applet.Spec {
	set := func(f byte) func(*ox.Context) { return func(*ox.Context) { o.format = f } }
	fail := func(format string, args ...any) error {
		objcli.Messagef(inv, format, args...)
		return &applet.Stop{Status: 1}
	}
	return applet.Spec{
		Usage:        "list the symbols of object files",
		Operands:     "[FILE]...",
		HelpShort:    "h",
		VersionShort: "V",
		Flags: ox.Flags().
			Bool("debug-syms", "also list the symbols for a debugger", ox.Short("a"), ox.Bind(&o.debug)).
			Bool("print-file-name", "write the name of the file before each symbol", ox.Short("A"), ox.Bind(&o.names)).
			Hook("B", "use the format bsd", set(formatBSD), ox.Short("B"), ox.ShortOnly()).
			Var("demangle", "not supported: write the names of C++ and Rust as the source has them", ox.HookT, ox.Short("C"), ox.OptionalValue(""), ox.Spec("[STYLE]"),
				ox.Default(func(c *ox.Context, s string) error {
					if s == "none" {
						return nil
					}
					return notSupported(inv, "--demangle", "hail cannot demangle a name")(c, s)
				})).
			Bool("no-demangle", "write the names as the file has them, which is the default").
			Bool("recurse-limit", "ignored", ox.Hidden(true)).
			Bool("recursion-limit", "ignored", ox.Hidden(true)).
			Bool("no-recurse-limit", "ignored", ox.Hidden(true)).
			Bool("no-recursion-limit", "ignored", ox.Hidden(true)).
			Bool("dynamic", "list the symbols of the dynamic linker", ox.Short("D"), ox.Bind(&o.dynamic)).
			Bool("e", "ignored", ox.Short("e"), ox.ShortOnly()).
			Var("format", "use the format FORMAT: bsd, sysv, posix or just-symbols", ox.HookT, ox.Short("f"), ox.Spec("FORMAT"),
				ox.Default(func(_ *ox.Context, s string) error {
					switch strings.ToLower(s[:min(len(s), 1)]) {
					case "b":
						o.format = formatBSD
					case "s":
						o.format = formatSysV
					case "p":
						o.format = formatPosix
					case "j":
						o.format = formatSymbols
					default:
						return fail("%s: invalid output format", s)
					}
					return nil
				})).
			Bool("extern-only", "list only the symbols that other files see", ox.Short("g"), ox.Bind(&o.external)).
			Var("ifunc-chars", "use these one or two letters for an indirect function", ox.HookT, ox.Spec("CHARS"),
				ox.Default(func(_ *ox.Context, s string) error {
					if len(s) == 0 || len(s) > 2 {
						return fail("invalid argument to --ifunc-chars: %s", s)
					}
					o.ifunc = [2]byte{s[0], 'i'}
					if len(s) == 2 {
						o.ifunc[1] = s[1]
					}
					return nil
				})).
			Hook("just-symbols", "write only the names", set(formatSymbols), ox.Short("j")).
			Var("line-numbers", "not supported: write the file and the line of each symbol", ox.HookT, ox.Short("l"), ox.NoArg(true, ""), ox.Default(notSupported(inv, "--line-numbers", "hail does not read the lines of a debugger"))).
			Bool("inlines", "ignored without --line-numbers", ox.Hidden(true)).
			Bool("numeric-sort", "sort the symbols by their addresses", ox.Short("n"), ox.Bind(&o.byValue)).
			Hook("v", "the same as -n", func(*ox.Context) { o.byValue = true }, ox.Short("v"), ox.ShortOnly()).
			Hook("o", "the same as -A", func(*ox.Context) { o.names = true }, ox.Short("o"), ox.ShortOnly()).
			Bool("no-sort", "keep the order of the file", ox.Short("p"), ox.Bind(&o.noSort)).
			Hook("portability", "use the format posix", set(formatPosix), ox.Short("P")).
			Bool("reverse-sort", "sort in reverse", ox.Short("r"), ox.Bind(&o.reverse)).
			String("plugin", "ignored", ox.Hidden(true)).
			Bool("print-size", "write the size of each symbol", ox.Short("S"), ox.Bind(&o.sizes)).
			Bool("print-armap", "write the table of symbols of an archive first", ox.Short("s"), ox.Bind(&o.index)).
			Bool("quiet", "write no message for a file without symbols", ox.Bind(&o.quiet)).
			Bool("size-sort", "sort the symbols by their sizes", ox.Bind(&o.bySize)).
			Bool("special-syms", "also list the symbols that mark code and data on ARM and RISC-V", ox.Bind(&o.special)).
			Var("synthetic", "not supported: also list the entries of the table of the dynamic linker", ox.HookT, ox.NoArg(true, ""), ox.Default(notSupported(inv, "--synthetic", "hail does not read the code of a file"))).
			Var("radix", "write the numbers in the base RADIX: d, o or x", ox.HookT, ox.Short("t"), ox.Spec("RADIX"),
				ox.Default(func(_ *ox.Context, s string) error {
					switch s[:min(len(s), 1)] {
					case "d":
						o.base = 10
					case "o":
						o.base = 8
					case "x":
						o.base = 16
					default:
						return fail("%s: invalid radix", s)
					}
					return nil
				})).
			String("target", "ignored, because hail finds the format itself", ox.Spec("NAME")).
			Bool("undefined-only", "list only the symbols of other files", ox.Short("u"), ox.Bind(&o.undefined)).
			Bool("defined-only", "list only the symbols of this file", ox.Short("U"), ox.Bind(&o.defined)).
			Var("unicode", "show characters outside ASCII as they are, or as hex, escape, invalid or highlight", ox.HookT, ox.Spec("METHOD"),
				ox.Default(func(_ *ox.Context, s string) error {
					var ok bool
					if o.unicode, ok = objcli.ParseUnicode(s); !ok {
						return fail("invalid argument to -U/--unicode: %s", s)
					}
					return nil
				})).
			Bool("no-weak", "leave out the weak symbols", ox.Short("W"), ox.Bind(&o.noWeak)).
			Hook("with-symbol-versions", "write the version of a dynamic symbol, which is the default", func(*ox.Context) { o.noVersions = false }).
			Hook("without-symbol-versions", "write no version", func(*ox.Context) { o.noVersions = true }).
			Var("X", "ignored: the argument is 32_64", ox.HookT, ox.Short("X"), ox.ShortOnly(), ox.Spec("32_64"),
				ox.Default(func(_ *ox.Context, s string) error {
					if s != "32_64" {
						return fail("Only -X 32_64 is supported")
					}
					return nil
				})),
	}
}

// run runs nm.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	inv.Args = objcli.Expand(inv, inv.Args)
	o := &options{format: formatBSD, base: 16, ifunc: [2]byte{'i', 'i'}}
	files, res, ok := inv.Parse(spec(inv, o))
	if !ok {
		return res
	}
	if o.bySize && o.undefined {
		objcli.Messagef(inv, "Using the --size-sort and --undefined-only options together")
		objcli.Messagef(inv, "will produce no output, since undefined symbols have no size.")
		return applet.Exit(0)
	}
	if len(files) == 0 {
		files = []string{"a.out"}
	}
	l := &lister{ctx: ctx, inv: inv, o: o, out: bufio.NewWriterSize(inv.Stdout, 32*1024), p: objcli.NewPrinter(inv), many: len(files) > 1}
	l.p.Unicode = o.unicode
	status := 0
	for _, name := range files {
		if ctx.Err() != nil {
			return applet.Canceled(ctx)
		}
		if !l.file(name) {
			status++
		}
		if err := l.out.Flush(); err != nil {
			return inv.WriteError(err)
		}
	}
	if ctx.Err() != nil {
		return applet.Canceled(ctx)
	}
	return applet.Exit(min(status, 255))
}

// messagef writes a message, after the output that comes before it.
func (l *lister) messagef(format string, args ...any) {
	_ = l.out.Flush()
	objcli.Messagef(l.inv, format, args...)
}

// file lists the symbols of the file or of the archive name.
func (l *lister) file(name string) bool {
	src, f, err := objcli.Open(l.inv, name)
	if err != nil {
		objcli.OpenError(l.inv, name, err)
		return false
	}
	defer func() { _ = f.Close() }()
	if objfile.IsArchive(src) {
		return l.archive(name, src, f)
	}
	if parts, ok := objfile.Universal(src); ok {
		for _, p := range parts {
			l.object(name, p.Name, p.Src)
		}
		return true
	}
	return l.object(name, "", src)
}

// archive lists the symbols of each member of the archive name.
func (l *lister) archive(name string, src objfile.Source, r any) bool {
	at, ok := r.(io.ReaderAt)
	if !ok {
		return false
	}
	a, err := arfile.Read(at, int64(src.Size()))
	if err != nil {
		l.messagef("%s: %s", name, err)
		return false
	}
	if l.many && l.o.format != formatPosix && l.o.format != formatSymbols && l.o.format != formatSysV && !l.o.names {
		fmt.Fprintf(l.out, "\n%s:\n", l.p.Name(name))
	}
	if l.o.index {
		l.table(name, a)
	}
	for _, m := range a.Members {
		if l.ctx.Err() != nil {
			return true
		}
		part, file, done, err := objcli.Member(l.inv, name, src, a, m)
		if err != nil {
			l.messagef("%s: %s", name, applet.ErrorText(err))
			return !a.Thin
		}
		l.object(name, file, part)
		done()
	}
	return true
}

// table writes the table of symbols of an archive.
func (l *lister) table(name string, a *arfile.Archive) {
	syms, err := a.Index()
	if err != nil {
		l.messagef("%s: %s", name, err)
		return
	}
	if len(syms) == 0 {
		return
	}
	members := make(map[int64]string, len(a.Members))
	for _, m := range a.Members {
		members[m.Start] = objcli.Path(name, a, m)
	}
	l.out.WriteString("\nArchive index:\n")
	for _, s := range syms {
		member, ok := members[s.Start]
		if !ok {
			member = "?"
		}
		fmt.Fprintf(l.out, "%s in %s\n", l.p.Name(s.Name), l.p.Name(member))
	}
}

// object lists the symbols of the object file src, which is the file name or
// the member member of it.
func (l *lister) object(name, member string, src objfile.Source) bool {
	shown := name
	if member != "" {
		shown = member
	}
	f, err := objfile.Open(src)
	if err != nil {
		l.messagef("%s: %s", shown, err)
		return false
	}
	if f.Cut {
		l.messagef("warning: %s has a section extending past end of file", shown)
	}
	l.head(name, member, f)
	syms, err := f.Symbols(l.o.dynamic)
	switch {
	case errors.Is(err, objfile.ErrNoTable):
		if !l.o.quiet {
			l.messagef("%s: %s", shown, err)
		}
		return true
	case err != nil:
		l.messagef("%s: %s", shown, err)
		return false
	case len(syms) == 0:
		if !l.o.quiet {
			l.messagef("%s: no symbols", shown)
		}
		return true
	}
	syms = l.choose(syms)
	if l.o.bySize {
		syms = sized(f, syms)
	}
	l.sort(syms)
	prefix := ""
	if l.o.names && l.o.format != formatSymbols {
		prefix = l.p.Name(name) + ":"
		if member != "" {
			prefix += l.p.Name(member) + ":"
		}
		if l.o.format == formatPosix {
			prefix = l.p.Name(name) + ": "
			if member != "" {
				prefix = l.p.Name(name) + "[" + l.p.Name(member) + "]: "
			}
		}
	}
	for i := range syms {
		l.out.WriteString(prefix)
		l.symbol(f, &syms[i])
	}
	return true
}

// head writes the title of the symbols of a file.
func (l *lister) head(name, member string, f *objfile.File) {
	title := l.p.Name(name)
	switch {
	case l.o.format == formatSysV:
		if member != "" {
			title += "[" + l.p.Name(member) + "]"
		}
	case l.o.format == formatSymbols, l.o.names, member == "" && !l.many:
		return
	case l.o.format == formatPosix && member != "":
		fmt.Fprintf(l.out, "%s[%s]:\n", title, l.p.Name(member))
		return
	case l.o.format == formatPosix:
		fmt.Fprintf(l.out, "%s:\n", title)
		return
	case member != "":
		fmt.Fprintf(l.out, "\n%s:\n", l.p.Name(member))
		return
	default:
		fmt.Fprintf(l.out, "\n%s:\n", title)
		return
	}
	what := "Symbols"
	if l.o.undefined {
		what = "Undefined symbols"
	}
	fmt.Fprintf(l.out, "\n\n%s from %s:\n\n", what, title)
	if f.Digits == 8 {
		l.out.WriteString("Name                  Value   Class        Type         Size     Line  Section\n\n")
		return
	}
	l.out.WriteString("Name                  Value           Class        Type         Size             Line  Section\n\n")
}

// choose returns the symbols that the options ask for.
func (l *lister) choose(syms []objfile.Symbol) []objfile.Symbol {
	o := l.o
	return slices.DeleteFunc(syms, func(s objfile.Symbol) bool {
		switch {
		case o.undefined:
			return !s.Undefined || o.noWeak && s.Weak
		case o.external && !s.Global && !s.Weak && !s.Undefined && !s.Common:
			return true
		case o.defined && s.Undefined:
			return true
		case o.noWeak && s.Weak:
			return true
		case s.Debug && !o.debug:
			return true
		case s.Special && !o.special:
			return true
		}
		return false
	})
}

// sized returns the symbols that have a size. A symbol without one gets the
// distance to the next symbol of its section, or to the end of the section.
func sized(f *objfile.File, syms []objfile.Symbol) []objfile.Symbol {
	syms = slices.DeleteFunc(syms, func(s objfile.Symbol) bool {
		return s.Undefined || s.Sect == 0 && !s.Common
	})
	slices.SortStableFunc(syms, func(a, b objfile.Symbol) int {
		return cmp.Or(cmp.Compare(a.Value, b.Value), cmp.Compare(a.Start, b.Start), strings.Compare(a.Name, b.Name))
	})
	for i := range syms {
		s := &syms[i]
		if s.Size != 0 || s.Common {
			continue
		}
		s.Size = s.End - s.Value
		if i+1 < len(syms) && syms[i+1].Sect == s.Sect {
			s.Size = syms[i+1].Value - s.Value
		}
		if f.Digits == 8 {
			s.Size &= 0xffffffff
		}
	}
	return slices.DeleteFunc(syms, func(s objfile.Symbol) bool { return s.Size == 0 })
}

// sort puts the symbols in the order that the options ask for.
func (l *lister) sort(syms []objfile.Symbol) {
	o := l.o
	if o.noSort && !o.bySize {
		return
	}
	byName := func(a, b *objfile.Symbol) int { return strings.Compare(a.Name, b.Name) }
	order := byName
	switch {
	case o.bySize:
		order = func(a, b *objfile.Symbol) int {
			return cmp.Or(cmp.Compare(a.Size, b.Size), byName(a, b))
		}
	case o.byValue:
		order = func(a, b *objfile.Symbol) int {
			if a.Undefined != b.Undefined {
				if a.Undefined {
					return -1
				}
				return 1
			}
			if a.Undefined {
				return byName(a, b)
			}
			return cmp.Or(cmp.Compare(a.Value, b.Value), byName(a, b))
		}
	}
	slices.SortStableFunc(syms, func(a, b objfile.Symbol) int {
		if o.reverse {
			return order(&b, &a)
		}
		return order(&a, &b)
	})
}

// number returns n with the digits of an address of the file f.
func (l *lister) number(f *objfile.File, n uint64) string {
	s := strconv.FormatUint(n, l.o.base)
	if len(s) < f.Digits {
		s = strings.Repeat("0", f.Digits-len(s)) + s
	}
	return s
}

// letter returns the letter of the class of s.
func (l *lister) letter(s *objfile.Symbol) byte {
	if s.Class != 'i' || !s.IFunc {
		return s.Class
	}
	if s.Global {
		return l.o.ifunc[0]
	}
	return l.o.ifunc[1]
}

// hasSize reports whether nm shows the size of s. The value of a common symbol
// is its size, and only a file in the format ELF gives it twice.
func (l *lister) hasSize(f *objfile.File, s *objfile.Symbol) bool {
	return s.Size != 0 && (l.o.bySize || f.Sized && (f.ELF || !s.Common))
}

// symbol writes one symbol.
func (l *lister) symbol(f *objfile.File, s *objfile.Symbol) {
	name := l.p.Name(s.Name)
	if !l.o.noVersions {
		name += l.p.Name(s.Version)
	}
	w, blank := l.out, strings.Repeat(" ", f.Digits)
	switch l.o.format {
	case formatSymbols:
		fmt.Fprintf(w, "%s\n", name)
	case formatPosix:
		fmt.Fprintf(w, "%s %c ", name, l.letter(s))
		if s.Undefined {
			w.WriteString("        \n")
			return
		}
		w.WriteString(strconv.FormatUint(s.Value, l.o.base) + " ")
		if l.hasSize(f, s) {
			w.WriteString(strconv.FormatUint(s.Size, l.o.base))
		}
		w.WriteString("\n")
	case formatSysV:
		// The column counts bytes.
		name += strings.Repeat(" ", max(20-len(name), 0))
		value, size := blank, blank
		if !s.Undefined {
			value = l.number(f, s.Value)
		}
		if l.hasSize(f, s) {
			size = l.number(f, s.Size)
		}
		if s.Stab != nil {
			fmt.Fprintf(w, "%s|%s|   %c  |%18s| %02x %04x|     |\n", name, value, s.Class, stabName(s.Stab.Kind), s.Stab.Other, s.Stab.Desc)
			return
		}
		fmt.Fprintf(w, "%s|%s|   %c  |%18s|%s|     |%s\n", name, value, l.letter(s), s.Type, size, l.p.Name(s.Section))
	default:
		switch {
		case s.Undefined:
			w.WriteString(blank)
		case l.o.bySize && !l.o.sizes:
			w.WriteString(l.number(f, s.Size))
		default:
			w.WriteString(l.number(f, s.Value))
			if l.o.sizes && l.hasSize(f, s) {
				w.WriteString(" " + l.number(f, s.Size))
			}
		}
		if s.Stab != nil {
			fmt.Fprintf(w, " - %02x %04x %5s", s.Stab.Other, s.Stab.Desc, stabName(s.Stab.Kind))
		} else {
			fmt.Fprintf(w, " %c", l.letter(s))
		}
		fmt.Fprintf(w, " %s\n", name)
	}
}

// stabName returns the name of the kind kind of a symbol for a debugger, as
// the header mach-o/stab.h names it.
func stabName(kind byte) string {
	switch kind {
	case 0x20:
		return "GSYM"
	case 0x22:
		return "FNAME"
	case 0x24:
		return "FUN"
	case 0x26:
		return "STSYM"
	case 0x28:
		return "LCSYM"
	case 0x2e:
		return "BNSYM"
	case 0x32:
		return "AST"
	case 0x3c:
		return "OPT"
	case 0x40:
		return "RSYM"
	case 0x44:
		return "SLINE"
	case 0x4e:
		return "ENSYM"
	case 0x60:
		return "SSYM"
	case 0x64:
		return "SO"
	case 0x66:
		return "OSO"
	case 0x80:
		return "LSYM"
	case 0x82:
		return "BINCL"
	case 0x84:
		return "SOL"
	case 0xa0:
		return "PSYM"
	case 0xa2:
		return "EINCL"
	case 0xc0:
		return "LBRAC"
	case 0xc2:
		return "EXCL"
	case 0xe0:
		return "RBRAC"
	case 0xe2:
		return "BCOMM"
	case 0xe4:
		return "ECOMM"
	}
	return strconv.Itoa(int(kind))
}
