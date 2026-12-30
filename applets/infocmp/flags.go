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
	num := func(f func(int)) ox.Option {
		return value(func(s string) error {
			n, rest, ok := tinfo.Strtol(s)
			if !ok || rest != "" {
				_, _ = io.WriteString(inv.Stderr, "Expected a number, not \""+tinfo.Printable(s)+"\"\n")
				return &applet.Stop{Status: 1}
			}
			f(int(int32(n)))
			return nil
		})
	}
	short := func(s string) (ox.Option, ox.Option) { return ox.Short(s), ox.ShortOnly() }
	hook := func(fs *ox.FlagSet, s, usage string, f func(*ox.Context) error) *ox.FlagSet {
		a, b := short(s)
		return fs.Hook("x"+s, usage, f, a, b)
	}
	termcap := func(strict bool) func(*ox.Context) error {
		return set(func() {
			o.names, o.version = termcapNames, bsd
			o.strict = o.strict || strict
			o.sortBy(sortTermcap)
		})
	}
	fs := ox.Flags()
	for _, f := range []struct {
		short, usage string
		f            func(*ox.Context) error
	}{
		{"0", "print the entry on one line", set(func() { o.width, o.single = widest, true })},
		{"1", "print each capability on its own line", set(func() { o.width = 0 })},
		{"C", "print the entry in the form of termcap", termcap(false)},
		{"D", "print the databases and exit", func(*ox.Context) error {
			for _, dir := range append(tinfo.Databases(inv), tinfo.Sources(inv)...) {
				if _, err := io.WriteString(inv.Stdout, tinfo.Printable(dir)+"\n"); err != nil {
					return &applet.Stop{Status: inv.WriteError(err).Status}
				}
			}
			return &applet.Stop{Status: 0}
		}},
		{"E", "print the entry as tables of C", set(func() { o.cTables = true })},
		{"F", "compare the entries of two files in the source form", set(func() { o.files = true })},
		{"G", "write %{number} as %'char'", set(func() { o.numbers = 1 })},
		{"I", "use the names of terminfo, in the order of the names of the variables of C", set(func() {
			o.names, o.version = terminfoNames, allCaps
			o.sortBy(sortLong)
		})},
		{"K", "print the entry in the form of termcap that 4.4BSD reads", termcap(true)},
		{"L", "use the names of the variables of C", set(func() {
			o.names = variableNames
			o.sortBy(sortLong)
		})},
		{"T", "allow a long entry for termcap, and complete the entries of -F", set(func() { o.noLimit, o.merge = true, true })},
		{"U", "not in hail: do not complete the entries of -F", missing("U", "a reader that does not complete an entry")},
		{"W", "wrap a string that is longer than a line", set(func() { o.wrap = true })},
		{"a", "not in hail: keep the capabilities that a source puts in comments", missing("a", "a reader that keeps these capabilities")},
		{"c", "list what the terminals have in common", set(func() { o.mode = compareCommon })},
		{"d", "list the differences between two terminals, the default for two names", set(func() { o.mode = compareDiffer })},
		{"e", "print the entry as the values of a structure of C", set(func() { o.cValue = true })},
		{"f", "split a string at its conditions", set(func() { o.pretty = true })},
		{"g", "write %'char' as %{number}", set(func() { o.numbers = -1 })},
		{"i", "name the sequences of the strings that start and reset the terminal", set(func() { o.analyze = true })},
		{"l", "use the names of terminfo, the default", set(func() { o.names = terminfoNames })},
		{"n", "list what no terminal has", set(func() { o.mode = compareNeither })},
		{"p", "compare strings without their padding", set(func() { o.noPads = true })},
		{"q", "leave out the headers, and write - and @ for NULL", set(func() { o.quiet = true })},
		{"r", "show every capability, as after no -R", set(func() { o.version = allCaps })},
		{"t", "leave out the strings that termcap cannot express", set(func() { o.noComments = true })},
		{"u", "print the first terminal as a change of the others, with use=", set(func() { o.mode = compareUses })},
		{"x", "show the extended capabilities also", set(func() { o.extended = true })},
	} {
		fs = hook(fs, f.short, f.usage, f.f)
	}
	fs = fs.
		String("A", "read the first terminal from the folder DIR", ox.Short("A"), ox.ShortOnly(), ox.Spec("DIR"), ox.Bind(&o.first)).
		String("B", "read the other terminals from the folder DIR", ox.Short("B"), ox.ShortOnly(), ox.Spec("DIR"), ox.Bind(&o.rest)).
		Var("Q", "print the compiled entry, in hexadecimal digits (1), in base64 (2), or in both (3)", ox.HookT, ox.Short("Q"),
			ox.ShortOnly(), ox.Spec("N"), num(func(n int) { o.compiled = n & 3 })).
		Var("R", "show only the capabilities of SVr1, Ultrix, HP, AIX or BSD", ox.HookT, ox.Short("R"), ox.ShortOnly(), ox.Spec("SUBSET"),
			value(func(s string) error {
				o.version = versionOf(s)
				return nil
			})).
		Var("s", "sort by d, the order of the entry, i, the name of terminfo, l, the name of the variable of C, or c, the name of termcap", ox.HookT, ox.Short("s"),
			ox.ShortOnly(), ox.Spec("ORDER"), value(func(s string) error {
				switch (s + " ")[0] {
				case 'd':
					o.sort = sortNone
				case 'i':
					o.sort = sortShort
				case 'l':
					o.sort = sortLong
				case 'c':
					o.sort = sortTermcap
				default:
					inv.Errorf("unknown sort mode")
					return &applet.Stop{Status: 1}
				}
				return nil
			})).
		Var("v", "write messages about the work", ox.HookT, ox.Short("v"), ox.ShortOnly(), ox.Spec("LEVEL"), num(func(n int) { o.trace = n })).
		Var("w", "wrap lines at N columns, not at 60", ox.HookT, ox.Short("w"), ox.ShortOnly(), ox.Spec("N"), num(func(n int) { o.width = n }))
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
