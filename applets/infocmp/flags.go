package infocmp

import (
	"io"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/tinfo"
	"github.com/xo/ox"
	"github.com/xo/terminfo"
)

// terminfoEntry is an entry as the module reads it.
type terminfoEntry = terminfo.Terminfo

// widest is the width of a listing on one line, as in ncurses.
const widest = 65535

// spec returns the arguments of infocmp, which fill o.
func (o *options) spec(inv *applet.Invocation) applet.Spec {
	set := func(f func()) func(*ox.Context) error {
		return func(*ox.Context) error {
			f()
			return nil
		}
	}
	// missing is a flag that needs a part that hail does not have.
	missing := func(flag, need string) func(*ox.Context) error {
		return func(*ox.Context) error {
			inv.Errorf("hail does not support -%s, because it needs %s", flag, need)
			return &applet.Stop{Status: 1}
		}
	}
	value := func(f func(string) error) ox.Option {
		return ox.Default(func(_ *ox.Context, s string) error { return f(s) })
	}
	num := func(v *int) ox.Option {
		return value(func(s string) error {
			n, rest, ok := tinfo.Strtol(s)
			if !ok || rest != "" {
				_, _ = io.WriteString(inv.Stderr, "Expected a number, not \""+tinfo.Printable(s)+"\"\n")
				return &applet.Stop{Status: 1}
			}
			*v = int(int32(n))
			return nil
		})
	}
	short := func(s string) (ox.Option, ox.Option) { return ox.Short(s), ox.ShortOnly() }
	hook := func(fs *ox.FlagSet, s, usage string, f func(*ox.Context) error) *ox.FlagSet {
		a, b := short(s)
		return fs.Hook("x"+s, usage, f, a, b)
	}
	const (
		termcap  = "the names of termcap"
		source   = "a reader of every entry of a file in the source form"
		compiled = "a writer of the compiled form of terminfo"
	)
	fs := ox.Flags()
	for _, f := range []struct {
		short, usage string
		f            func(*ox.Context) error
	}{
		{"0", "print the entry on one line", set(func() { o.width, o.single = widest, true })},
		{"1", "print each capability on its own line", set(func() { o.width = 0 })},
		{"C", "not in hail: use the names of termcap", missing("C", termcap)},
		{"D", "print the databases and exit", func(*ox.Context) error {
			for _, dir := range append(tinfo.Databases(inv), tinfo.Sources(inv)...) {
				if _, err := io.WriteString(inv.Stdout, tinfo.Printable(dir)+"\n"); err != nil {
					return &applet.Stop{Status: inv.WriteError(err).Status}
				}
			}
			return &applet.Stop{Status: 0}
		}},
		{"E", "print the entry as tables of C", set(func() { o.cTables = true })},
		{"F", "not in hail: compare two files of the source form", missing("F", source)},
		{"G", "write %{number} as %'char'", set(func() { o.numbers = 1 })},
		{"I", "use the names of terminfo, in the order of the names of the variables of C", set(func() {
			o.long, o.version = false, allCaps
			o.sortBy(sortLong)
		})},
		{"K", "not in hail: use the names of termcap, in the syntax of BSD", missing("K", termcap)},
		{"L", "use the names of the variables of C", set(func() {
			o.long = true
			o.sortBy(sortLong)
		})},
		{"T", "accepted, because hail has no limit of size", set(func() {})},
		{"U", "not in hail: do not complete the entries of -F", missing("U", source)},
		{"W", "wrap a string that is longer than a line", set(func() { o.wrap = true })},
		{"a", "not in hail: keep the capabilities that a source puts in comments", missing("a", source)},
		{"c", "list what the terminals have in common", set(func() { o.mode = compareCommon })},
		{"d", "list the differences between two terminals, the default for two names", set(func() { o.mode = compareDiffer })},
		{"e", "print the entry as the values of a structure of C", set(func() { o.cValue = true })},
		{"f", "split a string at its conditions", set(func() { o.pretty = true })},
		{"g", "write %'char' as %{number}", set(func() { o.numbers = -1 })},
		{"i", "name the sequences of the strings that start and reset the terminal", set(func() { o.analyze = true })},
		{"l", "use the names of terminfo, the default", set(func() { o.long = false })},
		{"n", "list what no terminal has", set(func() { o.mode = compareNeither })},
		{"p", "compare strings without their padding", set(func() { o.noPads = true })},
		{"q", "leave out the headers, and write - and @ for NULL", set(func() { o.quiet = true })},
		{"r", "show every capability, as after no -R", set(func() { o.version = allCaps })},
		{"t", "accepted, because it changes only a listing for termcap", set(func() {})},
		{"u", "print the first terminal as a change of the others, with use=", set(func() { o.mode = compareUses })},
		{"x", "show the extended capabilities also", set(func() { o.extended = true })},
	} {
		fs = hook(fs, f.short, f.usage, f.f)
	}
	fs = fs.
		String("A", "read the first terminal from the folder DIR", ox.Short("A"), ox.ShortOnly(), ox.Spec("DIR"), ox.Bind(&o.first)).
		String("B", "read the other terminals from the folder DIR", ox.Short("B"), ox.ShortOnly(), ox.Spec("DIR"), ox.Bind(&o.rest)).
		Var("Q", "not in hail: print the compiled entry", ox.HookT, ox.Short("Q"), ox.ShortOnly(), ox.Spec("N"),
			value(func(string) error { return missing("Q", compiled)(nil) })).
		Var("R", "show only the capabilities of SVr1, Ultrix, HP or AIX", ox.HookT, ox.Short("R"), ox.ShortOnly(), ox.Spec("SUBSET"),
			value(func(s string) error {
				if s == "BSD" {
					return missing("R BSD", termcap)(nil)
				}
				o.version = versionOf(s)
				return nil
			})).
		Var("s", "sort by d, the order of the entry, i, the name of terminfo, or l, the name of the variable of C", ox.HookT, ox.Short("s"),
			ox.ShortOnly(), ox.Spec("ORDER"), value(func(s string) error {
				switch (s + " ")[0] {
				case 'd':
					o.sort = sortNone
				case 'i':
					o.sort = sortShort
				case 'l':
					o.sort = sortLong
				case 'c':
					return missing("s c", termcap)(nil)
				default:
					inv.Errorf("unknown sort mode")
					return &applet.Stop{Status: 1}
				}
				return nil
			})).
		Var("v", "write messages about the work", ox.HookT, ox.Short("v"), ox.ShortOnly(), ox.Spec("LEVEL"), num(&o.trace)).
		Var("w", "wrap lines at N columns, not at 60", ox.HookT, ox.Short("w"), ox.ShortOnly(), ox.Spec("N"), num(&o.width))
	return applet.Spec{
		Usage:        "print and compare the terminfo entries of terminals",
		Operands:     "[TERMINAL]...",
		VersionShort: "V",
		Flags:        fs,
	}
}

// sortBy sorts by mode, when no flag before it chose an order.
func (o *options) sortBy(mode int) {
	if o.sort == sortDefault {
		o.sort = mode
	}
}
